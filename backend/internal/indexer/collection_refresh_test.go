package indexer

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

// claimCollectionRefresh claims one pending collection-refresh job regardless
// of its debounce delay, leaving every other job in the queue untouched.
func claimCollectionRefresh(ctx context.Context, e *Engine) (*queue.Job, error) {
	var j queue.Job
	err := e.DB.Pool.QueryRow(ctx, `UPDATE indexer_jobs SET locked_until=now()+interval '120 seconds',attempts=attempts+1,claim_token=claim_token+1 WHERE id=(SELECT id FROM indexer_jobs WHERE queue='chain-indexer-policy' AND finished_at IS NULL AND payload->>'kind'='collection-refresh' AND (locked_until IS NULL OR locked_until<=now()) ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED) RETURNING id::text,queue,payload,attempts,claim_token`).Scan(&j.ID, &j.Queue, &j.Payload, &j.Attempts, &j.Token)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	return &j, err
}

// drainCollectionRefresh runs every pending collection-refresh job, ignoring
// the debounce delay, and returns how many ran.
func drainCollectionRefresh(t testing.TB, e *Engine) int {
	t.Helper()
	ctx := context.Background()
	count := 0
	for count < 100 {
		j, err := claimCollectionRefresh(ctx, e)
		if err != nil {
			t.Fatal(err)
		}
		if j == nil {
			return count
		}
		if err = e.Process(ctx, j); err != nil {
			t.Fatal(err)
		}
		count++
	}
	t.Fatal("collection refresh did not drain")
	return count
}

func pendingCollectionRefreshes(t testing.TB, e *Engine) map[string]int {
	t.Helper()
	rows, err := e.DB.Pool.Query(context.Background(), `SELECT payload->>'policy',count(*) FROM indexer_jobs WHERE queue='chain-indexer-policy' AND finished_at IS NULL AND payload->>'kind'='collection-refresh' GROUP BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var policy string
		var n int
		if err = rows.Scan(&policy, &n); err != nil {
			t.Fatal(err)
		}
		out[policy] = n
	}
	return out
}

// collectionSnapshot renders every collection column and its body, minus the
// wall-clock updated_at, for exact comparison.
func collectionSnapshot(t testing.TB, q store.Querier) string {
	t.Helper()
	var snapshot string
	if err := q.QueryRow(context.Background(), `SELECT COALESCE(jsonb_agg(to_jsonb(c)-'updated_at'-'created_at' ORDER BY policy_id)::text,'[]') FROM collections c`).Scan(&snapshot); err != nil {
		t.Fatal(err)
	}
	var facets string
	if err := q.QueryRow(context.Background(), `SELECT COALESCE(jsonb_agg(to_jsonb(f) ORDER BY policy_id,trait,value)::text,'[]') FROM collection_trait_facets f`).Scan(&facets); err != nil {
		t.Fatal(err)
	}
	return snapshot + facets
}

func commitHistoryPull(t testing.TB, e *Engine, blocks []Block) {
	t.Helper()
	ctx := context.Background()
	if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error {
		return persistHistoryCollectionPull(ctx, e, tx, blocks, true)
	}); err != nil {
		t.Fatal(err)
	}
}

func collectionRefreshFixtureBlocks(p, q string) []Block {
	return []Block{
		{Slot: 100, Transactions: []store.Document{metadataTx(p, "01", "1", store.Document{"name": "Series 1", "image": "https://example.com/first"}), metadataTx(q, "01", "1", nil)}},
		{Slot: 200, Transactions: []store.Document{metadataTx(p, "02", "1", store.Document{"name": "Series 2", "image": "https://example.com/latest"}), metadataTx(q, "02", "1", nil)}},
	}
}

func TestHistoryCollectionRefreshDeferredFromDiscoverCommit(t *testing.T) {
	p, q := strings.Repeat("a", 56), strings.Repeat("c", 56)
	var snapshots [2]string
	for i, synchronous := range []bool{true, false} {
		i, synchronous := i, synchronous
		t.Run(map[bool]string{true: "synchronous", false: "deferred"}[synchronous], func(t *testing.T) {
			e := integrationEngine(t)
			e.syncCollectionRefresh = synchronous
			ctx := context.Background()
			for _, policy := range []string{p, q} {
				if err := store.EnsureCollection(ctx, e.DB.Pool, policy); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := e.DB.Pool.Exec(ctx, `WITH l AS (INSERT INTO listings(chain,id,collection_policy_id,unit,price_num,body) VALUES('cardano','listing',$1,$1||'01',7,'{}')), b AS (INSERT INTO offers(chain,id,policy_id,kind,amount_lovelace,body) VALUES('cardano','bid',$1,'collection','5','{}')) INSERT INTO market_volume_totals VALUES('cardano',$1,123)`, p); err != nil {
				t.Fatal(err)
			}
			commitHistoryPull(t, e, collectionRefreshFixtureBlocks(p, q))
			if synchronous {
				if n := len(pendingCollectionRefreshes(t, e)); n != 0 {
					t.Fatal("synchronous baseline queued jobs", n)
				}
			} else {
				var count int64
				if err := e.DB.Pool.QueryRow(ctx, `SELECT COALESCE(on_chain_asset_count,0) FROM collections WHERE policy_id=$1`, p).Scan(&count); err != nil || count != 0 {
					t.Fatal("aggregation ran inside the discover commit", count, err)
				}
				if got := drainCollectionRefresh(t, e); got != 2 {
					t.Fatal("jobs", got)
				}
			}
			snapshots[i] = collectionSnapshot(t, e.DB.Pool)
		})
	}
	if snapshots[0] != snapshots[1] {
		t.Fatalf("deferred collections differ from synchronous\nsync     %s\ndeferred %s", snapshots[0], snapshots[1])
	}
	if !strings.Contains(snapshots[1], `"on_chain_asset_count": 2`) {
		t.Fatal("fixture did not aggregate", snapshots[1])
	}
}

func TestHistoryCollectionRefreshDebouncedAcrossPulls(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	p, q := strings.Repeat("a", 56), strings.Repeat("c", 56)
	commitHistoryPull(t, e, collectionRefreshFixtureBlocks(p, q))
	commitHistoryPull(t, e, []Block{{Slot: 300, Transactions: []store.Document{metadataTx(p, "03", "1", store.Document{"name": "Series 3", "image": "https://example.com/third"})}}})
	commitHistoryPull(t, e, []Block{{Slot: 400}, {Slot: 500, Transactions: []store.Document{metadataTx(q, "03", "1", nil)}}})
	pending := pendingCollectionRefreshes(t, e)
	if len(pending) != 2 || pending[p] != 1 || pending[q] != 1 {
		t.Fatal("want one pending job per policy", pending)
	}
	var delayed int
	if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM indexer_jobs WHERE payload->>'kind'='collection-refresh' AND run_at>now()+interval '5 seconds'`).Scan(&delayed); err != nil || delayed != 2 {
		t.Fatal("jobs are not debounced", delayed, err)
	}
	if got := drainCollectionRefresh(t, e); got != 2 {
		t.Fatal("jobs", got)
	}
	var total, other int64
	if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT on_chain_asset_count FROM collections WHERE policy_id=$1),(SELECT on_chain_asset_count FROM collections WHERE policy_id=$2)`, p, q).Scan(&total, &other); err != nil || total != 3 || other != 3 {
		t.Fatal(total, other, err)
	}
	// A pull after the job finished queues a fresh one.
	commitHistoryPull(t, e, []Block{{Slot: 600, Transactions: []store.Document{metadataTx(p, "04", "1", nil)}}})
	if pending = pendingCollectionRefreshes(t, e); pending[p] != 1 || len(pending) != 1 {
		t.Fatal(pending)
	}
}

func TestHistoryCollectionRefreshIgnoresAdvisoryLock(t *testing.T) {
	e := integrationEngine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	p, q := strings.Repeat("a", 56), strings.Repeat("c", 56)
	commitHistoryPull(t, e, collectionRefreshFixtureBlocks(p, q))
	holder, err := e.DB.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Rollback(context.Background())
	if _, err = holder.Exec(ctx, "SELECT pg_advisory_xact_lock(714903519)"); err != nil {
		t.Fatal(err)
	}
	done := make(chan int, 1)
	go func() { done <- drainCollectionRefresh(t, e) }()
	select {
	case got := <-done:
		if got != 2 {
			t.Fatal("jobs", got)
		}
	case <-ctx.Done():
		t.Fatal("refresh job blocked on the advisory lock")
	}
	var count int64
	if err = e.DB.Pool.QueryRow(ctx, `SELECT on_chain_asset_count FROM collections WHERE policy_id=$1`, p).Scan(&count); err != nil || count != 2 {
		t.Fatal(count, err)
	}
}

func TestHistoryCollectionRefreshConcurrentCommitBothOrders(t *testing.T) {
	p, q := strings.Repeat("a", 56), strings.Repeat("c", 56)
	for _, order := range []string{"job-first", "discover-first"} {
		t.Run(order, func(t *testing.T) {
			e := integrationEngine(t)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			commitHistoryPull(t, e, collectionRefreshFixtureBlocks(p, q))
			job, err := claimCollectionRefresh(ctx, e)
			if err != nil || job == nil {
				t.Fatal(job, err)
			}
			var w Work
			if err = json.Unmarshal(job.Payload, &w); err != nil {
				t.Fatal(w, err)
			}
			// Contend on whichever policy the claimed job refreshes.
			p := w.Policy
			next := []Block{{Slot: 300, Transactions: []store.Document{metadataTx(p, "03", "1", store.Document{"name": "Series 3", "image": "https://example.com/third"})}}}
			// A third session holds the collection row so both contenders queue
			// on it in a known order (Postgres grants row locks first come, first
			// served); releasing it lets them run strictly one after the other.
			blocker, err := e.DB.Pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer blocker.Rollback(context.Background())
			if _, err = blocker.Exec(ctx, `SELECT policy_id FROM collections WHERE chain='cardano' AND policy_id=$1 FOR UPDATE`, p); err != nil {
				t.Fatal(err)
			}
			jobDone, pullDone := make(chan error, 1), make(chan error, 1)
			runJob := func() { jobDone <- e.refreshCollectionJob(ctx, job, w) }
			runPull := func() {
				pullDone <- e.DB.WithTx(ctx, func(tx pgx.Tx) error { return persistHistoryCollectionPull(ctx, e, tx, next, true) })
			}
			first, second := runJob, runPull
			if order == "discover-first" {
				first, second = runPull, runJob
			}
			waitBlocked := func(want int) {
				for {
					var n int
					if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND cardinality(pg_blocking_pids(pid))>0`).Scan(&n); err != nil {
						t.Fatal(err)
					}
					if n >= want {
						return
					}
					select {
					case <-ctx.Done():
						t.Fatal("contender never blocked on the collection row", n, want)
					case <-time.After(5 * time.Millisecond):
					}
				}
			}
			go first()
			waitBlocked(1)
			go second()
			waitBlocked(2)
			if err = blocker.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			for _, ch := range []chan error{jobDone, pullDone} {
				select {
				case err = <-ch:
					if err != nil {
						t.Fatal(err)
					}
				case <-ctx.Done():
					t.Fatal("deadlock or stall")
				}
			}
			// Whatever interleaving ran, a final refresh must converge on the truth.
			drainCollectionRefresh(t, e)
			var total, nfts int64
			if err = e.DB.Pool.QueryRow(ctx, `SELECT on_chain_asset_count,nft_count FROM collections WHERE policy_id=$1`, p).Scan(&total, &nfts); err != nil || total != 3 || nfts != 3 {
				t.Fatal(total, nfts, err)
			}
			var latest, unit string
			if err = e.DB.Pool.QueryRow(ctx, `SELECT body->>'latestMintImage',body->>'latestMintUnit' FROM collections WHERE policy_id=$1`, p).Scan(&latest, &unit); err != nil || latest != "https://example.com/third" || unit != p+"03" {
				t.Fatal(latest, unit, err)
			}
		})
	}
}

func TestHistoryCollectionLatestMintUnitMatchesLogoBeforeRefresh(t *testing.T) {
	for _, burned := range []bool{false, true} {
		name := "live"
		if burned {
			name = "latest-burned"
		}
		t.Run(name, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			p := strings.Repeat("a", 56)
			blocks := []Block{
				{Slot: 100, Transactions: []store.Document{metadataTx(p, "01", "1", store.Document{"name": "Series 1", "image": "https://example.com/first"})}},
				{Slot: 200, Transactions: []store.Document{metadataTx(p, "02", "1", store.Document{"name": "Series 2", "image": "https://example.com/latest"})}},
				// Newer than every NFT, yet never the art: only an NFT supplies it (#282).
				{Slot: 250, Transactions: []store.Document{metadataTx(p, "03", "5", store.Document{"name": "Edition", "image": "https://example.com/edition"})}},
			}
			if burned {
				blocks = append(blocks, Block{Slot: 300, Transactions: []store.Document{metadataTx(p, "02", "-1", nil)}})
			}
			commitHistoryPull(t, e, blocks)
			if len(pendingCollectionRefreshes(t, e)) != 1 {
				t.Fatal("aggregation not deferred")
			}
			// The art row by the rule's own words: the newest imaged NFT, else the newest imaged asset.
			const latest = "chain='cardano' AND policy_id=$1 AND left(lower(asset_name),8)<>'000643b0' AND image<>'' ORDER BY COALESCE(quantity='1' AND left(lower(asset_name),8) NOT IN ('0014df10','001bc280'),false) DESC,created_at_slot DESC NULLS LAST,fetched_at DESC,asset_name DESC LIMIT 1"
			check := func(stage string) {
				var logo, banner, image, unit, srcImage, srcUnit string
				var qty string
				if err := e.DB.Pool.QueryRow(ctx, `SELECT logo,banner,COALESCE(body->>'latestMintImage','<unset>'),COALESCE(body->>'latestMintUnit',''),(SELECT image FROM assets WHERE `+latest+`),(SELECT unit FROM assets WHERE `+latest+`),(SELECT quantity FROM assets WHERE `+latest+`) FROM collections WHERE policy_id=$1`, p).Scan(&logo, &banner, &image, &unit, &srcImage, &srcUnit, &qty); err != nil {
					t.Fatal(stage, err)
				}
				if logo != srcImage || banner != srcImage || image != srcImage {
					t.Fatal(stage, "artwork differs from source row", logo, banner, image, srcImage)
				}
				wantUnit := srcUnit
				if qty != "1" {
					wantUnit = ""
				}
				if unit != wantUnit {
					t.Fatal(stage, "latestMintUnit", unit, "want", wantUnit)
				}
			}
			check("before refresh")
			drainCollectionRefresh(t, e)
			check("after refresh")
		})
	}
}

// The deferred job, and only it, moves trait facets to a pull's final state.
func TestHistoryCollectionRefreshMaintainsTraitFacets(t *testing.T) {
	e, p, ctx := integrationEngine(t), strings.Repeat("a", 56), context.Background()
	facets := func() string {
		t.Helper()
		var out string
		if err := e.DB.Pool.QueryRow(ctx, `SELECT COALESCE(string_agg(trait||'='||value||'#'||count,',' ORDER BY trait,value),'') FROM collection_trait_facets WHERE policy_id=$1`, p).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	meta := func(name, hat string) store.Document {
		return store.Document{"name": name, "image": "https://example.com/" + name, "Hat": hat}
	}
	commitHistoryPull(t, e, []Block{{Slot: 100, Transactions: []store.Document{metadataTx(p, "01", "1", meta("one", "Cap")), metadataTx(p, "02", "1", meta("two", "Cap"))}}})
	if got := facets(); got != "" {
		t.Fatal("facets aggregated inside the discover commit", got)
	}
	drainCollectionRefresh(t, e)
	if got := facets(); got != "Hat=Cap#2" {
		t.Fatal("job did not write facets", got)
	}
	commitHistoryPull(t, e, []Block{{Slot: 200, Transactions: []store.Document{metadataTx(p, "02", "-1", nil)}}})
	if got := facets(); got != "Hat=Cap#2" {
		t.Fatal("burn changed facets before the job", got)
	}
	drainCollectionRefresh(t, e)
	if got := facets(); got != "Hat=Cap#1" {
		t.Fatal("burned asset still counted", got)
	}
}

// Metadata repair aggregates under the global history lock, so it leaves facets
// to the job it enqueues.
func TestMetadataRepairDefersTraitFacets(t *testing.T) {
	e, p, ctx := integrationEngine(t), strings.Repeat("a", 56), context.Background()
	commitHistoryPull(t, e, []Block{{Slot: 100, Transactions: []store.Document{metadataTx(p, "01", "1", store.Document{"name": "one", "Hat": "Cap"})}}})
	drainCollectionRefresh(t, e)
	var before, after time.Time
	const marker = `SELECT refreshed_at FROM collection_trait_facet_sets WHERE policy_id=$1`
	if err := e.DB.Pool.QueryRow(ctx, marker, p).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error { return e.updateRepairedAssets(ctx, tx, []string{p + "01"}) }); err != nil {
		t.Fatal(err)
	}
	if err := e.DB.Pool.QueryRow(ctx, marker, p).Scan(&after); err != nil || !after.Equal(before) {
		t.Fatal("repair aggregated facets under the history lock", err)
	}
	if pendingCollectionRefreshes(t, e)[p] != 1 {
		t.Fatal("repair did not enqueue the refresh")
	}
	drainCollectionRefresh(t, e)
	if err := e.DB.Pool.QueryRow(ctx, marker, p).Scan(&after); err != nil || !after.After(before) {
		t.Fatal("job did not write the deferred facets", err)
	}
}
