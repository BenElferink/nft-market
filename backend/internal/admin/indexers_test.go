package admin

import (
	"context"
	"encoding/json"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/store"
)

const integrationLock = 714903518

func integrationDB(t *testing.T) *store.DB {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL absent; PostgreSQL integration not run")
	}
	u, err := url.Parse(raw)
	if err != nil || !config.Loopback(u.Hostname()) || u.Path != "/aggro_go_ci" || u.RawQuery != "" {
		t.Fatal("integration tests require an unmodified loopback URL to aggro_go_ci")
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
	t.Cleanup(func() {
		_, _ = conn.Exec(ctx, "SELECT pg_advisory_unlock($1)", integrationLock)
		conn.Release()
		db.Close()
	})
	host, _, peerErr := net.SplitHostPort(conn.Conn().PgConn().Conn().RemoteAddr().String())
	if peerErr != nil || !config.Loopback(host) {
		t.Fatalf("unsafe integration peer %q: %v", host, peerErr)
	}
	var name string
	if err = conn.QueryRow(ctx, "SELECT current_database()").Scan(&name); err != nil || name != "aggro_go_ci" {
		t.Fatalf("unsafe integration database %q: %v", name, err)
	}
	if _, err = conn.Exec(ctx, "DROP SCHEMA public CASCADE; CREATE SCHEMA public"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	return db
}

func execSQL(t *testing.T, db *store.DB, sql string, args ...any) {
	t.Helper()
	if _, err := db.Pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func TestConsoleGrantsStayReadOnly(t *testing.T) {
	text, err := os.ReadFile(filepath.Join("..", "..", "migrations", "011_console.sql"))
	if err != nil {
		t.Fatal(err)
	}
	sqlText := string(text)
	for _, forbidden := range []string{"loyalty_", "media", "signed_write_receipts", "request_rate_limits", "fee_authorizations", "GRANT UPDATE", "GRANT ALL", "TO aggro_indexer", "TO aggro_api", "TO aggro_authorizer"} {
		if strings.Contains(sqlText, forbidden) {
			t.Fatalf("console migration widens access with %s", forbidden)
		}
	}
	if !strings.Contains(sqlText, "IF EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_console')") || !strings.Contains(sqlText, "GRANT SELECT, INSERT, DELETE ON console_samples TO aggro_console") {
		t.Fatal("console role grant is missing")
	}
	if !strings.Contains(sqlText, "indexer_jobs") || !strings.Contains(sqlText, "work_windows") || !strings.Contains(sqlText, "collections") {
		t.Fatal("console read grant is missing a dashboard table")
	}
}

func TestIndexerAggregates(t *testing.T) {
	db := integrationDB(t)
	execSQL(t, db, `INSERT INTO collections(chain,policy_id,body,catalog_cursor_slot,catalog_gap_parked,sync_status) VALUES ('cardano','aa','{}',50,true,'processing')`)
	execSQL(t, db, `INSERT INTO collections(chain,policy_id,body,assets_complete) VALUES ('cardano','bb','{}',true)`)
	execSQL(t, db, `INSERT INTO block_cursors(chain,height,slot,block_hash,updated_at) VALUES ('cardano',10,1000,$1,1700000000000)`, strings.Repeat("a", 64))
	execSQL(t, db, `INSERT INTO chain_history_cursor(chain,height,slot,block_hash,watch_hash,covered_slot,updated_at) VALUES ('cardano',9,900,'hist','watch',800,1)`)
	execSQL(t, db, `INSERT INTO chain_metadata_repair(chain,target_height,target_slot,target_hash,watch_hash,height,slot,state) VALUES ('cardano',11,1100,'th','wh',8,700,'scanning')`)
	execSQL(t, db, `INSERT INTO policy_shards(chain,shard,current_policy,lease_until) VALUES ('cardano',0,'aa',0),('cardano',1,NULL,0)`)
	execSQL(t, db, `INSERT INTO work_windows(id,pipeline,entity_key,start_slot,end_slot,pending,body) VALUES ('w-open','chain','aa',100,200,2,'{}'),('m-open','market','addr1',10,40,3,'{}')`)
	execSQL(t, db, `INSERT INTO work_windows(id,pipeline,entity_key,start_slot,end_slot,pending,body,completed_at) VALUES ('w-closed','chain','aa',1,50,0,'{}',now())`)
	execSQL(t, db, `INSERT INTO window_completions(window_id,item_key) VALUES ('w-open','item-1'),('m-open','item-1')`)
	execSQL(t, db, `INSERT INTO indexer_jobs(queue,payload) VALUES ('chain-indexer-discover','{"kind":"chain-discover"}'),('qa','{"kind":"ignored"}')`)
	execSQL(t, db, `INSERT INTO indexer_jobs(queue,payload,run_at) VALUES ('chain-indexer-policy','{"kind":"policy-window","policy":"aa"}',now()+interval '1 hour')`)
	execSQL(t, db, `INSERT INTO indexer_jobs(queue,payload,locked_until) VALUES ('chain-indexer-asset','{"kind":"sync-asset","policy":"aa"}',now()+interval '5 minutes'),('market-indexer-item','{"kind":"scan-output","address":"addr1"}',now()+interval '5 minutes')`)
	execSQL(t, db, `INSERT INTO indexer_jobs(queue,payload,finished_at) VALUES ('market-indexer','{}',now())`)
	execSQL(t, db, `WITH j AS (INSERT INTO indexer_jobs(queue,payload,finished_at,last_error) VALUES ('chain-indexer-policy','{"kind":"policy-window","policy":"aa"}',now(),'parked boom') RETURNING id) INSERT INTO queue_failures(job_id,queue,payload,parked_at) SELECT id,'chain-indexer-policy','{"kind":"policy-window","policy":"aa"}'::jsonb,now() FROM j`)
	execSQL(t, db, `WITH j AS (INSERT INTO indexer_jobs(queue,payload,finished_at) VALUES ('chain-indexer-discover','{"kind":"chain-discover"}',now()) RETURNING id) INSERT INTO queue_failures(job_id,queue,payload,resolved_at) SELECT id,'chain-indexer-discover','{"kind":"chain-discover"}'::jsonb,now() FROM j`)
	execSQL(t, db, `INSERT INTO index_sync_failures(id,chain,pipeline,entity_type,entity_key,reason,retryable,attempts,first_failed_at,last_failed_at,policy_id,body) VALUES ('sync-aa','cardano','chain','asset','unit-aa','metadata missing',true,1,1700000000000,1700000000000,'aa','{}')`)
	execSQL(t, db, `INSERT INTO index_sync_failures(id,chain,pipeline,entity_type,entity_key,reason,retryable,attempts,first_failed_at,last_failed_at,policy_id,resolved_at,body) VALUES ('sync-old','cardano','chain','asset','unit-old','done',true,1,1,1,'aa',1,'{}')`)
	execSQL(t, db, `INSERT INTO index_sync_failures(id,chain,pipeline,entity_type,entity_key,reason,retryable,attempts,first_failed_at,last_failed_at,venue_address,body) VALUES ('sync-market','cardano','market','window','addr1','window parked',false,1,1700000001000,1700000001000,'addr1','{}')`)
	execSQL(t, db, `INSERT INTO discover_addresses(chain,address,body) VALUES ('cardano','addr1','{"createdSlot":10,"spentSlot":7}')`)

	down := true
	s := newTestServer()
	s.DB = db
	s.PolicyPage = 1
	s.Tip = func(context.Context) (int64, error) {
		if down {
			return 0, errUnavailable
		}
		return 10000, nil
	}
	cookie := loginCookie(t, s)
	get := func(path string) *json.Decoder {
		t.Helper()
		rec := perform(s, http.MethodGet, path, cookie, consoleOrigin, "", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status %d %s", path, rec.Code, rec.Body.String())
		}
		return json.NewDecoder(strings.NewReader(rec.Body.String()))
	}

	clusterRec := perform(s, http.MethodGet, "/api/cluster", cookie, consoleOrigin, "", nil)
	var cluster clusterBody
	if json.Unmarshal(clusterRec.Body.Bytes(), &cluster) != nil || clusterRec.Code != http.StatusOK {
		t.Fatalf("cluster %d %s", clusterRec.Code, clusterRec.Body.String())
	}
	if cluster.Coverage.Tip != coverUnavailable || cluster.Coverage.Metrics != coverUnavailable || cluster.Disk.Postgres.Coverage != coverPartial || cluster.Disk.Postgres.LogicalBytes <= 0 || cluster.Disk.Postgres.VolumeUsedBytes != nil || cluster.Disk.Postgres.PVCCapacityBytes != nil || len(cluster.Namespaces) != 0 {
		t.Fatalf("empty workloads %+v", cluster)
	}

	var first indexBody
	if get("/api/indexers").Decode(&first) != nil {
		t.Fatal("indexers decode")
	}
	if first.Chain.TipSlot != nil || first.Chain.LagSlots != nil || first.Chain.Slot != 1000 || first.Chain.Height != 10 || first.Chain.Hash != strings.Repeat("a", 64) || first.Chain.StabilitySlots != 2160 {
		t.Fatalf("cursor while tip is down %+v", first.Chain)
	}
	if first.Chain.UpdatedAt != time.UnixMilli(1700000000000).UTC().Format(time.RFC3339) {
		t.Fatalf("updatedAt %s", first.Chain.UpdatedAt)
	}
	if first.Chain.History.CoveredSlot != 800 || first.Chain.History.Height != 9 || first.Chain.Repair.State != "scanning" || first.Chain.Repair.TargetSlot != 1100 {
		t.Fatalf("history/repair %+v %+v", first.Chain.History, first.Chain.Repair)
	}
	if len(first.Chain.Shards) != 2 || first.Chain.Shards[0].CurrentPolicy != "aa" || first.Chain.Shards[0].LeaseUntil != nil || first.Chain.Shards[1].Shard != 1 {
		t.Fatalf("shards %+v", first.Chain.Shards)
	}
	if first.Chain.Queues.Discover != (queueBody{Ready: 1, Unfinished: 1}) || first.Chain.Queues.Policy != (queueBody{Delayed: 1, Unfinished: 1}) || first.Chain.Queues.Asset != (queueBody{Leased: 1, Unfinished: 1}) {
		t.Fatalf("chain queues %+v", first.Chain.Queues)
	}
	if first.Market.Queues.Market != (queueBody{}) || first.Market.Queues.Item != (queueBody{Leased: 1, Unfinished: 1}) {
		t.Fatalf("market queues %+v", first.Market.Queues)
	}
	if first.Chain.Windows.Open != 1 || first.Chain.Windows.PendingAssets != 2 || first.Chain.Errors.Retryable != 1 || first.Chain.Errors.Parked != 1 {
		t.Fatalf("chain work %+v %+v", first.Chain.Windows, first.Chain.Errors)
	}
	if first.Market.Errors.Parked != 1 || first.Market.Errors.Retryable != 0 || first.Chain.Catalog.Incomplete != 1 || first.Chain.Catalog.GapParked != 1 {
		t.Fatalf("market errors %+v catalog %+v", first.Market.Errors, first.Chain.Catalog)
	}
	if len(first.Market.Addresses) != 1 || first.Market.Addresses[0].Address != "addr1" || first.Market.Addresses[0].CreatedSlot != 10 || first.Market.Addresses[0].SpentSlot != 7 || first.Market.Addresses[0].OpenWindows != 1 || first.Market.Addresses[0].Pending != 3 || first.Market.Addresses[0].TargetSlot != nil {
		t.Fatalf("address summary %+v", first.Market.Addresses)
	}

	down = false
	var caught indexBody
	if get("/api/indexers").Decode(&caught) != nil || caught.Chain.TipSlot == nil || *caught.Chain.TipSlot != 10000 || caught.Chain.LagSlots == nil || *caught.Chain.LagSlots != 6840 {
		t.Fatalf("lag %+v", caught.Chain)
	}
	if caught.Market.Addresses[0].TargetSlot == nil || *caught.Market.Addresses[0].TargetSlot != 7840 {
		t.Fatalf("target %+v", caught.Market.Addresses[0])
	}

	var page policiesBody
	if get("/api/indexers/chain/policies").Decode(&page) != nil || len(page.Policies) != 1 || page.NextCursor == nil || *page.NextCursor != "aa" {
		t.Fatalf("first policy page %+v", page)
	}
	row := page.Policies[0]
	if row.Policy != "aa" || row.PendingAssets != 2 || row.OpenWindows != 1 || math.Abs(row.Progress-0.333333) > 0.000001 || row.AssetsComplete || row.CursorSlot != 50 || !row.GapParked || row.SyncStatus != "processing" || row.Errors != 2 {
		t.Fatalf("policy aa %+v", row)
	}
	var next policiesBody
	if get("/api/indexers/chain/policies?cursor=aa").Decode(&next) != nil || len(next.Policies) != 1 || next.Policies[0].Policy != "bb" || !next.Policies[0].AssetsComplete || next.Policies[0].Errors != 0 || next.Policies[0].Progress != 0 || next.NextCursor != nil {
		t.Fatalf("second policy page %+v", next)
	}
	var detail policyDetail
	if get("/api/indexers/chain/policies/aa").Decode(&detail) != nil || len(detail.Windows) != 1 || detail.Windows[0].ID != "w-open" || detail.Windows[0].Pending != 2 || detail.Windows[0].Completed != 1 || math.Abs(detail.Windows[0].Progress-0.333333) > 0.000001 {
		t.Fatalf("windows %+v", detail.Windows)
	}
	if len(detail.Errors) != 2 || !hasError(detail.Errors, "queue", "parked boom", true, false) || !hasError(detail.Errors, "sync", "metadata missing", false, true) {
		t.Fatalf("policy errors %+v", detail.Errors)
	}
	var venue addressDetail
	if get("/api/indexers/market/addresses/addr1").Decode(&venue) != nil || venue.TipSlot == nil || *venue.TipSlot != 10000 || len(venue.Windows) != 1 || math.Abs(venue.Windows[0].Progress-0.25) > 0.000001 || !hasError(venue.Errors, "sync", "window parked", true, false) {
		t.Fatalf("venue %+v", venue)
	}
	var parked errorsBody
	if get("/api/indexers/errors?pipeline=chain&state=parked").Decode(&parked) != nil || len(parked.Errors) != 1 || parked.Errors[0].Message != "parked boom" || parked.Errors[0].Retryable {
		t.Fatalf("parked %+v", parked.Errors)
	}
	var retryable errorsBody
	if get("/api/indexers/errors?pipeline=chain&state=retryable").Decode(&retryable) != nil || len(retryable.Errors) != 1 || retryable.Errors[0].Message != "metadata missing" {
		t.Fatalf("retryable %+v", retryable.Errors)
	}
	var market errorsBody
	if get("/api/indexers/errors?pipeline=market&state=parked").Decode(&market) != nil || len(market.Errors) != 1 || market.Errors[0].Address != "addr1" {
		t.Fatalf("market errors %+v", market.Errors)
	}
	if perform(s, http.MethodGet, "/api/indexers/errors?state=nope", cookie, consoleOrigin, "", nil).Code != http.StatusBadRequest {
		t.Fatal("invalid error state accepted")
	}

	execSQL(t, db, `INSERT INTO console_samples(sampled_at,cpu_millis,memory_bytes) VALUES (now()-interval '8 days',1,1),(now()-interval '1 day',4,4)`)
	if err := s.recordSample(context.Background(), 7, 8); err != nil {
		t.Fatal(err)
	}
	var kept int
	if err := db.Pool.QueryRow(context.Background(), `SELECT count(*) FROM console_samples WHERE sampled_at < now()-interval '7 days'`).Scan(&kept); err != nil || kept != 0 {
		t.Fatalf("expired samples kept=%d err=%v", kept, err)
	}
	series := perform(s, http.MethodGet, "/api/cluster/series?range=7d", cookie, consoleOrigin, "", nil)
	var chart seriesBody
	if json.Unmarshal(series.Body.Bytes(), &chart) != nil || chart.Source != sourceSamples || len(chart.Points) == 0 || chart.Points[0].DiskUsedBytes != nil {
		t.Fatalf("sample series %+v %s", chart, series.Body.String())
	}
	ready := perform(s, http.MethodGet, "/health/ready", "", "", "", nil)
	if ready.Code != http.StatusOK || strings.Contains(ready.Body.String(), "cpuMillis") || strings.Contains(ready.Body.String(), "slot") {
		t.Fatalf("ready %d %s", ready.Code, ready.Body.String())
	}
}

func TestEmptyClusterAggregates(t *testing.T) {
	db := integrationDB(t)
	s := newTestServer()
	s.DB = db
	cookie := loginCookie(t, s)
	rec := perform(s, http.MethodGet, "/api/indexers", cookie, consoleOrigin, "", nil)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `"shards":null`) || strings.Contains(rec.Body.String(), `"addresses":null`) || !strings.Contains(rec.Body.String(), `"tipSlot":null`) || !strings.Contains(rec.Body.String(), `"lagSlots":null`) {
		t.Fatalf("empty indexers %d %s", rec.Code, rec.Body.String())
	}
	var body indexBody
	if json.Unmarshal(rec.Body.Bytes(), &body) != nil || body.Chain.Height != 0 || body.Chain.Slot != 0 || body.Chain.Windows.Open != 0 || body.Chain.Errors.Parked != 0 || len(body.Chain.Shards) != 0 || len(body.Market.Addresses) != 0 || body.Market.Queues.Item.Unfinished != 0 {
		t.Fatalf("empty summary %+v", body)
	}
	var page policiesBody
	policies := perform(s, http.MethodGet, "/api/indexers/chain/policies", cookie, consoleOrigin, "", nil)
	if json.Unmarshal(policies.Body.Bytes(), &page) != nil || len(page.Policies) != 0 || page.NextCursor != nil || strings.Contains(policies.Body.String(), `"policies":null`) {
		t.Fatalf("empty policies %s", policies.Body.String())
	}
	var errs errorsBody
	if json.Unmarshal(perform(s, http.MethodGet, "/api/indexers/errors", cookie, consoleOrigin, "", nil).Body.Bytes(), &errs) != nil || len(errs.Errors) != 0 {
		t.Fatal("empty database reported errors")
	}
	if perform(s, http.MethodGet, "/api/indexers/market/addresses/missing", cookie, consoleOrigin, "", nil).Code != http.StatusNotFound {
		t.Fatal("missing address was not a 404")
	}
	var regclass *string
	if err := db.Pool.QueryRow(context.Background(), `SELECT to_regclass('public.console_samples')::text`).Scan(&regclass); err != nil || regclass == nil || *regclass != "console_samples" {
		t.Fatalf("console_samples missing: %v %v", regclass, err)
	}
}

func hasError(rows []errorRow, source, message string, parked, retryable bool) bool {
	for _, row := range rows {
		if row.Source == source && row.Message == message && row.Parked == parked && row.Retryable == retryable && row.FailedAt != "" {
			if _, err := time.Parse(time.RFC3339, row.FailedAt); err == nil {
				return true
			}
		}
	}
	return false
}
