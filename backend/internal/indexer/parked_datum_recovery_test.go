package indexer

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

type parkedDatumFixture struct {
	window, address string
	items           []Work
	jobs            []string
	datums          []string
}

func parkedDatumEngine(t *testing.T) *Engine {
	t.Helper()
	e := integrationEngine(t)
	seedMarketAddress(t, e)
	e.Provider.Config.HistorySource = "ogmios"
	seedHistoryCursor(t, e, 5000)
	e.Provider.HTTP = &http.Client{Transport: mockUpstreams(func(r *http.Request) (*http.Response, error) {
		t.Errorf("parked adoption called provider: %s", r.URL)
		return nil, errors.New("provider forbidden during adoption")
	})}
	return e
}

func seedParkedDatumWindow(t *testing.T, e *Engine, name string, count int) parkedDatumFixture {
	t.Helper()
	ctx := context.Background()
	f := parkedDatumFixture{window: "parked-" + name, address: "market-" + name}
	e.Venues = append(e.Venues, Venue{Venue: "aggro", Address: f.address})
	parent := Work{Kind: "market-window", Address: f.address, Venue: "aggro", Stream: "created", Window: f.window, Start: 1, End: 200, Slot: 199}
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO discover_addresses(chain,address,body) VALUES('cardano',$1,$2::jsonb)`, f.address, store.JSON(store.Document{"createdSlot": 1, "spentSlot": 1, "createdWindow": f.window})); err != nil {
		t.Fatal(err)
	}
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO work_windows(id,pipeline,entity_key,start_slot,end_slot,pending,body) VALUES($1,'market',$2,1,200,$3,$4::jsonb)`, f.window, f.address, count, store.JSON(parent)); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < count; i++ {
		m := marketMatch(t, fmt.Sprintf("%x", []byte(name+":"+fmt.Sprint(i))), i, "")
		m.Address, m.Spent = f.address, nil
		m.TxHash = fmt.Sprintf("%x", sha256.Sum256([]byte(name)))
		f.datums = append(f.datums, m.Datum.(string))
		m.DatumHash, m.DatumType = testDatumHash(t, m.Datum), "hash"
		m.Datum = nil
		ref := m.UTxO().Ref.String()
		w := Work{Kind: "scan-output", Address: f.address, Venue: "aggro", Stream: "created", Window: f.window, Item: ref, Slot: 100, Match: &m}
		key := "market-item:" + f.window + ":" + ref
		var id string
		if err := e.DB.Pool.QueryRow(ctx, `INSERT INTO indexer_jobs(queue,payload,idempotency_key,attempts,recovery_attempt,last_error,finished_at) VALUES('market-indexer-item',$1::jsonb,$2,6,3,'upstream HTTP status 402',now()-interval '1 hour') RETURNING id::text`, store.JSON(w), key).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO queue_failures(job_id,queue,payload,idempotency_key,failed_at,parked_at) VALUES($1::uuid,'market-indexer-item',$2::jsonb,$3,now()-interval '1 hour',now()-interval '1 hour')`, id, store.JSON(w), key); err != nil {
			t.Fatal(err)
		}
		if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_outputs(outref,transaction_id,output_index,address,created_slot,units,body) VALUES($1,$2,$3,$4,100,'{}',$5::jsonb) ON CONFLICT(outref) DO NOTHING`, ref, m.TxHash, m.Index, m.Address, store.JSON(m)); err != nil {
			t.Fatal(err)
		}
		f.items = append(f.items, w)
		f.jobs = append(f.jobs, id)
	}
	return f
}

func runParkedDatumRecovery(t *testing.T, e *Engine) {
	t.Helper()
	if err := e.DB.WithTx(context.Background(), func(tx pgx.Tx) error { return e.recoverParkedMarketDatums(context.Background(), tx) }); err != nil {
		t.Fatal(err)
	}
}

func assertParkedDatumCounts(t *testing.T, e *Engine, pending, resolved, canonical, detached, completions int) {
	t.Helper()
	var gotPending, gotResolved, gotCanonical, gotDetached, gotCompletions int
	err := e.DB.Pool.QueryRow(context.Background(), `SELECT (SELECT COALESCE(sum(pending),0) FROM work_windows),(SELECT count(*) FROM queue_failures WHERE resolved_at IS NOT NULL),(SELECT count(*) FROM index_sync_failures WHERE id LIKE 'market-datum:%'),(SELECT count(*) FROM indexer_jobs WHERE idempotency_key LIKE 'market-datum:%'),(SELECT count(*) FROM window_completions)`).Scan(&gotPending, &gotResolved, &gotCanonical, &gotDetached, &gotCompletions)
	if err != nil || gotPending != pending || gotResolved != resolved || gotCanonical != canonical || gotDetached != detached || gotCompletions != completions {
		t.Fatalf("pending/resolved/canonical/detached/completions=%d/%d/%d/%d/%d want %d/%d/%d/%d/%d: %v", gotPending, gotResolved, gotCanonical, gotDetached, gotCompletions, pending, resolved, canonical, detached, completions, err)
	}
}

func TestParkedDatumRecoveryAdoptsSixteenAcrossThreeWindows(t *testing.T) {
	e := parkedDatumEngine(t)
	ctx := context.Background()
	fixtures := []parkedDatumFixture{}
	// Distinct transaction IDs distinguish outputs across the three addresses.
	for i, count := range []int{1, 2, 13} {
		f := seedParkedDatumWindow(t, e, fmt.Sprint(i), count)
		fixtures = append(fixtures, f)
	}
	first := fixtures[0].items[0]
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_datums(hash,cbor) VALUES($1,$2)`, first.Match.DatumHash, fixtures[0].datums[0]); err != nil {
		t.Fatal(err)
	}
	// An unrelated diagnostic for the same key must retain its own receipt.
	var unrelated string
	if err := e.DB.Pool.QueryRow(ctx, `INSERT INTO indexer_jobs(queue,payload,idempotency_key,last_error,finished_at) SELECT queue,payload,idempotency_key,'upstream HTTP status 503',finished_at FROM indexer_jobs WHERE id=$1::uuid RETURNING id::text`, fixtures[0].jobs[0]).Scan(&unrelated); err != nil {
		t.Fatal(err)
	}
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO queue_failures(job_id,queue,payload,idempotency_key,parked_at) SELECT id,queue,payload,idempotency_key,now() FROM indexer_jobs WHERE id=$1::uuid`, unrelated); err != nil {
		t.Fatal(err)
	}
	var before []byte
	const historyQuery = `SELECT jsonb_agg(jsonb_build_array(j.id,j.finished_at,f.parked_at,j.last_error,j.attempts,j.recovery_attempt) ORDER BY j.id) FROM queue_failures f JOIN indexer_jobs j ON j.id=f.job_id`
	if err := e.DB.Pool.QueryRow(ctx, historyQuery).Scan(&before); err != nil {
		t.Fatal(err)
	}
	runParkedDatumRecovery(t, e)
	assertParkedDatumCounts(t, e, 0, 16, 16, 16, 16)
	var retained []byte
	if err := e.DB.Pool.QueryRow(ctx, historyQuery).Scan(&retained); err != nil || string(retained) != string(before) {
		t.Fatalf("original failure history changed: before=%s after=%s err=%v", before, retained, err)
	}
	for _, f := range fixtures {
		var state store.Document
		var closed bool
		if err := e.DB.Pool.QueryRow(ctx, `SELECT d.body,w.completed_at IS NOT NULL FROM discover_addresses d JOIN work_windows w ON w.entity_key=d.address WHERE w.id=$1`, f.window).Scan(&state, &closed); err != nil || !closed || store.Number(state, "createdSlot") != 200 || store.String(state, "createdWindow") != "" {
			t.Fatalf("window handoff %s: %s closed=%v err=%v", f.window, store.JSON(state), closed, err)
		}
	}
	var ready, delayed, preserved, wakeups int
	if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM indexer_jobs WHERE idempotency_key LIKE 'market-datum:%' AND run_at<=now()),(SELECT count(*) FROM indexer_jobs WHERE idempotency_key LIKE 'market-datum:%' AND run_at BETWEEN now()+interval '29 minutes' AND now()+interval '31 minutes'),(SELECT count(*) FROM queue_failures f JOIN indexer_jobs j ON j.id=f.job_id WHERE f.resolved_at IS NOT NULL AND f.parked_at IS NOT NULL AND j.last_error='upstream HTTP status 402' AND j.finished_at IS NOT NULL AND j.attempts=6 AND j.recovery_attempt=3),(SELECT count(*) FROM indexer_jobs WHERE idempotency_key LIKE 'global:resync-next:%')`).Scan(&ready, &delayed, &preserved, &wakeups); err != nil || ready != 1 || delayed != 15 || preserved != 16 || wakeups != 3 {
		t.Fatalf("ready/delayed/preserved/handoffs=%d/%d/%d/%d: %v", ready, delayed, preserved, wakeups, err)
	}
	var unresolved bool
	if err := e.DB.Pool.QueryRow(ctx, `SELECT resolved_at IS NULL FROM queue_failures WHERE job_id=$1::uuid`, unrelated).Scan(&unresolved); err != nil || !unresolved {
		t.Fatalf("unrelated receipt resolved: %v", err)
	}
	rows, err := e.DB.Pool.Query(ctx, `SELECT payload FROM indexer_jobs WHERE idempotency_key LIKE 'market-datum:%'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var raw []byte
		var w Work
		if err = rows.Scan(&raw); err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(raw, &w); err != nil || w.Window != "" || w.Item != "" || w.Policy != "" || w.GapID != "" || w.Epoch != 0 || w.Match == nil {
			t.Fatalf("repair retains parent ownership: %s %v", raw, err)
		}
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	rows.Close()
	runParkedDatumRecovery(t, e)
	assertParkedDatumCounts(t, e, 0, 16, 16, 16, 16)
	var after int
	if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM indexer_jobs WHERE idempotency_key LIKE 'global:resync-next:%'`).Scan(&after); err != nil || after != 3 {
		t.Fatalf("reentry duplicated handoff: %d %v", after, err)
	}
}

func TestParkedDatumRecoveryBatchBoundAndReentry(t *testing.T) {
	e := parkedDatumEngine(t)
	seedParkedDatumWindow(t, e, "batch", 21)
	runParkedDatumRecovery(t, e)
	assertParkedDatumCounts(t, e, 1, 20, 20, 20, 20)
	runParkedDatumRecovery(t, e)
	assertParkedDatumCounts(t, e, 0, 21, 21, 21, 21)
}

func TestParkedDatumRecoveryRollbackIsAtomic(t *testing.T) {
	e := parkedDatumEngine(t)
	seedParkedDatumWindow(t, e, "rollback", 2)
	crash := errors.New("rollback after adoption")
	err := e.DB.WithTx(context.Background(), func(tx pgx.Tx) error {
		if err := e.recoverParkedMarketDatums(context.Background(), tx); err != nil {
			return err
		}
		return crash
	})
	if !errors.Is(err, crash) {
		t.Fatal(err)
	}
	assertParkedDatumCounts(t, e, 2, 0, 0, 0, 0)
	runParkedDatumRecovery(t, e)
	assertParkedDatumCounts(t, e, 0, 2, 2, 2, 2)
}

func TestParkedDatumRecoveryExcludesUnsafeEvidence(t *testing.T) {
	cases := []struct {
		name, query string
		canonical   int
	}{
		{"retained hash mismatch", `UPDATE chain_history_outputs SET body=jsonb_set(body,'{datum_hash}',to_jsonb(repeat('f',64)))`, 0},
		{"retained address mismatch", `UPDATE chain_history_outputs SET body=jsonb_set(body,'{address}','"foreign-address"')`, 0},
		{"unwatched address", "", 0},
		{"stale current window", `UPDATE discover_addresses SET body=body||'{"createdWindow":"replacement-window"}'`, 0},
		{"stale current slot", `UPDATE discover_addresses SET body=body||'{"createdSlot":2}'`, 0},
		{"parent bounds mismatch", `UPDATE work_windows SET body=body||'{"start":2}'`, 0},
		{"retained created point mismatch", `UPDATE chain_history_outputs SET body=jsonb_set(body,'{created_at,slot_no}','101')`, 0},
		{"outside covered prefix", `UPDATE chain_history_cursor SET covered_slot=50`, 0},
		{"wrong original key", `UPDATE queue_failures SET idempotency_key='market-item:wrong:key'`, 0},
		{"scoped policy", `UPDATE queue_failures SET payload=payload||'{"policy":"scoped"}'`, 0},
		{"spent stream", `UPDATE queue_failures SET payload=payload||'{"stream":"spent"}'`, 0},
		{"wrong provider error", `UPDATE indexer_jobs SET last_error='upstream HTTP status 503'`, 0},
		{"active original", `INSERT INTO indexer_jobs(queue,payload,idempotency_key) SELECT queue,payload,idempotency_key FROM indexer_jobs`, 0},
		{"active canonical", `INSERT INTO indexer_jobs(queue,payload,idempotency_key) SELECT 'market-indexer-item','{}'::jsonb,'market-datum:'||outref FROM chain_history_outputs`, 0},
		{"original already has datum", `UPDATE queue_failures SET payload=jsonb_set(payload,'{match,datum}','"80"')`, 0},
		{"existing resolved canonical", `INSERT INTO index_sync_failures(id,chain,pipeline,entity_type,entity_key,venue_address,reason,retryable,attempts,first_failed_at,last_failed_at,resolved_at,body) SELECT 'market-datum:'||outref,'cardano','market','market_datum',outref,address,'market_datum_unavailable',false,7,10,20,30,'{"sentinel":"preserve"}' FROM chain_history_outputs`, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := parkedDatumEngine(t)
			seedParkedDatumWindow(t, e, "excluded", 1)
			if tc.query != "" {
				if _, err := e.DB.Pool.Exec(context.Background(), tc.query); err != nil {
					t.Fatal(err)
				}
			} else {
				e.Venues = e.Venues[:1]
			}
			runParkedDatumRecovery(t, e)
			detached := 0
			if tc.name == "active canonical" {
				detached = 1
			}
			assertParkedDatumCounts(t, e, 1, 0, tc.canonical, detached, 0)
			if tc.canonical != 0 {
				var preserved bool
				if err := e.DB.Pool.QueryRow(context.Background(), `SELECT NOT retryable AND attempts=7 AND first_failed_at=10 AND last_failed_at=20 AND resolved_at=30 AND body='{"sentinel":"preserve"}'::jsonb FROM index_sync_failures`).Scan(&preserved); err != nil || !preserved {
					t.Fatalf("canonical failure reopened or overwritten: %v", err)
				}
			}
		})
	}
}

func TestParkedDatumRecoverySkipsLockedWindow(t *testing.T) {
	e := parkedDatumEngine(t)
	f := seedParkedDatumWindow(t, e, "locked", 1)
	ctx := context.Background()
	tx, err := e.DB.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT id FROM work_windows WHERE id=$1 FOR UPDATE`, f.window); err != nil {
		t.Fatal(err)
	}
	runParkedDatumRecovery(t, e)
	assertParkedDatumCounts(t, e, 1, 0, 0, 0, 0)
	if err = tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	runParkedDatumRecovery(t, e)
	assertParkedDatumCounts(t, e, 0, 1, 1, 1, 1)
}

func TestParkedDatumRecoveryConcurrentDispatchIsIdempotent(t *testing.T) {
	e := parkedDatumEngine(t)
	seedParkedDatumWindow(t, e, "concurrent", 16)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	start := make(chan struct{})
	results := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			results <- e.DB.WithTx(ctx, func(tx pgx.Tx) error { return e.recoverParkedMarketDatums(ctx, tx) })
		}()
	}
	close(start)
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	// SKIP LOCKED may leave a candidate for the next bounded dispatch.
	runParkedDatumRecovery(t, e)
	assertParkedDatumCounts(t, e, 0, 16, 16, 16, 16)
	var windows, closed, wakeups int
	if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE completed_at IS NOT NULL),(SELECT count(*) FROM indexer_jobs WHERE idempotency_key LIKE 'global:resync-next:%') FROM work_windows`).Scan(&windows, &closed, &wakeups); err != nil || windows != 1 || closed != 1 || wakeups != 1 {
		t.Fatalf("concurrent window handoff=%d/%d/%d: %v", windows, closed, wakeups, err)
	}
}
