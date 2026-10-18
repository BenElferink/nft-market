package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
)

const integrationLock = 714903518 // shared with other guarded database fixtures

func integrationDB(t *testing.T) *store.DB {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL absent; API PostgreSQL integration not run")
	}
	u, err := url.Parse(raw)
	if err != nil || !config.Loopback(u.Hostname()) || u.Path != "/aggro_go_ci" || u.RawQuery != "" {
		t.Fatal("API integration requires an unmodified loopback URL to aggro_go_ci")
	}
	ctx := context.Background()
	db, err := store.Open(ctx, config.Config{DatabaseURL: raw})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.Pool.Acquire(ctx)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	// Do not hold a PostgreSQL statement snapshot while waiting: that can
	// deadlock another fixture's CREATE INDEX CONCURRENTLY validation.
	for {
		var locked bool
		if err = conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", integrationLock).Scan(&locked); err != nil {
			conn.Release()
			db.Close()
			t.Fatal(err)
		}
		if locked {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Cleanup(func() { conn.Exec(ctx, "SELECT pg_advisory_unlock($1)", integrationLock); conn.Release(); db.Close() })
	// Check the actual dialed peer: Docker publishes a loopback port but PostgreSQL
	// reports its private container address from inet_server_addr().
	host, _, peerErr := net.SplitHostPort(conn.Conn().PgConn().Conn().RemoteAddr().String())
	if peerErr != nil || !config.Loopback(host) {
		t.Fatalf("unsafe integration peer %q: %v", host, peerErr)
	}
	var name string
	if err = conn.QueryRow(ctx, "SELECT current_database()").Scan(&name); err != nil || name != "aggro_go_ci" || !config.Loopback(host) {
		t.Fatalf("unsafe connection database=%q host=%q error=%v", name, host, err)
	}
	if _, err = conn.Exec(ctx, "DROP SCHEMA IF EXISTS console_auth CASCADE; DROP SCHEMA IF EXISTS console_observe CASCADE; DROP SCHEMA public CASCADE; CREATE SCHEMA public"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestCORSEnforcesExactOriginsAndSafePreflight(t *testing.T) {
	s := Server{Config: config.Config{AllowedOrigins: map[string]bool{"https://aggro.pro": true}}}
	for _, c := range []struct {
		origin, method string
		status         int
		reached        bool
	}{{"https://aggro.pro", "GET", 200, true}, {"https://aggro.pro", "OPTIONS", 204, false}, {"", "GET", 200, true}, {"", "OPTIONS", 204, false}, {"https://aggro.pro.evil.example", "GET", 403, false}, {"https://evil.example", "OPTIONS", 403, false}, {"null", "GET", 403, false}, {"http://aggro.pro", "GET", 403, false}} {
		t.Run(c.origin+c.method, func(t *testing.T) {
			reached := false
			h := s.middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				reached = true
				if deadline, ok := r.Context().Deadline(); !ok || time.Until(deadline) > 26*time.Second {
					t.Error("public request has no bounded deadline")
				}
				w.WriteHeader(200)
			}))
			r := httptest.NewRequest(c.method, "https://api.aggro.pro/test", nil)
			if c.origin != "" {
				r.Header.Set("Origin", c.origin)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != c.status || reached != c.reached {
				t.Fatalf("status=%d reached=%v", w.Code, reached)
			}
			if c.origin == "https://aggro.pro" {
				if w.Header().Get("Access-Control-Allow-Origin") != c.origin || w.Header().Get("Vary") != "Origin" {
					t.Fatal("approved origin not reflected with Vary")
				}
			} else if w.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Fatal("unapproved origin allowed")
			}
			if w.Header().Get("Access-Control-Allow-Credentials") != "" {
				t.Fatal("credentialed CORS enabled")
			}
			if w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("missing public security headers")
			}
			if c.method == "OPTIONS" && c.status == 204 && c.origin != "" {
				allowed := w.Header().Get("Access-Control-Allow-Headers")
				if !strings.Contains(allowed, "X-Upload-Signature") || strings.Contains(strings.ToLower(allowed), "dmtr-api-key") || strings.Contains(strings.ToLower(allowed), "project_id") {
					t.Fatal("preflight exposes provider credential headers")
				}
			}
		})
	}
}

type closedBody struct {
	*strings.Reader
	closed bool
}

func (b *closedBody) Close() error { b.closed = true; return nil }
func TestReadJSONBoundsUnknownFieldsTrailingDataAndExactIntegers(t *testing.T) {
	for _, c := range []struct {
		name, body string
		limit      int64
		valid      bool
	}{
		{"valid", `{"id":"a"}`, 10, true}, {"valid-whitespace", `{"id":"a"} `, 11, true},
		{"second-value", `{"id":"a"} {}`, 30, false}, {"invalid-trailing", `{"id":"a"} x`, 30, false},
		{"unknown-field", `{"id":"a","providerUrl":"https://evil.example"}`, 100, false},
		{"oversized-value", `{"id":"abcdefghijk"}`, 10, false}, {"oversized-whitespace", `{"id":"a"}` + strings.Repeat(" ", 20), 10, false},
		{"truncated", `{"id":`, 100, false}, {"empty", "", 100, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			body := &closedBody{Reader: strings.NewReader(c.body)}
			r := httptest.NewRequest("POST", "https://api.aggro.pro/test", nil)
			r.Body = body
			var out struct {
				ID string `json:"id"`
			}
			err := readJSON(r, &out, c.limit)
			if (err == nil) != c.valid {
				t.Fatalf("valid=%v error=%v", c.valid, err)
			}
			if !body.closed {
				t.Fatal("request body not closed")
			}
			if err != nil {
				var p publicError
				if !errors.As(err, &p) || p.Status != 400 {
					t.Fatalf("invalid JSON not client error: %v", err)
				}
			}
		})
	}
	r := httptest.NewRequest("POST", "https://api.aggro.pro/test", strings.NewReader(`{"amount":9007199254740993}`))
	var out map[string]any
	if err := readJSON(r, &out, 100); err != nil {
		t.Fatal(err)
	}
	n, ok := out["amount"].(json.Number)
	if !ok || n.String() != "9007199254740993" {
		t.Fatalf("protocol integer rounded: %v", out)
	}
}

func TestChainPolicyAndAssetBoundaryValidation(t *testing.T) {
	for _, c := range []struct {
		chain, policy, unit string
		status              int
	}{
		{"cardano", strings.Repeat("A", 56), strings.Repeat("B", 56) + "FF", 0},
		{"bitcoin", strings.Repeat("a", 56), strings.Repeat("b", 56), 404},
		{"cardano", "bad", "bad", 400}, {"cardano", strings.Repeat("a", 58), strings.Repeat("b", 56) + "f", 400},
		{"cardano", strings.Repeat("z", 56), strings.Repeat("b", 122), 400},
	} {
		t.Run(c.chain+c.policy, func(t *testing.T) {
			r := httptest.NewRequest("GET", "https://api.aggro.pro/test", nil)
			r.SetPathValue("chain", c.chain)
			r.SetPathValue("policy", c.policy)
			r.SetPathValue("unit", c.unit)
			for _, fn := range []func(*http.Request) (string, error){policy, assetUnit} {
				value, err := fn(r)
				if c.status == 0 {
					if err != nil || value != strings.ToLower(value) {
						t.Fatalf("valid identifier rejected or not normalized: %q %v", value, err)
					}
				} else {
					var p publicError
					if !errors.As(err, &p) || p.Status != c.status {
						t.Fatalf("invalid identifier status: %v", err)
					}
				}
			}
		})
	}
}

func TestWrappedInternalErrorsNeverRevealSecrets(t *testing.T) {
	s := Server{}
	w := httptest.NewRecorder()
	s.wrap(func(*http.Request) (any, error) {
		return nil, errors.New("postgresql://user:private-password@private-host plus dmtr-api-key=private-token")
	}, 0)(w, httptest.NewRequest("GET", "https://api.aggro.pro/test", nil))
	if w.Code != 503 || strings.Contains(w.Body.String(), "private-") || !strings.Contains(w.Body.String(), "temporarily unavailable") {
		t.Fatalf("internal error exposed: %d %s", w.Code, w.Body.String())
	}
}

func TestPublicConfigurationNeverIncludesProviderURLsOrCredentials(t *testing.T) {
	s := Server{Config: config.Config{Public: config.Public{Network: "mainnet", NetworkMagic: 764824073, StorefrontOrigin: "https://aggro.pro", APIOrigin: "https://api.aggro.pro"}, DatabaseURL: "postgresql://private-password@private-db/db", KupoURL: "https://private-kupo.example", KupoKey: "private-kupo-token", OgmiosURL: "https://private-ogmios.example", OgmiosKey: "private-ogmios-token", BlockfrostKey: "private-blockfrost-token"}}
	result, err := s.publicConfig(httptest.NewRequest("GET", "https://api.aggro.pro/config", nil))
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "private-") {
		t.Fatalf("public config exposed credentials or provider URLs: %s", b)
	}
	var public config.Public
	if err = json.Unmarshal(b, &public); err != nil || public.TradingAvailable || public.Release != nil {
		t.Fatalf("trading available without verified release: %+v %v", public, err)
	}
}

type noUpstreamTransport struct{ calls int }

func (p *noUpstreamTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	p.calls++
	return &http.Response{StatusCode: 503, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"error":"fake upstream unavailable"}`)), Request: r}, nil
}

func TestInvalidUTxORequestsFailBeforeCallingProviders(t *testing.T) {
	preview, err := cardano.FromKeys(strings.Repeat("a", 56), "", "preview")
	if err != nil {
		t.Fatal(err)
	}
	tooMany := make([]cardano.Ref, 201)
	for i := range tooMany {
		tooMany[i] = cardano.Ref{TxHash: strings.Repeat("a", 64), Index: uint32(i)}
	}
	bigRefs, _ := json.Marshal(map[string]any{"refs": tooMany})
	for _, body := range []string{`{}`, `{"unit":"bad"}`, `{"address":"` + preview + `"}`, `{"unit":"` + strings.Repeat("a", 56) + `","address":"` + preview + `"}`, `{"refs":[{"txHash":"bad","index":0}]}`, `{"refs":[{"txHash":"` + strings.Repeat("a", 64) + `","index":65536}]}`, string(bigRefs), `{"method":"submitTransaction","params":{}}`} {
		t.Run(body[:min(len(body), 65)], func(t *testing.T) {
			c := config.Config{Public: config.Public{Network: "mainnet", NetworkMagic: 764824073}, OgmiosURL: "https://ogmios.invalid", KupoURL: "https://kupo.invalid"}
			p := provider.New(c)
			transport := &noUpstreamTransport{}
			p.HTTP.Transport = transport
			s := Server{Config: c, Provider: p}
			_, err := s.utxos(httptest.NewRequest("POST", "https://api.aggro.pro/chain/utxos", strings.NewReader(body)))
			var pe publicError
			if !errors.As(err, &pe) || pe.Status != 400 || transport.calls != 0 {
				t.Fatalf("invalid request reached providers: error=%v calls=%d", err, transport.calls)
			}
		})
	}
}

func TestMalformedChainHashesAndTransactionsFailBeforeProviders(t *testing.T) {
	s := Server{}
	r := httptest.NewRequest("GET", "https://api.aggro.pro/chain/test", nil)
	r.SetPathValue("hash", "bad")
	for _, fn := range []operation{s.datum, s.script, s.transactionStatus} {
		if _, err := fn(r); err == nil {
			t.Fatal("invalid chain hash accepted")
		}
	}
	for _, body := range []string{`{"cbor":"00"}`, `{"cbor":"zz"}`, `{"cbor":"00","additionalUtxo":[]}`, `{"cbor":"00","providerUrl":"https://evil.example"}`} {
		if _, err := s.evaluate(httptest.NewRequest("POST", "https://api.aggro.pro/chain/evaluate", strings.NewReader(body))); err == nil {
			t.Fatal("invalid or synthetic evaluation accepted")
		}
	}
}

func request(ip, pattern string) *http.Request {
	r := httptest.NewRequest("GET", "https://api.aggro.pro/test", nil)
	r.RemoteAddr = ip
	r.Pattern = pattern
	return r
}
func TestLimiterSharesPortsRejectsSpoofedForwardingAndResetsWindows(t *testing.T) {
	db := integrationDB(t)
	s := Server{DB: db}
	r := request("192.0.2.1:1000", "GET /test")
	if ok, err := s.allow(r, 1); err != nil || !ok {
		t.Fatalf("first request denied: %v %v", ok, err)
	}
	r = request("192.0.2.1:2000", "GET /test")
	r.Header.Set("X-Forwarded-For", "198.51.100.1")
	r.Header.Set("X-Real-IP", "203.0.113.1")
	if ok, err := s.allow(r, 1); err != nil || ok {
		t.Fatalf("port/spoofed header bypass: %v %v", ok, err)
	}
	if ok, err := s.allow(request("192.0.2.2:1000", "GET /test"), 1); err != nil || !ok {
		t.Fatalf("independent client denied: %v %v", ok, err)
	}
	if ok, err := s.allow(request("192.0.2.1:1000", "GET /other"), 1); err != nil || !ok {
		t.Fatalf("independent operation denied: %v %v", ok, err)
	}
	s.admission.now = func() time.Time { return time.Now().Add(time.Minute) }
	if ok, err := s.allow(r, 1); err != nil || !ok {
		t.Fatalf("new rate window not reset: %v %v", ok, err)
	}
}

func TestConcurrentLimiterAdmitsOnlyBudgetAndFailsClosed(t *testing.T) {
	db := integrationDB(t)
	s := Server{DB: db}
	var wg sync.WaitGroup
	results := make(chan bool, 24)
	for i := 0; i < 24; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, err := s.allow(request("192.0.2.1:1000", "GET /concurrent"), 4)
			if err != nil {
				t.Error(err)
			}
			results <- ok
		}()
	}
	wg.Wait()
	close(results)
	admitted := 0
	for ok := range results {
		if ok {
			admitted++
		}
	}
	if admitted != 4 {
		t.Fatalf("concurrent budget admitted %d want 4", admitted)
	}
	called := false
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := request("192.0.2.1:1000", "GET /canceled").WithContext(ctx)
	w := httptest.NewRecorder()
	s.wrap(func(*http.Request) (any, error) { called = true; return nil, nil }, 1)(w, r)
	if w.Code != 503 || called || !strings.Contains(w.Body.String(), "limiter unavailable") {
		t.Fatalf("limiter failed open: status=%d called=%v body=%q", w.Code, called, w.Body.String())
	}
	w = httptest.NewRecorder()
	s.wrap(func(*http.Request) (any, error) { called = true; return nil, nil }, 1)(w, request("192.0.2.1:1000", "GET /concurrent"))
	if w.Code != 429 || called || w.Header().Get("Retry-After") != "60" {
		t.Fatalf("over-budget wrapper: status=%d called=%v headers=%v", w.Code, called, w.Header())
	}
}

func TestHTTPReadBoundariesAndEmptyCatalog(t *testing.T) {
	db := integrationDB(t)
	c := config.Config{Public: config.Public{Network: "mainnet", NetworkMagic: 764824073, StorefrontOrigin: "https://aggro.pro", APIOrigin: "https://api.aggro.pro"}, AllowedOrigins: map[string]bool{"https://aggro.pro": true}, KupoKey: "private-kupo-token", OgmiosKey: "private-ogmios-token"}
	p := provider.New(c)
	transport := &noUpstreamTransport{}
	p.HTTP.Transport = transport
	s := Server{DB: db, Config: c, Provider: p}
	h := s.Handler()
	for _, test := range []struct {
		method, path, body string
		status             int
	}{
		{"GET", "/config", "", 200}, {"GET", "/home", "", 200}, {"GET", "/listings", "", 200}, {"GET", "/offers", "", 200}, {"GET", "/collections", "", 200}, {"GET", "/activity", "", 200}, {"GET", "/search?q=empty", "", 200},
		{"GET", "/collections?after=invalid", "", 400}, {"GET", "/assets/bitcoin/invalid", "", 404}, {"GET", "/assets/cardano/invalid", "", 400},
		{"POST", "/assets/batch", `{"assets":[{"chain":"bitcoin","unit":"invalid"}]}`, 400}, {"POST", "/collections/batch", `{"policyIds":["invalid"]}`, 400},
		{"POST", "/rpc", `{"method":"submitTransaction"}`, 404}, {"GET", "/chain/datum/invalid", "", 400}, {"GET", "/chain/script/invalid", "", 400},
	} {
		t.Run(test.method+test.path, func(t *testing.T) {
			r := httptest.NewRequest(test.method, "https://api.aggro.pro"+test.path, strings.NewReader(test.body))
			r.RemoteAddr = "192.0.2.50:1000"
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != test.status {
				t.Fatalf("status=%d want=%d body=%s", w.Code, test.status, w.Body.String())
			}
			if strings.Contains(w.Body.String(), "private-") {
				t.Fatal("private configuration exposed")
			}
		})
	}
	if transport.calls != 0 {
		t.Fatalf("read/validation operations reached providers unexpectedly: %d", transport.calls)
	}
}

func TestCatalogReadsKeepMetadataPendingListingsAndStableDeskPages(t *testing.T) {
	db := integrationDB(t)
	ctx := context.Background()
	policyID := strings.Repeat("a", 56)
	listingUnit := policyID + "00"
	collection := store.Document{"chain": "cardano", "policyId": policyID, "title": "QA", "nftCount": 3, "description": "", "logo": "", "banner": "", "socials": store.Document{}, "ownerAddress": ""}
	if _, err := db.Pool.Exec(ctx, "INSERT INTO collections(chain,policy_id,nft_count,body) VALUES('cardano',$1,3,$2::jsonb)", policyID, store.JSON(collection)); err != nil {
		t.Fatal(err)
	}
	listing := store.Document{"id": "qa-listing", "chain": "cardano", "venue": "aggro", "utxo": store.Document{"txHash": strings.Repeat("1", 64), "index": 0}, "asset": store.Document{"unit": listingUnit, "policyId": policyID, "assetName": "00", "quantity": "1"}, "collectionPolicyId": policyID, "priceLovelace": "9007199254740993", "name": "Metadata pending", "image": "ipfs://pending", "seller": "qa-seller"}
	if _, err := db.Pool.Exec(ctx, "INSERT INTO listings(chain,id,collection_policy_id,unit,price_num,listed_at_ms,needs_meta,body) VALUES('cardano','qa-listing',$1,$2,9007199254740993,1,true,$3::jsonb)", policyID, listingUnit, store.JSON(listing)); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []struct {
		name    string
		fetched int64
	}{{"01", 1}, {"02", 100}} {
		unit := policyID + ref.name
		asset := store.Document{"unit": unit, "policyId": policyID, "assetName": ref.name, "quantity": "1", "name": ref.name, "image": "ipfs://" + ref.name}
		if _, err := db.Pool.Exec(ctx, "INSERT INTO assets(chain,unit,policy_id,asset_name,quantity,fetched_at,body) VALUES('cardano',$1,$2,$3,'1',$4,$5::jsonb)", unit, policyID, ref.name, ref.fetched, store.JSON(asset)); err != nil {
			t.Fatal(err)
		}
	}
	s := Server{DB: db, Config: config.Config{AllowedOrigins: map[string]bool{}}}
	h := s.Handler()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "https://api.aggro.pro/listings", nil))
	var listings []store.Document
	if err := json.Unmarshal(w.Body.Bytes(), &listings); err != nil || w.Code != 200 || len(listings) != 1 || store.String(listings[0], "priceLovelace") != "9007199254740993" {
		t.Errorf("metadata-pending listing lost or money rounded: status=%d body=%s error=%v", w.Code, w.Body.String(), err)
	}
	for offset, want := range []string{listingUnit, policyID + "01", policyID + "02"} {
		path := "https://api.aggro.pro/collections/cardano/" + policyID + "/desk?limit=1&offset=" + strconv.Itoa(offset)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		var desk struct {
			Listings []struct {
				Asset struct {
					Unit string `json:"unit"`
				} `json:"asset"`
			} `json:"listings"`
			HasMore bool `json:"hasMore"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &desk); err != nil || w.Code != 200 || len(desk.Listings) != 1 || desk.Listings[0].Asset.Unit != want || desk.HasMore != (offset < 2) {
			t.Errorf("desk page %d expected %s more=%v: status=%d body=%s error=%v", offset, want, offset < 2, w.Code, w.Body.String(), err)
		}
	}
}

func TestCORSFixedPreviewOriginsPreserveCanonicalAndGateEveryMethod(t *testing.T) {
	t.Setenv("STOREFRONT_ORIGIN", "https://aggro.pro")
	t.Setenv("CONTRACT_RELEASE_FILE", "")
	t.Setenv("NETWORK", "mainnet")
	t.Setenv("STOREFRONT_PREVIEW_ORIGINS", `["https://unrelated.example"]`)
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Public.StorefrontOrigin != "https://aggro.pro" || cfg.Public.TradingAvailable || cfg.Public.Release != nil {
		t.Fatal("preview rule changed public storefront identity or trading state")
	}
	s := Server{Config: cfg}
	for _, c := range []struct {
		origin  string
		allowed bool
	}{
		{"https://aggro.pro", true},
		{"https://nft-market-git-codex-ipfs-media-delivery-yulegent.vercel.app", true},
		{"https://nft-market-89xtqjsko-yulegent.vercel.app", true},
		{"https://nft-market-git-codex-storefront-experience-yulegent.vercel.app", true},
		{"https://nft-market-git-main-yulegent.vercel.app", true},
		{"https://nft-market-git-fix-123-yulegent.vercel.app", true},
		{"https://nft-market-a1b2c3-yulegent.vercel.app", true},
		{"https://unrelated.example", false},
		{"https://nft-market--yulegent.vercel.app", false},
		{"https://nft-market-main-yulegent.vercel.app.evil.example", false},
		{"https://x.nft-market-main-yulegent.vercel.app", false},
		{"https://nft-market-main-yulegent.vercel.app:443", false},
		{"https://aggro.pro.evil.example", false},
	} {
		for _, method := range []string{http.MethodGet, http.MethodOptions, http.MethodPost, http.MethodPut} {
			t.Run(c.origin+method, func(t *testing.T) {
				reached := false
				h := s.middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					reached = true
					if method == http.MethodPost || method == http.MethodPut {
						// The middleware leaves write authorization to the handler.
						w.WriteHeader(http.StatusUnauthorized)
						return
					}
					w.WriteHeader(http.StatusOK)
				}))
				r := httptest.NewRequest(method, "https://api.aggro.pro/config", nil)
				r.Header.Set("Origin", c.origin)
				if method == http.MethodOptions {
					r.Header.Set("Access-Control-Request-Method", "POST")
				}
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				wantStatus := http.StatusForbidden
				if c.allowed {
					wantStatus = http.StatusOK
					if method == http.MethodOptions {
						wantStatus = http.StatusNoContent
					} else if method == http.MethodPost || method == http.MethodPut {
						wantStatus = http.StatusUnauthorized
					}
				}
				if w.Code != wantStatus || reached != (c.allowed && method != http.MethodOptions) {
					t.Fatalf("status=%d reached=%v; want status=%d reached=%v", w.Code, reached, wantStatus, c.allowed && method != http.MethodOptions)
				}
				if c.allowed {
					if w.Header().Get("Access-Control-Allow-Origin") != c.origin || w.Header().Get("Vary") != "Origin" {
						t.Fatal("allowed origin was not reflected with Vary")
					}
				} else if w.Header().Get("Access-Control-Allow-Origin") != "" {
					t.Fatal("rejected origin received CORS access")
				}
				if w.Header().Get("Access-Control-Allow-Credentials") != "" {
					t.Fatal("credentialed CORS enabled")
				}
			})
		}
	}
}

func TestPreviewOriginStillRequiresOwnerProofForProtectedWrites(t *testing.T) {
	s := Server{Config: config.Config{AllowedOrigins: map[string]bool{"https://aggro.pro": true}}}
	policyID := strings.Repeat("a", 56)
	for _, c := range []struct {
		method, suffix, body string
		operation            operation
	}{
		{http.MethodPost, "/resync", `{}`, s.resync},
		{http.MethodPut, "", `{"twitter":"owner"}`, s.settings},
	} {
		for _, origin := range []string{"https://nft-market-89xtqjsko-yulegent.vercel.app", "https://unrelated.example"} {
			t.Run(c.method+origin, func(t *testing.T) {
				path := "https://api.aggro.pro/collections/cardano/" + policyID + c.suffix
				r := httptest.NewRequest(c.method, path, strings.NewReader(c.body))
				r.Header.Set("Origin", origin)
				r.SetPathValue("chain", "cardano")
				r.SetPathValue("policy", policyID)
				w := httptest.NewRecorder()
				s.middleware(s.wrap(c.operation, 0)).ServeHTTP(w, r)
				wantStatus, wantError := http.StatusUnauthorized, "Owner signature expired. Sign again."
				if origin == "https://unrelated.example" {
					wantStatus, wantError = http.StatusForbidden, "Origin is not allowed."
				}
				var body struct {
					Error string `json:"error"`
				}
				if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				if w.Code != wantStatus || body.Error != wantError {
					t.Fatalf("status=%d error=%q; want status=%d error=%q", w.Code, body.Error, wantStatus, wantError)
				}
			})
		}
	}
}
