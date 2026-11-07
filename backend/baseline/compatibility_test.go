package baseline_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/baseline"
	"github.com/benelferink/nft-market/backend/internal/api"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/loyalty"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func runtimeDB(t *testing.T, owner *pgx.Conn, group string) *store.DB {
	t.Helper()
	password := "runtime_flow_fixture_0123456789_ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	if err := baseline.ProvisionLogin(context.Background(), owner, group, password); err != nil {
		t.Fatal(err)
	}
	spec, _ := baseline.LoginForGroup(group)
	u, _ := url.Parse(os.Getenv("BASELINE_TEST_DATABASE_URL"))
	u.User = url.UserPassword(spec.Name, password)
	c, err := pgxpool.ParseConfig(u.String())
	if err != nil {
		t.Fatal("runtime config failed")
	}
	c.MaxConns = 2
	c.ConnConfig.RuntimeParams = map[string]string{"search_path": baseline.SearchPath}
	c.AfterConnect = func(ctx context.Context, c *pgx.Conn) error { return baseline.Verify(ctx, c, group) }
	pool, err := pgxpool.NewWithConfig(context.Background(), c)
	if err != nil {
		t.Fatal("runtime pool failed")
	}
	t.Cleanup(pool.Close)
	return &store.DB{Pool: pool}
}

func TestPostgreSQL18RoleLimitedPublicCatalogueAndResyncPersistence(t *testing.T) {
	owner := fixture(t)
	apply(t, owner)
	broker := runtimeDB(t, owner, "aggro_render_broker")
	public := runtimeDB(t, owner, "aggro_render_api")
	ctx := context.Background()
	policy := strings.Repeat("a", 56)
	unit := policy + "01"
	if err := store.EnsureCollection(ctx, broker.Pool, policy); err != nil {
		t.Fatal("broker collection projection", err)
	}
	asset := store.Document{"unit": unit, "quantity": "1", "name": "Exact baseline NFT", "image": "ipfs://fixture", "complete": true, "fetchedAt": int64(10), "createdAtSlot": int64(100)}
	if err := store.UpsertAsset(ctx, broker.Pool, asset); err != nil {
		t.Fatal("broker asset projection", err)
	}
	listing := store.Document{"chain": "cardano", "id": "fixture-listing", "venue": "aggro", "utxo": store.Document{"txHash": strings.Repeat("c", 64), "index": 0}, "listedAt": "1970-01-01T00:00:01Z", "image": "ipfs://fixture", "collectionPolicyId": policy, "unit": unit, "seller": "fixture-seller", "priceLovelace": "9007199254740993", "listedAtMs": int64(1000), "asset": store.Document{"unit": unit, "policyId": policy, "assetName": "01", "quantity": "1"}, "name": "Exact baseline NFT"}
	if err := store.UpsertListing(ctx, broker.Pool, listing, "fixture"); err != nil {
		t.Fatal("broker market projection", err)
	}
	cfg := config.Config{Public: config.Public{Network: "mainnet", NetworkMagic: 764824073}}
	server := api.Server{DB: public, Config: cfg, Provider: provider.New(cfg)}
	handler := server.Handler()
	for _, path := range []string{"/collections", "/collections/cardano/" + policy, "/assets/cardano/" + unit, "/collections/cardano/" + policy + "/desk", "/listings/page", "/sales/page", "/activity/page", "/home", "/search?q=Exact"} {
		response := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.RemoteAddr = "127.0.0.1:10000"
		handler.ServeHTTP(response, request)
		if response.Code != 200 {
			t.Fatalf("public %s: status=%d body=%s", path, response.Code, response.Body.String())
		}
		if path == "/assets/cardano/"+unit && (!strings.Contains(response.Body.String(), unit) || !strings.Contains(response.Body.String(), "9007199254740993")) {
			t.Fatal("public asset lost exact identity or price", response.Body.String())
		}
	}
	// Execute production queue persistence under the API capability in the same
	// transaction as its authenticated resync state/receipt, without any signing.
	err := public.WithTx(ctx, func(tx pgx.Tx) error {
		if _, e := tx.Exec(ctx, "UPDATE collections SET catalog_epoch=1,catalog_cursor_slot=0,catalog_window=NULL,catalog_etag=NULL,catalog_gap_parked=false,catalog_retryable_errors=0,assets_complete=false,sync_status='queued',body=body||'{\"syncStatus\":\"queued\"}' WHERE policy_id=$1", policy); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, "UPDATE index_sync_failures SET resolved_at=1,retryable=false WHERE policy_id=$1", policy); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, "INSERT INTO signed_write_receipts(id,created_at) VALUES('fixture-resync',1)"); e != nil {
			return e
		}
		_, e := queue.Enqueue(ctx, tx, "chain-indexer-policy", store.Document{"kind": "policy-window", "policy": policy, "epoch": 1}, "fixture-resync", 0)
		return e
	})
	if err != nil {
		t.Fatal("API atomic resync persistence", err)
	}
	// The API can enqueue but cannot claim a job or change its claim token.
	if _, err = public.Pool.Exec(ctx, "UPDATE indexer_jobs SET claim_token=claim_token+1"); err == nil {
		t.Fatal("API gained worker claim authority")
	}
	job, err := (queue.Queue{DB: broker}).Claim(ctx, "chain-indexer-policy")
	if err != nil || job == nil {
		t.Fatal("broker cannot claim API work", err)
	}
}

func TestPostgreSQL18RoleLimitedWalletAuthentication(t *testing.T) {
	owner := fixture(t)
	apply(t, owner)
	db := runtimeDB(t, owner, "aggro_render_authorizer")
	address, err := cardano.FromKeys(strings.Repeat("a", 56), strings.Repeat("b", 56), "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	service := loyalty.Service{DB: db}
	challenge, err := service.Challenge(context.Background(), "mainnet", loyalty.Wallet{ChangeAddress: address})
	if err != nil {
		t.Fatal("wallet authentication challenge", err)
	}
	if challenge.ChallengeID == "" || challenge.Message == "" || challenge.Address == "" || !challenge.ExpiresAt.After(time.Now()) {
		t.Fatal("incomplete wallet authentication challenge")
	}
	var actor, network string
	if err = db.Pool.QueryRow(context.Background(), "SELECT actor,network FROM loyalty_challenges WHERE id=$1", challenge.ChallengeID).Scan(&actor, &network); err != nil || actor == "" || network != "mainnet" {
		t.Fatal("private challenge identity", err)
	}
	// No program activation, credits, or authorization envelope is created by a
	// passive wallet-authentication challenge.
	var count int
	if err = owner.QueryRow(context.Background(), "SELECT (SELECT count(*) FROM application.loyalty_programs)+(SELECT count(*) FROM application.loyalty_credits)+(SELECT count(*) FROM authorizer.fee_authorizations)").Scan(&count); err != nil || count != 0 {
		t.Fatal("authentication created trading state", count, err)
	}
}

func TestPostgreSQL18BrokerRetentionFunctionCallers(t *testing.T) {
	owner := fixture(t)
	apply(t, owner)
	broker := runtimeDB(t, owner, "aggro_render_broker")
	ctx := context.Background()
	var pending, pinned bool
	if err := broker.Pool.QueryRow(ctx, `SELECT accepted_datum_pending($1,$2),evidence_archive_pinned($3)`, strings.Repeat("b", 64)+"#0", strings.Repeat("a", 64), int64(9999)).Scan(&pending, &pinned); err != nil || pending || pinned {
		t.Fatal("broker retained evidence lookup", err)
	}
	_, err := broker.Pool.Exec(ctx, `INSERT INTO indexer_jobs(queue,payload,idempotency_key,finished_at) VALUES('chain', '{"kind":"fixture","metadata":{"large":"private-detail"},"match":{"transaction_id":"fixture-tx","output_index":0}}'::jsonb,'retention-fixture',clock_timestamp()-interval '15 days')`)
	if err != nil {
		t.Fatal(err)
	}
	q := queue.Queue{DB: broker}
	if err = q.PruneHistory(ctx, "chain"); err != nil {
		t.Fatal("actual broker queue retention", err)
	}
	var pruned, receipt bool
	if err = broker.Pool.QueryRow(ctx, `SELECT detail_pruned_at IS NOT NULL,payload ? 'evidenceReceipt' AND NOT payload ? 'metadata' AND NOT payload ? 'match' FROM indexer_jobs WHERE idempotency_key='retention-fixture'`).Scan(&pruned, &receipt); err != nil || !pruned || !receipt {
		t.Fatal("retention did not preserve compact evidence receipt", err)
	}
}
