package indexer

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type historyCollectionCountingTx struct {
	pgx.Tx
	queries, aggregations, invalidations int
	policies                             []string
}

func (tx *historyCollectionCountingTx) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	tx.queries++
	if strings.Contains(sql, "WITH stats AS(") {
		tx.aggregations++
		tx.policies = append(tx.policies, args[0].(string))
	}
	// The artwork statement clears assets_complete only when asked to (last argument).
	if strings.Contains(sql, "assets_complete=false") || strings.Contains(sql, "assets_complete=CASE WHEN $2") && len(args) == 2 && args[1] == true {
		tx.invalidations++
	}
	return tx.Tx.Exec(ctx, sql, args...)
}
func (tx *historyCollectionCountingTx) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	tx.queries++
	return tx.Tx.Query(ctx, sql, args...)
}
func (tx *historyCollectionCountingTx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	tx.queries++
	// The artwork statement returns the row it chose.
	if strings.Contains(sql, "assets_complete=CASE WHEN $2") && len(args) == 2 && args[1] == true {
		tx.invalidations++
	}
	return tx.Tx.QueryRow(ctx, sql, args...)
}

func persistHistoryCollectionPull(ctx context.Context, e *Engine, tx pgx.Tx, blocks []Block, deferred bool) error {
	if len(blocks) == 1 {
		deferred = false
	}
	policies := map[string]*policyMediaState{}
	for _, block := range blocks {
		var err error
		if deferred {
			err = e.persistHistoryBlockDeferred(ctx, tx, block, policies)
		} else {
			err = e.persistHistoryBlock(ctx, tx, block)
		}
		if err != nil {
			return err
		}
	}
	if deferred {
		return e.refreshHistoryCollections(ctx, tx, policies)
	}
	return nil
}

func TestHistoryCollectionPullMatchesPerBlock(t *testing.T) {
	for _, mode := range []string{"automatic", "owner", "uploaded"} {
		t.Run(mode, func(t *testing.T) {
			e := integrationEngine(t)
			e.syncCollectionRefresh = true // these tests compare inline aggregation; deferral is covered in collection_refresh_test.go
			ctx := context.Background()
			p, q := strings.Repeat("a", 56), strings.Repeat("c", 56)
			for _, policy := range []string{p, q} {
				if err := store.EnsureCollection(ctx, e.DB.Pool, policy); err != nil {
					t.Fatal(err)
				}
			}
			// Uploaded artwork and explicit ownership each prevent automatic artwork replacement.
			if mode != "automatic" {
				logo := "https://example.com/owner"
				if mode == "uploaded" {
					logo = "https://example.com/media/upload"
				}
				if _, err := e.DB.Pool.Exec(ctx, `UPDATE collections SET title='Owner title',title_owner_set=true,media_owner_set=$1,logo=$2,banner=$2,body=body||jsonb_build_object('title','Owner title','logo',$2::text,'banner',$2::text) WHERE policy_id=$3`, mode == "owner", logo, p); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := e.DB.Pool.Exec(ctx, `WITH l AS (INSERT INTO listings(chain,id,collection_policy_id,unit,price_num,body) VALUES('cardano','listing',$1,$1||'01',7,'{}')), b AS (INSERT INTO offers(chain,id,policy_id,kind,amount_lovelace,body) VALUES('cardano','bid',$1,'collection','5','{}')) INSERT INTO market_volume_totals VALUES('cardano',$1,123)`, p); err != nil {
				t.Fatal(err)
			}
			blocks := []Block{
				{Slot: 100, Transactions: []store.Document{metadataTx(p, "01", "1", store.Document{"name": "Series 1", "image": "https://example.com/first"}), metadataTx(q, "01", "9007199254740993", nil)}},
				{Slot: 200, Transactions: []store.Document{metadataTx(p, "02", "1", store.Document{"name": "Series 2", "image": "https://example.com/latest"}), metadataTx(q, "01", "-2", nil)}},
				// Removing every imaged asset must retain the prior block's automatic artwork.
				{Slot: 300, Transactions: []store.Document{metadataTx(p, "01", "-1", nil), metadataTx(p, "02", "-1", nil)}},
			}
			var baseline string
			for _, deferred := range []bool{false, true} {
				tx, err := e.DB.Pool.Begin(ctx)
				if err != nil {
					t.Fatal(err)
				}
				counted := &historyCollectionCountingTx{Tx: tx}
				if err = persistHistoryCollectionPull(ctx, e, counted, blocks, deferred); err != nil {
					tx.Rollback(ctx)
					t.Fatal(err)
				}
				var snapshot string
				// Wall-clock fetch times are intentionally not compared across two executions;
				// per-block projection and canonical ledger values are compared in full otherwise.
				err = tx.QueryRow(ctx, `SELECT jsonb_build_object('collections',(SELECT jsonb_agg(to_jsonb(c)-'updated_at' ORDER BY policy_id) FROM collections c),'assets',(SELECT jsonb_agg((to_jsonb(a)-'fetched_at'-'body')||jsonb_build_object('body',body-'fetchedAt') ORDER BY unit) FROM assets a),'history',(SELECT jsonb_agg(to_jsonb(h) ORDER BY unit) FROM chain_history_assets h))::text`).Scan(&snapshot)
				if err != nil {
					tx.Rollback(ctx)
					t.Fatal(err)
				}
				var logo, latest, quantity string
				var complete bool
				err = tx.QueryRow(ctx, `SELECT logo,body->>'latestMintImage',assets_complete FROM collections WHERE policy_id=$1`, p).Scan(&logo, &latest, &complete)
				if err != nil || latest != "" || complete {
					tx.Rollback(ctx)
					t.Fatal(logo, latest, complete, err)
				}
				want := "https://example.com/latest"
				if mode == "owner" {
					want = "https://example.com/owner"
				}
				if mode == "uploaded" {
					want = "https://example.com/media/upload"
				}
				if logo != want {
					tx.Rollback(ctx)
					t.Fatalf("logo=%q want=%q", logo, want)
				}
				if err = tx.QueryRow(ctx, `SELECT quantity FROM assets WHERE unit=$1`, q+"01").Scan(&quantity); err != nil || quantity != "9007199254740991" {
					tx.Rollback(ctx)
					t.Fatal(quantity, err)
				}
				if deferred {
					if snapshot != baseline {
						tx.Rollback(ctx)
						t.Fatalf("deferred final state differs\nbaseline %s\ndeferred %s", baseline, snapshot)
					}
					if counted.aggregations != 2 || counted.invalidations != 5 {
						tx.Rollback(ctx)
						t.Fatal(counted.aggregations, counted.invalidations)
					}
					if strings.Join(counted.policies, ",") != p+","+q {
						tx.Rollback(ctx)
						t.Fatal("refresh order", counted.policies)
					}
				} else {
					baseline = snapshot
					if counted.aggregations != 5 {
						tx.Rollback(ctx)
						t.Fatal(counted.aggregations)
					}
				}
				if err = tx.Rollback(ctx); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestHistoryCollectionDeferredAtomicFailureAndCancellation(t *testing.T) {
	e := integrationEngine(t)
	e.syncCollectionRefresh = true // these tests compare inline aggregation; deferral is covered in collection_refresh_test.go
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	blocks := []Block{{Slot: 100, Transactions: []store.Document{metadataTx(p, "01", "1", store.Document{"image": "https://example.com/a"})}}}
	for _, failure := range []string{"rollback", "cancel", "refresh"} {
		t.Run(failure, func(t *testing.T) {
			err := e.DB.WithTx(ctx, func(tx pgx.Tx) error {
				policies := map[string]*policyMediaState{}
				if err := e.persistHistoryBlockDeferred(ctx, tx, blocks[0], policies); err != nil {
					return err
				}
				if failure == "rollback" {
					return errors.New("injected fenced failure")
				}
				if failure == "refresh" {
					if _, err := tx.Exec(ctx, `ALTER TABLE collections RENAME COLUMN asset_count TO missing_asset_count`); err != nil {
						return err
					}
					return e.refreshHistoryCollections(ctx, tx, policies)
				}
				canceled, cancel := context.WithCancel(ctx)
				cancel()
				return e.refreshHistoryCollections(canceled, tx, policies)
			})
			if err == nil {
				t.Fatal("failed pull accepted")
			}
			var count int
			if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM assets)+(SELECT count(*) FROM chain_history_assets)+(SELECT count(*) FROM collections)`).Scan(&count); err != nil || count != 0 {
				t.Fatal("failed pull leaked state", count, err)
			}
		})
	}
}

// Baseline uses the unchanged per-block wrapper (nil accumulator); the shared
// ingestion body differs from bebb341 only by that branch. Each measured pull
// rolls back so both modes consume identical seeded assets and mint payloads.
func BenchmarkHistoryCollectionPull(b *testing.B) {
	for _, size := range []int{100, 1000, 10000} {
		for _, blocks := range []int{1, 8, 32} {
			for _, deferred := range []bool{false, true} {
				mode := "baseline"
				if deferred {
					mode = "coalesced"
				}
				b.Run(fmt.Sprintf("assets=%d/blocks=%d/%s", size, blocks, mode), func(b *testing.B) {
					e := integrationEngine(b)
					ctx := context.Background()
					p := strings.Repeat("a", 56)
					if err := store.EnsureCollection(ctx, e.DB.Pool, p); err != nil {
						b.Fatal(err)
					}
					if _, err := e.DB.Pool.Exec(ctx, `WITH seeded AS (INSERT INTO chain_history_assets(unit,policy_id,quantity,first_slot,updated_slot) SELECT $1||lpad(to_hex(n),8,'0'),$1,1,10,10 FROM generate_series(1,$2::int) n RETURNING unit,policy_id) INSERT INTO assets(chain,unit,policy_id,asset_name,quantity,complete,fetched_at,created_at_slot,name,image,body,collection_stem) SELECT 'cardano',unit,policy_id,substr(unit,57),'1',true,1,10,'Series '||unit,'https://example.com/seed','{}','Series' FROM seeded`, p, size); err != nil {
						b.Fatal(err)
					}
					pull := make([]Block, blocks)
					for i := range pull {
						pull[i] = Block{Slot: int64(100 + i), Transactions: []store.Document{metadataTx(p, fmt.Sprintf("%08x", size+i+1), "1", store.Document{"name": "Series new", "image": "https://example.com/new"})}}
					}
					queries, aggregations := 0, 0
					b.ReportAllocs()
					b.ResetTimer()
					for range b.N {
						tx, err := e.DB.Pool.Begin(ctx)
						if err != nil {
							b.Fatal(err)
						}
						counted := &historyCollectionCountingTx{Tx: tx}
						err = persistHistoryCollectionPull(ctx, e, counted, pull, deferred)
						rollbackErr := tx.Rollback(ctx)
						if err != nil {
							b.Fatal(err)
						}
						if rollbackErr != nil {
							b.Fatal(rollbackErr)
						}
						queries += counted.queries
						aggregations += counted.aggregations
					}
					b.StopTimer()
					b.ReportMetric(float64(queries)/float64(b.N), "queries/op")
					b.ReportMetric(float64(aggregations)/float64(b.N), "aggregations/op")
				})
			}
		}
	}
}

func TestHistoryCollectionDeferredMintImageTieBreaks(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	if err := store.EnsureCollection(ctx, e.DB.Pool, p); err != nil {
		t.Fatal(err)
	}
	// The reference image is excluded; ordinary assets compare slot first, then
	// fetched_at, then hexadecimal asset_name. Values are fixed across modes.
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO assets(chain,unit,policy_id,asset_name,quantity,created_at_slot,fetched_at,image,body) VALUES
 ('cardano',$1||'01',$1,'01','1',1000,100,'https://example.com/old','{}'),
 ('cardano',$1||'02',$1,'02','1',1000,200,'https://example.com/winner','{}'),
 ('cardano',$1||'03',$1,'03','1',1000,100,'https://example.com/tie','{}'),
 ('cardano',$1||'000643b004',$1,'000643b004','1',2000,300,'https://example.com/reference','{}')`, p); err != nil {
		t.Fatal(err)
	}
	for _, deferred := range []bool{false, true} {
		tx, err := e.DB.Pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		pull := []Block{{Slot: 100, Transactions: []store.Document{metadataTx(p, "04", "1", nil)}}, {Slot: 101, Transactions: []store.Document{metadataTx(p, "05", "1", nil)}}}
		if err = persistHistoryCollectionPull(ctx, e, tx, pull, deferred); err != nil {
			tx.Rollback(ctx)
			t.Fatal(err)
		}
		var latest string
		if err = tx.QueryRow(ctx, `SELECT body->>'latestMintImage' FROM collections WHERE policy_id=$1`, p).Scan(&latest); err != nil || latest != "https://example.com/winner" {
			tx.Rollback(ctx)
			t.Fatal(latest, err)
		}
		if _, err = tx.Exec(ctx, `UPDATE assets SET fetched_at=100 WHERE unit=$1`, p+"02"); err != nil {
			tx.Rollback(ctx)
			t.Fatal(err)
		}
		if err = persistHistoryCollectionPull(ctx, e, tx, []Block{{Slot: 102, Transactions: []store.Document{metadataTx(p, "06", "1", nil)}}}, deferred); err != nil {
			tx.Rollback(ctx)
			t.Fatal(err)
		}
		if err = tx.QueryRow(ctx, `SELECT body->>'latestMintImage' FROM collections WHERE policy_id=$1`, p).Scan(&latest); err != nil || latest != "https://example.com/tie" {
			tx.Rollback(ctx)
			t.Fatal(latest, err)
		}
		if err = tx.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHistoryCollectionDeferredConcurrentOwnerAndMarket(t *testing.T) {
	e := integrationEngine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p := strings.Repeat("a", 56)
	if err := store.EnsureCollection(ctx, e.DB.Pool, p); err != nil {
		t.Fatal(err)
	}
	owner, err := e.DB.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Rollback(context.Background())
	if _, err = owner.Exec(ctx, `UPDATE collections SET title='Concurrent owner',title_owner_set=true,media_owner_set=true,logo='https://example.com/owned',banner='https://example.com/owned',body=body||'{"title":"Concurrent owner","logo":"https://example.com/owned","banner":"https://example.com/owned"}'::jsonb WHERE policy_id=$1`, p); err != nil {
		t.Fatal(err)
	}
	projection, err := e.DB.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer projection.Rollback(context.Background())
	var pid uint32
	if err = projection.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- persistHistoryCollectionPull(ctx, e, projection, []Block{{Slot: 99}, {Slot: 100, Transactions: []store.Document{metadataTx(p, "01", "1", store.Document{"name": "Automatic 1", "image": "https://example.com/automatic"})}}}, true)
	}()
	// Synchronize on the actual database lock wait, not a timing assumption.
	for {
		var blocked bool
		if err = e.DB.Pool.QueryRow(ctx, `SELECT cardinality(pg_blocking_pids($1))>0`, pid).Scan(&blocked); err != nil {
			t.Fatal(err)
		}
		if blocked {
			break
		}
		select {
		case err = <-done:
			t.Fatalf("projection did not wait for owner: %v", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(5 * time.Millisecond):
		}
	}
	if _, err = owner.Exec(ctx, `WITH l AS (INSERT INTO listings(chain,id,collection_policy_id,unit,price_num,body) VALUES('cardano','concurrent',$1,$1||'01',11,'{}')), b AS (INSERT INTO offers(chain,id,policy_id,kind,amount_lovelace,body) VALUES('cardano','concurrent',$1,'collection','9','{}')) INSERT INTO market_volume_totals VALUES('cardano',$1,456)`, p); err != nil {
		t.Fatal(err)
	}
	if err = store.RefreshMarketCollection(ctx, owner, p); err != nil {
		t.Fatal(err)
	}
	if err = owner.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	if err = projection.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	var title, logo, banner, floor, bid, volume, latest string
	if err = e.DB.Pool.QueryRow(ctx, `SELECT title,logo,banner,floor_lovelace,best_bid_lovelace,volume_lovelace,body->>'latestMintImage' FROM collections WHERE policy_id=$1`, p).Scan(&title, &logo, &banner, &floor, &bid, &volume, &latest); err != nil {
		t.Fatal(err)
	}
	if title != "Concurrent owner" || logo != "https://example.com/owned" || banner != logo || floor != "11" || bid != "9" || volume != "456" || latest != "https://example.com/automatic" {
		t.Fatal(title, logo, banner, floor, bid, volume, latest)
	}
}

func TestHistoryCollectionDeferredCIP68SpendsAndBurn(t *testing.T) {
	e := integrationEngine(t)
	e.syncCollectionRefresh = true // these tests compare inline aggregation; deferral is covered in collection_refresh_test.go
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	ref, user := p+"000643b001", p+"000de14001"
	address := historyAddress(t, "1")
	datum := func(name string) string {
		raw, err := cardano.Encode(map[string]any{"name": name, "image": "https://example.com/" + name})
		if err != nil {
			t.Fatal(err)
		}
		return hex.EncodeToString(raw)
	}
	a, b, c := strings.Repeat("b", 64), strings.Repeat("c", 64), strings.Repeat("d", 64)
	seed := historyRawTx(a, []any{}, []any{historyRawOutput(address, "2000000", ref, "1", datum("first"))}, store.Document{p: store.Document{ref[56:]: "1", user[56:]: "1"}})
	move := historyRawTx(b, []any{historyBatchInput(a)}, []any{historyRawOutput(address, "2000000", ref, "1", datum("second"))}, nil)
	burn := historyRawTx(c, []any{historyBatchInput(b)}, []any{}, store.Document{p: store.Document{ref[56:]: "-1", user[56:]: "-1"}})
	blocks := []Block{{Slot: 100, Transactions: []store.Document{seed}}, {Slot: 200, Transactions: []store.Document{move}}, {Slot: 300, Transactions: []store.Document{burn}}}
	var baseline string
	for _, deferred := range []bool{false, true} {
		tx, err := e.DB.Pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		counted := &historyCollectionCountingTx{Tx: tx}
		if err = persistHistoryCollectionPull(ctx, e, counted, blocks, deferred); err != nil {
			tx.Rollback(ctx)
			t.Fatal(err)
		}
		var snapshot string
		err = tx.QueryRow(ctx, `SELECT jsonb_build_object('collections',(SELECT jsonb_agg(to_jsonb(c)-'updated_at' ORDER BY policy_id) FROM collections c),'assets',(SELECT jsonb_agg((to_jsonb(a)-'fetched_at'-'body')||jsonb_build_object('body',body-'fetchedAt') ORDER BY unit) FROM assets a),'ledger',(SELECT jsonb_agg(to_jsonb(h) ORDER BY unit) FROM chain_history_assets h),'outputs',(SELECT jsonb_agg(to_jsonb(o) ORDER BY outref) FROM chain_history_outputs o),'transactions',(SELECT jsonb_agg(to_jsonb(t) ORDER BY transaction_id) FROM chain_history_transactions t))::text`).Scan(&snapshot)
		if err != nil {
			tx.Rollback(ctx)
			t.Fatal(err)
		}
		var assets, spent int
		var logo, latest string
		err = tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM assets),(SELECT count(*) FROM chain_history_outputs WHERE spent_slot IS NOT NULL),logo,body->>'latestMintImage' FROM collections WHERE policy_id=$1`, p).Scan(&assets, &spent, &logo, &latest)
		if err != nil || assets != 0 || spent != 2 || logo != "https://example.com/second" || latest != "" {
			tx.Rollback(ctx)
			t.Fatal(assets, spent, logo, latest, err)
		}
		if deferred {
			if snapshot != baseline {
				tx.Rollback(ctx)
				t.Fatalf("CIP68 coalescing changed ledger/output/asset/collection snapshot\n%s\n%s", baseline, snapshot)
			}
			if counted.aggregations != 1 || counted.invalidations != 3 {
				tx.Rollback(ctx)
				t.Fatal(counted.aggregations, counted.invalidations)
			}
		} else {
			baseline = snapshot
			if counted.aggregations != 3 {
				tx.Rollback(ctx)
				t.Fatal(counted.aggregations)
			}
		}
		if err = tx.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

// Control for pulls whose policies never repeat: coalescing must be evaluated
// against this shape as well as the favorable repeated-policy matrix.
func BenchmarkHistoryCollectionDistinctPolicies(b *testing.B) {
	for _, blocks := range []int{8, 32} {
		for _, deferred := range []bool{false, true} {
			mode := "baseline"
			if deferred {
				mode = "coalesced"
			}
			b.Run(fmt.Sprintf("assets=100/blocks=%d/%s", blocks, mode), func(b *testing.B) {
				e := integrationEngine(b)
				ctx := context.Background()
				pull := make([]Block, blocks)
				for i := range pull {
					p := fmt.Sprintf("%056x", i+1)
					if err := store.EnsureCollection(ctx, e.DB.Pool, p); err != nil {
						b.Fatal(err)
					}
					if _, err := e.DB.Pool.Exec(ctx, `WITH seeded AS (INSERT INTO chain_history_assets(unit,policy_id,quantity,first_slot,updated_slot) SELECT $1||lpad(to_hex(n),8,'0'),$1,1,10,10 FROM generate_series(1,100) n RETURNING unit,policy_id) INSERT INTO assets(chain,unit,policy_id,asset_name,quantity,complete,fetched_at,created_at_slot,name,image,body,collection_stem) SELECT 'cardano',unit,policy_id,substr(unit,57),'1',true,1,10,'Series '||unit,'https://example.com/seed','{}','Series' FROM seeded`, p); err != nil {
						b.Fatal(err)
					}
					pull[i] = Block{Slot: int64(100 + i), Transactions: []store.Document{metadataTx(p, "ffffffff", "1", store.Document{"name": "Series new", "image": "https://example.com/new"})}}
				}
				queries, aggregations := 0, 0
				b.ReportAllocs()
				b.ResetTimer()
				for range b.N {
					tx, err := e.DB.Pool.Begin(ctx)
					if err != nil {
						b.Fatal(err)
					}
					counted := &historyCollectionCountingTx{Tx: tx}
					err = persistHistoryCollectionPull(ctx, e, counted, pull, deferred)
					rollbackErr := tx.Rollback(ctx)
					if err != nil {
						b.Fatal(err)
					}
					if rollbackErr != nil {
						b.Fatal(rollbackErr)
					}
					queries += counted.queries
					aggregations += counted.aggregations
				}
				b.StopTimer()
				b.ReportMetric(float64(queries)/float64(b.N), "queries/op")
				b.ReportMetric(float64(aggregations)/float64(b.N), "aggregations/op")
			})
		}
	}
}

func TestHistoryCollectionDeferredReferenceWithoutCollection(t *testing.T) {
	e := integrationEngine(t)
	e.syncCollectionRefresh = true // these tests compare inline aggregation; deferral is covered in collection_refresh_test.go
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	ref := p + "000643b001"
	a := strings.Repeat("b", 64)
	raw := historyRawTx(a, []any{}, []any{historyRawOutput(historyAddress(t, "1"), "2000000", ref, "1", "")}, nil)
	err := e.DB.WithTx(ctx, func(tx pgx.Tx) error {
		counted := &historyCollectionCountingTx{Tx: tx}
		if err := persistHistoryCollectionPull(ctx, e, counted, []Block{{Slot: 100, Transactions: []store.Document{raw}}, {Slot: 101, Transactions: []store.Document{historyRawTx(strings.Repeat("c", 64), []any{historyBatchInput(a)}, []any{}, nil)}}}, true); err != nil {
			return err
		}
		if counted.aggregations != 1 || counted.invalidations != 2 {
			t.Fatal(counted.aggregations, counted.invalidations)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var complete bool
	var count int
	if err = e.DB.Pool.QueryRow(ctx, `SELECT assets_complete,on_chain_asset_count FROM collections WHERE policy_id=$1`, p).Scan(&complete, &count); err != nil || complete || count != 0 {
		t.Fatal(complete, count, err)
	}
}

func TestHistoryCollectionDeferredBurnThenPartialRemint(t *testing.T) {
	e := integrationEngine(t)
	e.syncCollectionRefresh = true // these tests compare inline aggregation; deferral is covered in collection_refresh_test.go
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	unit := p + "01"
	blocks := []Block{
		{Slot: 100, Transactions: []store.Document{metadataTx(p, "01", "1", store.Document{"name": "Series first", "image": "https://example.com/original"})}},
		{Slot: 200, Transactions: []store.Document{metadataTx(p, "01", "-1", nil)}},
		{Slot: 300, Transactions: []store.Document{metadataTx(p, "01", "1", store.Document{"name": "Series remint"})}},
	}
	var baseline string
	for _, deferred := range []bool{false, true} {
		tx, err := e.DB.Pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		counted := &historyCollectionCountingTx{Tx: tx}
		if err = persistHistoryCollectionPull(ctx, e, counted, blocks, deferred); err != nil {
			tx.Rollback(ctx)
			t.Fatal(err)
		}
		var name, image, quantity, logo, latest, standard string
		var count int
		var first, projectedFirst int64
		err = tx.QueryRow(ctx, `SELECT a.name,a.image,a.quantity,a.created_at_slot,h.first_slot,c.logo,c.body->>'latestMintImage',c.asset_count,c.metadata_standard FROM assets a JOIN chain_history_assets h ON h.unit=a.unit JOIN collections c ON c.chain=a.chain AND c.policy_id=a.policy_id WHERE a.unit=$1`, unit).Scan(&name, &image, &quantity, &projectedFirst, &first, &logo, &latest, &count, &standard)
		if err != nil || name != "Series remint" || image != "https://example.com/original" || quantity != "1" || first != 100 || projectedFirst != 100 || logo != image || latest != image || count != 1 || standard != "cip-25" {
			tx.Rollback(ctx)
			t.Fatal(name, image, quantity, first, projectedFirst, logo, latest, count, standard, err)
		}
		var snapshot string
		err = tx.QueryRow(ctx, `SELECT jsonb_build_object('asset',(SELECT (to_jsonb(a)-'fetched_at'-'body')||jsonb_build_object('body',body-'fetchedAt') FROM assets a WHERE unit=$1),'source',(SELECT to_jsonb(h) FROM chain_history_assets h WHERE unit=$1),'collection',(SELECT to_jsonb(c)-'updated_at' FROM collections c WHERE policy_id=$2))::text`, unit, p).Scan(&snapshot)
		if err != nil {
			tx.Rollback(ctx)
			t.Fatal(err)
		}
		if deferred {
			if snapshot != baseline {
				tx.Rollback(ctx)
				t.Fatalf("partial remint differs from per-block metadata/supply/artwork\n%s\n%s", baseline, snapshot)
			}
			if counted.aggregations != 1 {
				tx.Rollback(ctx)
				t.Fatal(counted.aggregations)
			}
		} else {
			baseline = snapshot
			if counted.aggregations != 3 {
				tx.Rollback(ctx)
				t.Fatal(counted.aggregations)
			}
		}
		// The burn block evaluates the media statement; the final remint only
		// inserts a row (its image is preserved), so its evaluation is skipped
		// until the end-of-pull catch-up, which keeps artwork exact at commit.
		wantInvalidations := 3
		if counted.invalidations != wantInvalidations {
			tx.Rollback(ctx)
			t.Fatal(counted.invalidations)
		}
		if err = tx.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHistoryCollectionDeferredMalformedLaterBlockRollsBack(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	address := historyAddress(t, "1")
	e.Venues = []Venue{{"jpg-v3", address}}
	first := metadataTx(p, "01", "1", store.Document{"name": "Series first", "image": "https://example.com/first"})
	first["outputs"] = []any{historyRawOutput(address, "2000000", p+"01", "1", "")}
	malformed := historyRawTx(strings.Repeat("c", 64), []any{}, []any{}, nil)
	malformed["outputs"] = "invalid"
	var invalidations, aggregations int
	err := e.DB.WithTx(ctx, func(tx pgx.Tx) error {
		counted := &historyCollectionCountingTx{Tx: tx}
		err := persistHistoryCollectionPull(ctx, e, counted, []Block{{Slot: 100, Transactions: []store.Document{first}}, {Slot: 200, Transactions: []store.Document{malformed}}}, true)
		invalidations, aggregations = counted.invalidations, counted.aggregations
		return err
	})
	if err == nil || invalidations != 1 || aggregations != 0 {
		t.Fatal("malformed later block did not fail after earlier deferred writes", invalidations, aggregations, err)
	}
	var rows int
	err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM chain_history_assets)+(SELECT count(*) FROM chain_history_outputs)+(SELECT count(*) FROM chain_history_transactions)+(SELECT count(*) FROM chain_history_datums)+(SELECT count(*) FROM spent_market_outputs)+(SELECT count(*) FROM assets)+(SELECT count(*) FROM collections)`).Scan(&rows)
	if err != nil || rows != 0 {
		t.Fatal("malformed later block leaked ledger/asset/collection effects", rows, err)
	}
}
