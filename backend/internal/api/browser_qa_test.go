package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/registry"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5"
)

// Opt-in, loopback-only test harness: public Go handlers and real PostgreSQL
// serve the browser fixture. Its outage control and mock chain never ship in
// the backend executable or the public API.
func TestPublicCatalogBrowserQA(t *testing.T) {
	if os.Getenv("NFT_MARKET_PRIVATE_BROWSER_QA") != "true" {
		t.Skip("private browser harness not requested")
	}
	db := integrationDB(t)
	ctx := context.Background()
	raw, err := os.ReadFile("../../../apps/web/e2e/fixtures/public-catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var captured struct {
		Catalog  struct{ Collections, Listings, Offers, Sales []store.Document }
		Activity []store.Document
	}
	if err = json.Unmarshal(raw, &captured); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("NFT_MARKET_PRIVATE_VENUE_BROWSER_QA") == "true" {
		captured.Catalog.Listings = append(captured.Catalog.Listings, privateVenueBrowserListings(t, store.String(captured.Catalog.Collections[0], "policyId"))...)
	}
	for _, c := range captured.Catalog.Collections {
		_, err = db.Pool.Exec(ctx, `INSERT INTO collections(chain,policy_id,title,description,logo,banner,socials,owner_address,owner_stake_key,royalty_bps,title_owner_set,assets_complete,body) VALUES('cardano',$1,$2,$3,$4,$5,$6::jsonb,$7,$8,$9,true,true,$10::jsonb)`, c["policyId"], c["title"], c["description"], c["logo"], c["banner"], store.JSON(c["socials"]), c["ownerAddress"], c["ownerStakeKey"], store.Number(c, "royaltyBps"), store.JSON(c))
		if err != nil {
			t.Fatal(err)
		}
	}
	units := map[string]bool{}
	for _, l := range captured.Catalog.Listings {
		l["sellerStake"] = cardano.Stake(store.String(l, "seller"))
		asset, _ := l["asset"].(map[string]any)
		unit := store.String(asset, "unit")
		if !units[unit] {
			d := store.Document{"unit": unit, "quantity": asset["quantity"], "name": l["name"], "image": l["image"], "complete": true, "fetchedAt": time.Now().UnixMilli(), "createdAtSlot": int64(4492800), "description": l["description"], "traits": l["traits"]}
			if err = store.UpsertAsset(ctx, db.Pool, d); err != nil {
				t.Fatal(err)
			}
			units[unit] = true
		}
		at, _ := time.Parse(time.RFC3339Nano, store.String(l, "listedAt"))
		l["listedAtMs"] = at.UnixMilli()
		if err = store.UpsertListing(ctx, db.Pool, l, "private-browser"); err != nil {
			t.Fatal(err)
		}
	}
	for _, o := range captured.Catalog.Offers {
		if err = store.UpsertOffer(ctx, db.Pool, o, "private-browser"); err != nil {
			t.Fatal(err)
		}
	}
	for _, sale := range captured.Catalog.Sales {
		at, _ := time.Parse(time.RFC3339Nano, store.String(sale, "soldAt"))
		asset, _ := sale["asset"].(map[string]any)
		if _, err = db.Pool.Exec(ctx, `INSERT INTO sales(chain,id,collection_policy_id,unit,price_lovelace,sold_at_ms,body) VALUES('cardano',$1,$2,$3,$4,$5,$6::jsonb)`, sale["id"], sale["collectionPolicyId"], asset["unit"], sale["priceLovelace"], at.UnixMilli(), store.JSON(sale)); err != nil {
			t.Fatal(err)
		}
	}
	for _, event := range captured.Activity {
		at := store.Number(event, "at")
		if at == 0 {
			parsed, _ := time.Parse(time.RFC3339Nano, store.String(event, "at"))
			at = parsed.UnixMilli()
		}
		if _, err = db.Pool.Exec(ctx, `INSERT INTO activity(chain,id,policy_id,unit,at_ms,kind,body) VALUES('cardano',$1,$2,$3,$4,$5,$6::jsonb) ON CONFLICT DO NOTHING`, event["id"], event["policyId"], event["unit"], at, event["kind"], store.JSON(event)); err != nil {
			t.Fatal(err)
		}
	}

	seller := store.String(captured.Catalog.Collections[0], "ownerAddress")
	p := store.String(captured.Catalog.Collections[0], "policyId")
	heldUnit := p + "48656c64"
	if err = store.UpsertAsset(ctx, db.Pool, store.Document{"unit": heldUnit, "quantity": "1", "name": "Held", "image": "/art/token.svg", "complete": true, "fetchedAt": time.Now().UnixMilli(), "createdAtSlot": int64(4492800)}); err != nil {
		t.Fatal(err)
	}
	for _, c := range captured.Catalog.Collections {
		if err = db.WithTx(ctx, func(tx pgx.Tx) error { return store.RefreshCollection(ctx, tx, store.String(c, "policyId")) }); err != nil {
			t.Fatal(err)
		}
	}
	if err = db.RefreshHome(ctx); err != nil {
		t.Fatal(err)
	}
	hash := strings.Repeat("ab", 32)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/checkpoints" {
			fmt.Fprintf(w, `[{"slot_no":1000,"header_hash":%q}]`, hash)
			return
		}
		if r.Header.Get("Upgrade") == "websocket" {
			socket, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer socket.CloseNow()
			_, raw, err := socket.Read(r.Context())
			if err != nil {
				return
			}
			var request store.Document
			json.Unmarshal(raw, &request)
			socket.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": request["id"], "result": store.Document{"intersection": store.Document{"slot": 1000, "id": hash}}}))
			return
		}
		if strings.HasPrefix(r.URL.Path, "/matches/") {
			unit := heldUnit
			pattern := strings.TrimPrefix(r.URL.Path, "/matches/")
			if pieces := strings.Split(pattern, "."); len(pieces) == 2 {
				unit = pieces[0] + pieces[1]
			}
			body := []store.Document{{"transaction_id": strings.Repeat("cd", 32), "output_index": 0, "address": seller, "value": store.Document{"coins": "3000000", "assets": store.Document{unit[:56] + "." + unit[56:]: "1"}}, "created_at": store.Document{"slot_no": 1000, "header_hash": hash}}}
			json.NewEncoder(w).Encode(body)
			return
		}
		var request struct {
			Method string `json:"method"`
		}
		if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&request) != nil {
			http.Error(w, "unexpected private provider request", http.StatusBadRequest)
			return
		}
		switch request.Method {
		case "queryNetwork/genesisConfiguration":
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":"backend","result":{"networkMagic":764824073}}`)
		case "queryLedgerState/utxo":
			// The stake match already includes Held; this fixture has no extra
			// enterprise-address outputs. Batched queries return an array.
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":"backend","result":[]}`)
		default:
			http.Error(w, "unsupported private provider method", http.StatusBadRequest)
		}
	}))
	defer upstream.Close()
	port, err := strconv.Atoi(os.Getenv("PLAYWRIGHT_API_PORT"))
	if err != nil || port < 1024 || port > 65535 {
		t.Fatal("private harness requires explicit nonprivileged API port")
	}
	webPort, err := strconv.Atoi(os.Getenv("PLAYWRIGHT_PUBLIC_WEB_PORT"))
	if err != nil || webPort < 1024 || webPort > 65535 {
		t.Fatal("private harness requires explicit web port")
	}
	origin := fmt.Sprintf("http://127.0.0.1:%d", port)
	frontend := fmt.Sprintf("http://127.0.0.1:%d", webPort)
	c := config.Config{Public: config.Public{Network: "mainnet", NetworkMagic: 764824073, APIOrigin: origin, StorefrontOrigin: frontend}, KupoURL: upstream.URL, OgmiosURL: upstream.URL, AllowedOrigins: map[string]bool{frontend: true}, ADAUSDOverride: "0.5"}
	s := Server{DB: db, Provider: provider.New(c), Config: c}
	var readonly *readonlyWalletFixture
	if os.Getenv("NFT_MARKET_READONLY_WALLET_QA") == "true" {
		readonly = newReadonlyWalletFixture()
		s.Authorizer = readonly
	}
	handler := s.Handler()
	var mu sync.RWMutex
	failures := []string{}
	wrapped := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if readonly != nil && readonly.control(w, r) {
			return
		}
		if r.URL.Path == "/__fixture/failures" && r.Method == "POST" {
			var input struct {
				Paths []string `json:"paths"`
			}
			if json.NewDecoder(r.Body).Decode(&input) != nil {
				respond(w, 400, store.Document{"error": "invalid private outage control"})
				return
			}
			mu.Lock()
			failures = input.Paths
			mu.Unlock()
			// Each scenario represents a fresh client window; production rate-limit
			// correctness is covered separately against the same PostgreSQL implementation.
			if _, err := db.Pool.Exec(r.Context(), `DELETE FROM request_rate_limits`); err != nil {
				respond(w, 500, store.Document{"error": "private rate reset failed"})
				return
			}
			respond(w, 200, store.Document{"paths": input.Paths})
			return
		}
		mu.RLock()
		failed := false
		for _, prefix := range failures {
			if strings.HasPrefix(r.URL.Path, prefix) {
				failed = true
			}
		}
		mu.RUnlock()
		if failed {
			respond(w, 503, store.Document{"error": "Private Go API outage fixture."})
			return
		}
		handler.ServeHTTP(w, r)
	})
	listener, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: wrapped, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 35 * time.Second}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	stopped, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	select {
	case <-stopped.Done():
	case err = <-done:
		t.Fatal(err)
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err = server.Shutdown(shutdown); err != nil {
		server.Close()
		<-done
		t.Fatalf("private browser API shutdown failed: %v", err)
	}
	if err = <-done; !errors.Is(err, http.ErrServerClosed) {
		t.Fatalf("private browser API stopped unexpectedly: %v", err)
	}
}

// Presentation fixtures only: no live datum, signing API, or submission path.
// The separate venue browser harness replaces the wallet in a disposable copy.
func privateVenueBrowserListings(t *testing.T, policy string) []store.Document {
	t.Helper()
	owner, err := cardano.FromKeys(strings.Repeat("11", 28), strings.Repeat("22", 28), "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	stakeSeller, err := cardano.FromKeys(strings.Repeat("33", 28), strings.Repeat("22", 28), "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	tokenRiotSeller, err := cardano.FromKeys(strings.Repeat("11", 28), strings.Repeat("66", 28), "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	var out []store.Document
	for i, fixture := range []struct{ name, profile, seller, key string }{
		{"Wayup stake owner", "wayup-ask", stakeSeller, strings.Repeat("22", 28)},
		{"Wayup payment owner", "wayup-ask", owner, strings.Repeat("11", 28)},
		{"Wayup missing owner", "wayup-ask", stakeSeller, ""},
		{"Wayup wrong owner", "wayup-ask", stakeSeller, strings.Repeat("44", 28)},
		{"Token Riot payment owner", "tokenriot-market", tokenRiotSeller, strings.Repeat("11", 28)},
		{"JPG legacy owner recovery", "jpg-legacy-buysell", owner, strings.Repeat("11", 28)},
		{"Genesis v2 owner recovery", "genesis-v2", owner, strings.Repeat("11", 28)},
		{"Genesis v3 owner recovery", "genesis-v3", owner, strings.Repeat("11", 28)},
		{"Flipr owner recovery", "flipr-v1", owner, strings.Repeat("11", 28)},
		{"Flipr v2 owner recovery", "flipr-v2", owner, strings.Repeat("11", 28)},
	} {
		profile, ok := registry.MarketProfileByID(fixture.profile)
		if !ok {
			t.Fatalf("unknown private browser market profile %q", fixture.profile)
		}
		hash, err := cardano.Bytes(profile.PaymentHash)
		if err != nil {
			t.Fatal(err)
		}
		address, err := common.NewAddressFromParts(common.AddressTypeScriptNone, 1, hash, nil)
		if err != nil {
			t.Fatal(err)
		}
		assetName := fmt.Sprintf("%x", fixture.name)
		listing := store.Document{
			"id": "private-venue:" + fixture.name, "chain": "cardano", "venue": profile.Venue,
			"marketProfile": fixture.profile, "marketAddress": address.String(),
			"seller": fixture.seller, "name": fixture.name, "image": "/art/token.svg",
			"priceLovelace": "10000000", "collectionPolicyId": policy,
			"listedAt": "2026-10-21T00:00:00Z", "traits": []store.Document{},
			"utxo":  store.Document{"txHash": strings.Repeat(fmt.Sprintf("%02x", 0xd0+i), 32), "index": 0},
			"asset": store.Document{"policyId": policy, "assetName": assetName, "unit": policy + assetName, "quantity": "1"},
		}
		if fixture.key != "" {
			listing["marketOwnerKey"] = fixture.key
		}
		out = append(out, listing)
	}
	return out
}
