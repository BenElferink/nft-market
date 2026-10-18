package indexer

import (
	"context"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
	"math/big"
	"net"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

const integrationLock = 714903518 // shared with store/queue destructive integration fixtures
func integrationEngine(t testing.TB) *Engine {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL absent; PostgreSQL integration not run")
	}
	u, err := url.Parse(raw)
	if err != nil || !config.Loopback(u.Hostname()) || u.Path != "/aggro_go_ci" || u.RawQuery != "" {
		t.Fatal("integration tests require unmodified loopback URL to aggro_go_ci")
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
		t.Fatalf("unsafe integration database %q %q: %v", name, host, err)
	}
	if _, err = conn.Exec(ctx, "DROP SCHEMA IF EXISTS console_auth CASCADE; DROP SCHEMA IF EXISTS console_observe CASCADE; DROP SCHEMA public CASCADE; CREATE SCHEMA public"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	e := &Engine{DB: db, Queue: queue.Queue{DB: db}, Provider: provider.New(config.Config{Public: config.Public{Network: "mainnet"}})}
	t.Cleanup(e.Close)
	return e
}

// Private decoder context for synthetic fixtures; never installed in production
// or passed to Run as a mainnet contract release.
func installFixtureMarketRelease(e *Engine) {
	e.Provider.Config.Public.Release = &config.Release{Network: "mainnet", Scripts: map[string]config.Script{
		"ask": {Address: "market-fixture"}, "bid": {Address: "bid-fixture"}, "registry": {Address: "registry-fixture"},
	}}
}

func claimWork(t *testing.T, e *Engine, w Work) *queue.Job {
	t.Helper()
	ctx := context.Background()
	if _, err := queue.Enqueue(ctx, e.DB.Pool, "qa-indexer", w, "", 0); err != nil {
		t.Fatal(err)
	}
	j, err := e.Queue.Claim(ctx, "qa-indexer")
	if err != nil || j == nil {
		t.Fatalf("claim %v %v", j, err)
	}
	return j
}
func seedCollection(t *testing.T, e *Engine, p string, epoch, cursor int64) {
	t.Helper()
	ctx := context.Background()
	if err := store.EnsureCollection(ctx, e.DB.Pool, p); err != nil {
		t.Fatal(err)
	}
	_, err := e.DB.Pool.Exec(ctx, `UPDATE collections SET catalog_epoch=$2::bigint,catalog_cursor_slot=$3::bigint,body=body||jsonb_build_object('catalogEpoch',$2::bigint,'catalogCursorSlot',$3::bigint) WHERE policy_id=$1`, p, epoch, cursor)
	if err != nil {
		t.Fatal(err)
	}
}
func TestPolicyCursorIsMonotonic(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	seedCollection(t, e, p, 4, 200)
	if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error {
		return e.finishPolicyWindow(ctx, tx, Work{Policy: p, Epoch: 4, End: 100, Window: "older"})
	}); err != nil {
		t.Fatal(err)
	}
	row, err := e.DB.Collection(ctx, p)
	if err != nil || store.Number(row, "catalogCursorSlot") != 200 {
		t.Fatalf("cursor rewound %v %v", row, err)
	}
}
func TestStalePolicyCompletionCannotReleaseNewEpochLease(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	seedCollection(t, e, p, 2, 500)
	until := time.Now().Add(time.Hour).UnixMilli()
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO policy_shards(chain,shard,current_policy,lease_until) VALUES('cardano',0,$1,$2)`, p, until); err != nil {
		t.Fatal(err)
	}
	if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error {
		return e.finishPolicyWindow(ctx, tx, Work{Policy: p, Epoch: 1, End: 900, Window: "stale"})
	}); err != nil {
		t.Fatal(err)
	}
	var lease int64
	var policy *string
	if err := e.DB.Pool.QueryRow(ctx, "SELECT current_policy,lease_until FROM policy_shards WHERE shard=0").Scan(&policy, &lease); err != nil {
		t.Fatal(err)
	}
	if policy == nil || *policy != p || lease != until {
		t.Errorf("old epoch changed live shard policy=%v lease=%d want=%d", policy, lease, until)
	}
	var count int
	if err := e.DB.Pool.QueryRow(ctx, "SELECT count(*) FROM indexer_jobs WHERE payload->>'kind'='policy-window'").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Errorf("stale completion scheduled %d next windows", count)
	}
}
func TestStaleAssetCompletionDoesNotPublishOrRenewLease(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	unit := p + "41"
	seedCollection(t, e, p, 2, 500)
	until := time.Now().Add(time.Hour).UnixMilli()
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO policy_shards(chain,shard,current_policy,lease_until) VALUES('cardano',0,$1,$2)`, p, until); err != nil {
		t.Fatal(err)
	}
	w := Work{Kind: "sync-asset", Policy: p, Unit: unit, Epoch: 1}
	if err := e.Process(ctx, claimWork(t, e, w)); err != nil {
		t.Fatal(err)
	}
	a, err := e.DB.Asset(ctx, unit)
	if err != nil || a != nil {
		t.Fatalf("stale asset published %v %v", a, err)
	}
	var lease int64
	if err = e.DB.Pool.QueryRow(ctx, "SELECT lease_until FROM policy_shards WHERE shard=0").Scan(&lease); err != nil {
		t.Fatal(err)
	}
	if lease != until {
		t.Errorf("old epoch renewed/reduced current lease got=%d want=%d", lease, until)
	}
}
func TestCatalogPaginationExcludesFungibleAndReferenceAssets(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	seedCollection(t, e, p, 1, 100)
	for _, a := range []struct {
		Name, Quantity string
		Fetched        int64
	}{{"41", "1", 10}, {"42", "1", 10}, {"000643b043", "1", 20}, {"44", "2", 30}, {"45", "0", 40}} {
		d := store.Document{"unit": p + a.Name, "policyId": p, "assetName": a.Name, "quantity": a.Quantity, "name": a.Name, "image": "https://example.com/" + a.Name, "complete": true, "fetchedAt": a.Fetched}
		if err := store.UpsertAsset(ctx, e.DB.Pool, d); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error { return store.RefreshCollection(ctx, tx, p) }); err != nil {
		t.Fatal(err)
	}
	for offset, want := range []string{"41", "42"} {
		page, err := e.DB.Desk(ctx, p, 1, offset)
		if err != nil {
			t.Fatal(err)
		}
		listings := page["listings"].([]store.Document)
		if len(listings) != 1 || store.String(mapOf(listings[0]["asset"]), "unit") != p+want {
			t.Fatalf("page %d got %s", offset, store.JSON(page))
		}
		if page["hasMore"] != (offset == 0) {
			t.Errorf("page %d hasMore=%v", offset, page["hasMore"])
		}
	}
	row, err := e.DB.Collection(ctx, p)
	if err != nil || store.Number(row, "nftCount") != 2 {
		t.Fatalf("NFT count=%v error=%v", row, err)
	}
}

func TestPersistedActivityPreservesAmountsAndAssetIdentity(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	unit := p + "41"
	seedCollection(t, e, p, 1, 100)
	event := store.Document{"id": "sale:fixture", "chain": "cardano", "policyId": p, "unit": unit, "kind": "sale", "venue": "aggro", "name": "Fixture NFT", "image": "https://example.com/nft.png", "amountLovelace": "9007199254740993", "at": "2026-10-13T00:00:00Z", "atMs": int64(1791849600000)}
	if err := PersistEvent(ctx, e.DB.Pool, event); err != nil {
		t.Fatal(err)
	}
	rows, err := e.DB.Activity(ctx, p, unit)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("activity rows %v", rows)
	}
	if store.String(rows[0], "amountLovelace") != "9007199254740993" {
		t.Errorf("decimal-string activity amount lost %s", store.JSON(rows[0]))
	}
	if store.String(rows[0], "name") != "Fixture NFT" || store.String(rows[0], "title") == "" {
		t.Errorf("asset identity missing from activity presentation %s", store.JSON(rows[0]))
	}
}

func TestMarketWindowCursorAdvancesOnlyAfterAllDistinctItems(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	address := "market-fixture"
	parent := Work{Kind: "market-window", Address: address, Stream: "created", Start: 10, End: 20, Slot: 8000000, Window: "market-window"}
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO discover_addresses(chain,address,body) VALUES('cardano',$1,'{"createdSlot":10,"spentSlot":7,"createdWindow":"market-window","createdSpan":8000000}')`, address); err != nil {
		t.Fatal(err)
	}
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO work_windows(id,pipeline,entity_key,start_slot,end_slot,pending,body) VALUES('market-window','market',$1,10,20,2,$2::jsonb)`, address, store.JSON(parent)); err != nil {
		t.Fatal(err)
	}
	complete := func(item string) {
		t.Helper()
		if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error { return e.completeMarket(ctx, tx, Work{Window: parent.Window, Item: item}) }); err != nil {
			t.Fatal(err)
		}
	}
	complete("a")
	complete("a")
	state, err := e.marketState(ctx, parent)
	if err != nil {
		t.Fatal(err)
	}
	if store.Number(state, "createdSlot") != 10 || store.String(state, "createdWindow") != parent.Window {
		t.Fatalf("duplicate/partial completion advanced state %s", store.JSON(state))
	}
	complete("b")
	complete("b")
	state, err = e.marketState(ctx, parent)
	if err != nil {
		t.Fatal(err)
	}
	if store.Number(state, "createdSlot") != 20 || store.Number(state, "spentSlot") != 7 || store.String(state, "createdWindow") != "" || store.Number(state, "createdSpan") != MaximumMarketSpan {
		t.Fatalf("final completion state %s", store.JSON(state))
	}
	var pending, completed int
	if err = e.DB.Pool.QueryRow(ctx, `SELECT pending,(SELECT count(*) FROM window_completions WHERE window_id='market-window') FROM work_windows WHERE id='market-window'`).Scan(&pending, &completed); err != nil || pending != 0 || completed != 2 {
		t.Fatalf("durable completion pending=%d completed=%d error=%v", pending, completed, err)
	}
}

func TestSpendEventsPersistTheirActualTimestamps(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	unit := p + "41"
	seedCollection(t, e, p, 1, 100)
	listedAt := time.Date(2026, 10, 12, 0, 0, 0, 0, time.UTC)
	soldAt := listedAt.Add(24 * time.Hour)
	listing := store.Document{"id": "ask-fixture", "venue": "aggro", "seller": "seller", "collectionPolicyId": p, "asset": store.Document{"unit": unit}, "priceLovelace": "10000000", "name": "NFT", "postedAt": listedAt.Format(time.RFC3339), "utxo": store.Document{"txHash": strings.Repeat("c", 64), "index": 0}}
	events := EventsFromSpend(strings.Repeat("b", 64), soldAt, []store.Document{listing}, nil, nil, nil, []TxOutput{{Address: "buyer", Lovelace: big.NewInt(2000000), Units: []string{unit}}}, nil, map[string]SpendEvidence{"ask-fixture": {Action: "buy", Unit: unit}})
	if len(events) != 2 {
		t.Fatalf("opening/sale events missing %s", store.JSON(events))
	}
	for _, event := range events {
		if err := PersistEvent(ctx, e.DB.Pool, event); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := e.DB.Activity(ctx, p, unit)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("persisted events %v", rows)
	}
	if rows[0]["kind"] != "sale" || store.Number(rows[0], "atMs") != soldAt.UnixMilli() {
		t.Errorf("sale timestamp/order wrong %s", store.JSON(rows))
	}
	if rows[1]["kind"] != "list" || store.Number(rows[1], "atMs") != listedAt.UnixMilli() {
		t.Errorf("historical opening timestamp/order wrong %s", store.JSON(rows))
	}
}
