// Package api is the only public backend boundary. It exposes named bounded
// operations; upstream credentials, URLs, SQL and arbitrary RPC are never inputs.
package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/feeauthorizer"
	"github.com/benelferink/nft-market/backend/internal/indexer"
	"github.com/benelferink/nft-market/backend/internal/media"
	"github.com/benelferink/nft-market/backend/internal/nftcdn"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/registry"
	"golang.org/x/sync/singleflight"
)

type Server struct {
	readCache    publicReadCache
	protocolMemo protocolMemo
	admission    admission
	readiness    databaseReadiness
	rateMu       sync.Mutex
	rateValue    float64
	rateUpdated  time.Time
	rateRetryAt  time.Time
	rateLogged   map[string]time.Time
	searchSlots  chan struct{}
	searchOnce   sync.Once
	searchWait   time.Duration // overrides searchTurnWait in tests
	sitemapCache sitemapRangeCache

	Authorizer feeauthorizer.Caller
	DB         *store.DB
	Provider   *provider.Client
	Media      media.Service
	IPFS       *media.IPFSProxy
	// NFTCDN signs upstream image URLs; nil means /ipfs/asset is off (503).
	NFTCDN *nftcdn.Signer
	// AssetMedia and AssetGate default to production behaviour.
	AssetMedia *media.AssetProxy
	AssetGate  AssetGate
	assetGate  assetGateCache
	// AssetFilesGate maps a unit's catalogue files to nftcdn indexes; nil reads the database.
	AssetFilesGate AssetGate
	assetFiles     assetGateCache
	// assetFlight coalesces cold lookups; assetSem allows one database lookup at a time.
	assetFlight  singleflight.Group
	ownerFlight  singleflight.Group
	owners       ownerCache
	assetSem     chan struct{}
	assetSemOnce sync.Once
	Config       config.Config
	Engine       *indexer.Engine
}
type publicError struct {
	Status  int
	Message string
}

func (e publicError) Error() string    { return e.Message }
func invalid(message string) error     { return publicError{400, message} }
func unavailable(message string) error { return publicError{503, message} }

type operation func(*http.Request) (any, error)

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	ipfs := s.IPFS
	if ipfs == nil {
		ipfs = &media.IPFSProxy{}
	}
	assets := s.AssetMedia
	if assets == nil {
		assets = &media.AssetProxy{}
	}
	mux.HandleFunc("GET /robots.txt", s.robots)
	mux.HandleFunc("GET /ipfs/{content...}", s.ipfsDelivery(ipfs))
	mux.HandleFunc("GET /ipfs/asset/{unit}/{variant}", s.assetImage(assets))
	mux.HandleFunc("GET /ipfs/asset/{unit}/files/{k}", s.assetFile(assets))
	mux.HandleFunc("GET /ipfs/asset/{unit}/files/{k}/{path...}", s.assetFile(assets))
	mux.HandleFunc("GET /health/live", func(w http.ResponseWriter, r *http.Request) { respond(w, 200, store.Document{"ok": true}) })
	mux.HandleFunc("GET /health/ready", s.wrap(func(r *http.Request) (any, error) {
		if err := s.databaseReady(r.Context()); err != nil {
			return nil, unavailable("Database unavailable.")
		}
		return store.Document{"ok": true}, nil
	}, 0))
	mux.HandleFunc("GET /config", s.wrap(s.publicConfig, 120))
	mux.HandleFunc("GET /home", s.wrap(func(r *http.Request) (any, error) { return s.DB.Home(r.Context()) }, 6000))
	mux.HandleFunc("GET /protocol", s.wrap(s.protocolOverview, 600))
	mux.HandleFunc("GET /listings/page", s.wrap(s.feedPage("listings"), 6000))
	mux.HandleFunc("GET /market/activity-escrows", s.wrap(s.marketActivityEscrows, 60))
	mux.HandleFunc("GET /offers/{id}/activity-escrows", s.wrap(s.activityEscrows, 60))
	mux.HandleFunc("GET /listings/{id}/auction-bids", s.wrap(s.auctionBids, 60))
	mux.HandleFunc("GET /sales/page", s.wrap(s.feedPage("sales"), 6000))
	mux.HandleFunc("GET /listings", s.wrap(func(r *http.Request) (any, error) { return s.DB.RecentListings(r.Context(), 500) }, 6000))
	mux.HandleFunc("GET /offers", s.wrap(func(r *http.Request) (any, error) { return s.DB.RecentOffers(r.Context(), 500) }, 6000))
	mux.HandleFunc("GET /collections", s.wrap(s.collections, 6000))
	mux.HandleFunc("POST /collections/batch", s.wrap(s.collectionBatch, 120))
	mux.HandleFunc("POST /assets/batch", s.wrap(s.assetBatch, 120))
	mux.HandleFunc("GET /collections/{chain}/{policy}", s.wrap(s.collection, 6000))
	mux.HandleFunc("GET /collections/{chain}/{policy}/desk", s.wrap(s.desk, 6000))
	mux.HandleFunc("GET /collections/{chain}/{policy}/mint-image", s.wrap(s.mintImage, 120))
	mux.HandleFunc("PUT /collections/{chain}/{policy}", s.wrap(s.settings, 10))
	mux.HandleFunc("POST /collections/{chain}/{policy}/resync", s.wrap(s.resync, 10))
	mux.HandleFunc("GET /assets/{chain}/{unit}", s.wrap(s.asset, 6000))
	mux.HandleFunc("GET /assets/{chain}/{unit}/owner", s.wrap(s.owner, 60))
	mux.HandleFunc("GET /activity", s.wrap(s.activity, 6000))
	mux.HandleFunc("GET /activity/page", s.wrap(s.activityPage, 6000))
	mux.HandleFunc("GET /search", s.wrap(s.search, 120))
	mux.HandleFunc("GET /sitemap/ranges", s.wrap(s.sitemapRanges, 30))
	mux.HandleFunc("GET /sitemap/page", s.wrap(s.sitemapPage, 120))
	mux.HandleFunc("GET /wallet/{chain}/holdings", s.wrap(s.holdings, 30))
	mux.HandleFunc("GET /wallet/{chain}/listings", s.wrap(s.walletListings, 60))
	mux.HandleFunc("GET /wallet/{chain}/offers", s.wrap(s.walletOffers, 60))
	mux.HandleFunc("GET /rates/ada-usd", s.wrap(s.rate, 120))
	mux.HandleFunc("POST /loyalty/challenge", s.wrap(s.loyaltyChallenge, 10))
	mux.HandleFunc("POST /loyalty/verify", s.wrap(s.loyaltyVerify, 10))
	mux.HandleFunc("POST /loyalty/summary", s.wrap(s.loyaltySummary, 60))
	mux.HandleFunc("POST /loyalty/quote", s.wrap(s.loyaltyQuote, 20))
	mux.HandleFunc("POST /loyalty/holder/challenge", s.wrap(s.holderChallenge, 10))
	mux.HandleFunc("POST /loyalty/holder/verify", s.wrap(s.holderVerify, 10))
	mux.HandleFunc("POST /transactions/validate", s.wrap(s.validateTransaction, 20))
	mux.HandleFunc("POST /transactions/prepare", s.wrap(s.prepareTransaction, 20))
	mux.HandleFunc("POST /transactions/submit", s.wrap(s.submitTransaction, 10))
	mux.HandleFunc("POST /registry/validate", s.wrap(s.validateRegistry, 10))
	mux.HandleFunc("POST /registry/submit", s.wrap(s.submitRegistry, 10))
	mux.HandleFunc("POST /media/upload", s.wrap(s.upload, 10))
	mux.HandleFunc("GET /media/{id}", func(w http.ResponseWriter, r *http.Request) { s.Media.Serve(w, r, r.PathValue("id")) })
	mux.HandleFunc("GET /chain/protocol", s.wrap(s.protocol, 60))
	mux.HandleFunc("GET /chain/context", s.wrap(s.chainContext, 60))
	mux.HandleFunc("POST /chain/utxos", s.wrap(s.utxos, 60))
	mux.HandleFunc("GET /chain/datum/{hash}", s.wrap(s.datum, 120))
	mux.HandleFunc("GET /chain/script/{hash}", s.wrap(s.script, 120))
	mux.HandleFunc("POST /chain/evaluate", s.wrap(s.evaluate, 20))
	mux.HandleFunc("POST /chain/transactions/{hash}/recovery", s.wrap(s.recoverTransaction, 30))
	mux.HandleFunc("GET /chain/transactions/{hash}", s.wrap(s.transactionStatus, 60))
	return s.middleware(mux)
}
func respond(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
func (s *Server) wrap(fn operation, limit int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if limit > 0 {
			ok, err := s.allow(r, limit)
			if err != nil {
				respond(w, 503, store.Document{"error": "Request limiter unavailable."})
				return
			}
			if !ok {
				w.Header().Set("Retry-After", "60")
				respond(w, 429, store.Document{"error": "Too many requests."})
				return
			}
		}
		if ttl := anonymousReadTTL(r); ttl > 0 {
			s.serveCachedRead(w, r, ttl, fn)
			return
		}
		s.readCache.bypasses.Add(1)
		writeOperationResponse(w, s.operationResponse(r, fn))
	}
}
func (s *Server) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		origin := r.Header.Get("Origin")
		if strings.HasPrefix(r.URL.Path, assetMediaPrefix) {
			// Decided on the decoded path: the mux matches decoded segments, so
			// /ipfs/%61sset/... reaches the asset handler too.
			// Edge-cacheable images carry one constant CORS identity and no
			// Vary: Origin, so the edge keeps a single copy per URL.
			// File responses (HTML documents and their sub-resources) are read
			// by sandboxed documents whose Origin is the literal "null": they carry
			// one constant ACAO null, still without Vary: Origin.
			allowOrigin := assetMediaOrigin
			if isAssetFilesPath(r.URL.Path) {
				allowOrigin = "null"
			}
			if origin != "" && origin != assetMediaOrigin && origin != allowOrigin {
				respond(w, 403, store.Document{"error": "Origin is not allowed."})
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", allowOrigin)
			if r.Method == "OPTIONS" {
				w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
				w.Header().Set("Access-Control-Allow-Headers", "Range, If-None-Match")
				w.Header().Set("Access-Control-Max-Age", "600")
				w.WriteHeader(204)
				return
			}
			origin = ""
		} else if strings.HasPrefix(r.URL.EscapedPath(), "/ipfs/") {
			w.Header().Set("Vary", "Origin")
		}
		if origin != "" {
			if !s.Config.AllowsOrigin(origin) && !sandboxedIPFSRead(r) {
				respond(w, 403, store.Document{"error": "Origin is not allowed."})
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Expose-Headers", "X-Search-Partial")
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, POST, PUT, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Range, X-Upload-Chain, X-Upload-Policy, X-Upload-Kind, X-Upload-Hash, X-Upload-Timestamp, X-Upload-Signature, X-Upload-Key")
		}
		if r.Method == "OPTIONS" {
			w.Header().Set("Access-Control-Max-Age", "600")
			w.WriteHeader(204)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		ctx = provider.WithPublicBudget(ctx)
		class := provider.AdmissionPublic
		path := r.URL.Path
		if path == "/assets/batch" || path == "/collections/batch" {
			class = provider.AdmissionBatch
		}
		if strings.HasPrefix(path, "/transactions/") || strings.HasPrefix(path, "/registry/") || strings.HasPrefix(path, "/loyalty/") || strings.HasPrefix(path, "/chain/") {
			class = provider.AdmissionTransaction
		}
		next.ServeHTTP(w, r.WithContext(provider.WithAdmissionClass(ctx, class)))
	})
}
func (s *Server) allow(r *http.Request, limit int) (bool, error) {
	if err := r.Context().Err(); err != nil {
		return false, err
	}
	host := s.clientIP(r)
	var err error
	sum := sha256.Sum256([]byte(host + "|" + r.Pattern))
	key := hex.EncodeToString(sum[:])
	if !s.admission.allow(key, limit, durableLimit(r)) {
		return false, nil
	}
	// Durable budgets protect writes across replicas; reads are already bounded
	// per replica and public SSR feeds use a short, hard-expiry cache.
	if !durableLimit(r) {
		return true, nil
	}
	if s.admission.cleanupDue() {
		// A bounded indexed sweep prevents rotating public identities from
		// retaining limiter rows forever; it never runs on rejected requests.
		if _, cleanupErr := s.DB.Pool.Exec(r.Context(), `DELETE FROM request_rate_limits WHERE key IN(SELECT key FROM request_rate_limits WHERE window_start<$1 LIMIT 1000)`, time.Now().Add(-time.Hour).UnixMilli()); cleanupErr != nil {
			return false, cleanupErr
		}
	}
	now := time.Now().UnixMilli()
	window := now / 60000 * 60000
	var hits int
	err = s.DB.Pool.QueryRow(r.Context(), `INSERT INTO request_rate_limits(key,window_start,hits) VALUES($1,$2,1) ON CONFLICT(key) DO UPDATE SET window_start=EXCLUDED.window_start,hits=CASE WHEN request_rate_limits.window_start=EXCLUDED.window_start THEN request_rate_limits.hits+1 ELSE 1 END RETURNING hits`, key, window).Scan(&hits)
	return hits <= limit, err
}
func readJSON(r *http.Request, out any, limit int64) error {
	defer r.Body.Close()
	b, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil || int64(len(b)) > limit {
		return invalid("Request body exceeds its limit.")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	d.DisallowUnknownFields()
	if err = d.Decode(out); err != nil {
		return invalid("Invalid request body.")
	}
	if d.Decode(new(any)) != io.EOF {
		return invalid("Trailing request data.")
	}
	return nil
}
func chain(r *http.Request) error {
	if r.PathValue("chain") != "cardano" {
		return publicError{404, "Unknown chain."}
	}
	return nil
}
func policy(r *http.Request) (string, error) {
	if err := chain(r); err != nil {
		return "", err
	}
	p := strings.ToLower(r.PathValue("policy"))
	if !cardano.Policy.MatchString(p) {
		return "", invalid("Invalid policy ID.")
	}
	return p, nil
}
func assetUnit(r *http.Request) (string, error) {
	if err := chain(r); err != nil {
		return "", err
	}
	u := strings.ToLower(r.PathValue("unit"))
	if !cardano.Unit.MatchString(u) {
		return "", invalid("Invalid asset unit.")
	}
	return u, nil
}
func boundedInt(raw string, fallback, min, max int) int {
	n, err := strconv.Atoi(raw)
	if err != nil {
		return fallback
	}
	if n < min {
		return min
	}
	if n > max {
		return max
	}
	return n
}
func (s *Server) verify(ctx context.Context) error {
	var addresses []string
	if s.Engine != nil {
		addresses = s.Engine.ProofAddresses()
	} else {
		var venues []indexer.Venue
		json.Unmarshal(registry.Venues, &venues)
		engine := indexer.Engine{Venues: venues}
		addresses = engine.ProofAddresses()
	}
	return s.Provider.Verify(ctx, addresses)
}

// clientIP uses the socket peer until the native ingress identity contract is
// qualified. Forwarded headers never let callers choose their rate-limit bucket.
func (s *Server) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	return peer.Unmap().String()
}
