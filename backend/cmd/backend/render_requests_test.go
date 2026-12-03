package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/baseline"
	"github.com/benelferink/nft-market/backend/internal/api"
	"github.com/benelferink/nft-market/backend/internal/broker"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/serviceauth"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/internal/testdb"
	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestRenderRequestsRestrictedPG18OwnerWithoutIngestion(t *testing.T) {
	owner := testdb.Open(t)
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	conn, err := owner.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const password = "requests_fixture_0123456789_ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	err = baseline.ProvisionLogin(ctx, conn.Conn(), "aggro_render_broker", password)
	conn.Release()
	if err != nil {
		t.Fatal(err)
	}
	pc := owner.Config().Copy()
	pc.ConnConfig.User = "aggro_render_broker_login"
	pc.ConnConfig.Password = password
	pc.MaxConns = 2
	pc.AfterConnect = func(ctx context.Context, c *pgx.Conn) error { return baseline.Verify(ctx, c, "aggro_render_broker") }
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	credentials := standbyCertificates(t)
	cert := credentials(serviceauth.Broker)
	t.Setenv("SERVICE_CA_FILE", cert.CAFile)
	t.Setenv("SERVICE_CERT_FILE", cert.CertFile)
	t.Setenv("SERVICE_KEY_FILE", cert.KeyFile)
	// If the active composition runs, its archive/Adder construction must fail.
	// No AWS or Adder endpoint is available in this isolated fixture.
	t.Setenv("EVIDENCE_ARCHIVE_ENABLED", "true")
	t.Setenv("EVIDENCE_ARCHIVE_BUCKET", "")
	t.Setenv("AWS_REGION", "invalid")
	t.Setenv("AWS_ROLE_ARN", "invalid")
	t.Setenv("AWS_WEB_IDENTITY_TOKEN_FILE", "/absent/requests-fixture-token")
	unit, hash := strings.Repeat("a", 56)+"01", strings.Repeat("b", 64)
	wallet, err := cardano.FromKeys(strings.Repeat("c", 56), strings.Repeat("d", 56), "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	slot, err := provider.CurrentSlot("mainnet", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	slot--
	var calls, unexpected atomic.Int32
	var wrongNetwork atomic.Bool
	ogmios := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		socket, err := websocket.Accept(w, r, nil)
		if err != nil {
			unexpected.Add(1)
			return
		}
		defer socket.CloseNow()
		for {
			_, raw, err := socket.Read(r.Context())
			if err != nil {
				return
			}
			var req store.Document
			if json.Unmarshal(raw, &req) != nil {
				unexpected.Add(1)
				return
			}
			var result any
			switch store.String(req, "method") {
			case "queryNetwork/genesisConfiguration":
				magic := 764824073
				if wrongNetwork.Load() {
					magic = 2
				}
				result = store.Document{"networkMagic": magic}
			case "queryLedgerState/tip":
				result = store.Document{"slot": slot, "id": hash}
			case "acquireLedgerState":
				params, _ := req["params"].(map[string]any)
				point, _ := params["point"].(map[string]any)
				if store.Number(point, "slot") != slot || store.String(point, "id") != hash {
					unexpected.Add(1)
					return
				}
				result = store.Document{"acquired": "ledgerState", "point": store.Document{"slot": slot, "id": hash}}
			case "queryLedgerState/utxo":
				params, _ := req["params"].(map[string]any)
				refs, _ := params["outputReferences"].([]any)
				if len(refs) != 1 {
					unexpected.Add(1)
					return
				}
				ref, _ := refs[0].(map[string]any)
				tx, _ := ref["transaction"].(map[string]any)
				if store.String(tx, "id") != hash || store.Number(ref, "index") != 0 {
					unexpected.Add(1)
					return
				}
				result = []store.Document{{"transaction": store.Document{"id": hash}, "index": 0, "address": wallet, "value": store.Document{"ada": store.Document{"lovelace": 2000000}, unit[:56]: store.Document{unit[56:]: 1}}}}
			default:
				unexpected.Add(1)
				return
			}
			if socket.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": req["id"], "result": result})) != nil {
				return
			}
		}
	}))
	defer ogmios.Close()
	kupo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch {
		case r.URL.Path == "/matches/"+unit[:56]+"."+unit[56:] && len(r.URL.Query()) == 1 && r.URL.Query().Has("unspent"):
			fmt.Fprintf(w, `[{"transaction_id":%q,"output_index":0,"address":%q,"value":{"coins":2000000,"assets":{%q:1}}}]`, hash, wallet, unit[:56]+"."+unit[56:])
		default:
			unexpected.Add(1)
			w.WriteHeader(500)
		}
	}))
	defer kupo.Close()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	c := config.Config{BrokerMode: config.BrokerRequests, HistorySource: "adder", Listen: address, Public: config.Public{Network: "mainnet", NetworkMagic: 764824073}, OgmiosURL: ogmios.URL, KupoURL: kupo.URL, AdderBridgePath: "/absent/requests-bridge", ProviderAdmission: config.ProviderAdmission{Required: true}}
	done := make(chan error, 1)
	go func() { done <- runRenderBroker(ctx, ctx, &store.DB{Pool: pool}, c) }()
	client := standbyClient(t, credentials(serviceauth.API))
	defer func() {
		client.CloseIdleConnections()
		cancel()
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Error(err)
			}
		case <-time.After(3 * time.Second):
			t.Error("request broker did not drain")
		}
	}()
	origin := "https://" + address
	for {
		resp, err := client.Get(origin + "/health/live")
		if err == nil {
			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode != 200 {
				t.Fatal("request broker not live")
			}
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("request broker did not start")
		case <-time.After(20 * time.Millisecond):
		}
	}
	resp, err := client.Get(origin + "/health/ready")
	if err != nil {
		t.Fatal(err)
	}
	raw, readErr := io.ReadAll(resp.Body)
	resp.Body.Close()
	if readErr != nil || resp.StatusCode != 503 || string(raw) != "{\"mode\":\"requests\",\"ok\":false,\"ready\":false}\n" {
		t.Fatalf("request mode overstated readiness: status=%d body=%s", resp.StatusCode, raw)
	}
	denied := standbyClient(t, credentials(serviceauth.Broker))
	defer denied.CloseIdleConnections()
	resp, err = denied.Get(origin + "/health/live")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatal("request mode admitted broker identity")
	}
	if calls.Load() != 0 {
		t.Fatal("request-only startup contacted providers")
	}
	remote, err := broker.NewClient(origin, credentials(serviceauth.API))
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()
	upstream := provider.New(c)
	upstream.Remote = remote
	public := (&api.Server{Config: c, Provider: upstream}).Handler()
	lookup := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/assets/cardano/"+unit+"/owner", nil).WithContext(ctx)
		w := httptest.NewRecorder()
		public.ServeHTTP(w, r)
		return w
	}
	// Provider identity validation is still mandatory before ownership results.
	// Since #404 the endpoint answers a typed unknown instead of a 503.
	wrongNetwork.Store(true)
	if w := lookup(); w.Code != 200 || strings.Contains(w.Body.String(), wallet) || !strings.Contains(w.Body.String(), `"reason":"unavailable"`) {
		t.Fatalf("wrong-network owner admitted: %d %s", w.Code, w.Body.String())
	}
	wrongNetwork.Store(false)
	w := lookup()
	want := fmt.Sprintf("{\"address\":%q,\"stakeAddress\":%q}\n", wallet, cardano.Stake(wallet))
	if w.Code != 200 || w.Body.String() != want {
		t.Fatalf("live owner failed: status=%d body=%s", w.Code, w.Body.String())
	}
	var admitted int64
	if err := pool.QueryRow(ctx, `SELECT COALESCE(sum(requests_admitted+sessions_admitted),0)::bigint FROM operations.provider_admission_metrics() WHERE network='mainnet'`).Scan(&admitted); err != nil || admitted < 4 {
		t.Fatalf("normal durable admission bypassed: admitted=%d err=%v", admitted, err)
	}
	before := calls.Load()
	authorizer, err := broker.NewClient(origin, credentials(serviceauth.Authorizer))
	if err != nil {
		t.Fatal(err)
	}
	defer authorizer.Close()
	if _, err := authorizer.Submit(ctx, "00"); !errors.Is(err, config.ErrMarketInactive) {
		t.Fatalf("requests mode admitted submit: %v", err)
	}
	if calls.Load() != before {
		t.Fatal("rejected submit contacted provider")
	}
	// Remove only the fixture login group's request-reservation capability.
	// The server/collector remain alive; the real provider path must fail closed
	// on the SQL denial before dialing instead of bypassing shared admission.
	const revoke = `REVOKE EXECUTE ON FUNCTION operations.provider_request_reserve(text,text,text,smallint,integer) FROM aggro_render_broker`
	if _, err := owner.Exec(ctx, revoke); err != nil {
		t.Fatal(err)
	}
	// Since #404 a failed read answers the recently read owner or a typed
	// unknown, never a 5xx; the provider must still not be contacted.
	if w := lookup(); w.Code != 200 || (w.Body.String() != want && !strings.Contains(w.Body.String(), `"reason":"unavailable"`)) {
		t.Fatalf("missing SQL admission answer: %d %s", w.Code, w.Body.String())
	}
	if calls.Load() != before {
		t.Fatal("missing admission contacted provider")
	}
	for _, table := range []string{"operations.indexer_jobs", "operations.chain_history_cursor", "catalogue.chain_history_transactions"} {
		var count int
		if err := owner.QueryRow(ctx, "SELECT count(*) FROM "+table).Scan(&count); err != nil || count != 0 {
			t.Fatalf("requests mode started ingestion %s: count=%d err=%v", table, count, err)
		}
	}
	if unexpected.Load() != 0 {
		t.Fatal("request mode opened an unexpected provider operation")
	}
}

func TestRenderRequestsRejectsUnsafeComposition(t *testing.T) {
	if err := runRenderRequestBroker(context.Background(), nil, config.Config{BrokerMode: config.BrokerRequests, Activation: config.Activation{MarketIsLive: true}}); err == nil {
		t.Fatal("live request composition admitted")
	}
}
