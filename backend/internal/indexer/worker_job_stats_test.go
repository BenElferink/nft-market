package indexer

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestWorkerJobStatsRecordDrainAndBoundKinds(t *testing.T) {
	var nilStatus *WorkerStatus
	nilStatus.recordJob("market-indexer-item", store.JSON(Work{Kind: "spend-tx"}), jobDone, time.Second)
	if nilStatus.drainJobs() != nil {
		t.Fatal("nil status reported jobs")
	}
	s := &WorkerStatus{}
	spend, scan := store.JSON(Work{Kind: "spend-tx"}), store.JSON(Work{Kind: "scan-output"})
	s.recordJob("market-indexer-item", spend, jobDone, 8*time.Second)
	s.recordJob("market-indexer-item", spend, jobFailed, 2*time.Second)
	s.recordJob("market-indexer-item", scan, jobDone, 300*time.Millisecond)
	s.recordJob("market-indexer-item", scan, jobDeferred, 100*time.Millisecond)
	s.recordJob("market-indexer-item", scan, jobRescheduled, 50*time.Millisecond)
	s.recordJob("market-indexer-item", scan, jobAbandoned, 10*time.Millisecond)
	s.recordJob("market-indexer-item", []byte(`{"kind":"attacker-chosen-kind"}`), jobDone, time.Millisecond)
	s.recordJob("market-indexer-item", []byte(`not json`), jobDone, time.Millisecond)
	got := s.drainJobs()
	want := []WorkerJobStats{
		{Queue: "market-indexer-item", Kind: "other", Done: 2, TotalMs: 2, MaxMs: 1},
		{Queue: "market-indexer-item", Kind: "scan-output", Done: 1, Deferred: 1, Rescheduled: 1, Abandoned: 1, TotalMs: 460, MaxMs: 300},
		{Queue: "market-indexer-item", Kind: "spend-tx", Done: 1, Failed: 1, TotalMs: 10000, MaxMs: 8000},
	}
	if len(got) != len(want) {
		t.Fatalf("stats %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("stat %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if again := s.drainJobs(); len(again) != 0 {
		t.Fatalf("drain did not reset: %+v", again)
	}
}

func TestContinuousItemWorkersUseHalfThePool(t *testing.T) {
	for pool, want := range map[int32]int{0: 1, 1: 1, 2: 1, 3: 1, 4: 2} {
		if got := continuousItemWorkers(pool); got != want {
			t.Fatalf("pool %d: %d item workers, want %d", pool, got, want)
		}
	}
}

func TestFreshnessWarningsNameEachMissedTarget(t *testing.T) {
	lag := func(s int64) *int64 { return &s }
	items := func(age float64) []queue.Metrics {
		return []queue.Metrics{{Queue: "market-indexer", OldestAgeSeconds: 99999}, {Queue: "market-indexer-item", OldestAgeSeconds: age}}
	}
	cases := []struct {
		m    WorkerMetrics
		want string
	}{
		{WorkerMetrics{Queues: items(3599), MarketFreshness: &WorkerMarketFreshness{HistoryLagSeconds: lag(3600)}}, ""},
		{WorkerMetrics{Queues: items(3601), MarketFreshness: &WorkerMarketFreshness{HistoryLagSeconds: lag(60)}}, "market_items_behind"},
		{WorkerMetrics{Queues: items(51645), MarketFreshness: &WorkerMarketFreshness{HistoryLagSeconds: lag(151546861)}}, "history_behind_tip,market_items_behind"},
		// Unknown lag (no tip or no history) is not reported as fresh or stale.
		{WorkerMetrics{Queues: items(0), MarketFreshness: &WorkerMarketFreshness{}}, ""},
		{WorkerMetrics{Queues: items(0)}, ""},
	}
	for i, c := range cases {
		if got := strings.Join(freshnessWarnings(c.m), ","); got != c.want {
			t.Fatalf("case %d: %q, want %q", i, got, c.want)
		}
	}
}

func TestWorkerMetricsReportMarketFreshnessAndJobCost(t *testing.T) {
	e := integrationEngine(t)
	e.ProcessID = "freshness"
	ctx := context.Background()
	status := &WorkerStatus{}
	cpu := &cpuSample{}
	m, err := collectWorkerMetrics(ctx, e, status, cpu)
	if err != nil || m.MarketFreshness == nil || m.MarketFreshness.NewestActivityAt != nil || m.MarketFreshness.NewestSaleAt != nil || m.MarketFreshness.CoveredSlot != nil || m.MarketFreshness.HistoryLagSeconds != nil || m.SQLPool.Waits != 0 || len(m.Jobs) != 0 {
		t.Fatalf("empty freshness %+v %v", m, err)
	}
	network := "mainnet"
	activity, sale := SlotTime(52739000, network), SlotTime(52738000, network)
	if _, err = e.DB.Pool.Exec(ctx, `INSERT INTO activity(chain,id,policy_id,unit,at_ms,kind,body) VALUES('cardano','a-old','p',NULL,1,'list','{}'),('cardano','a-new','p',NULL,$1,'sale','{}')`, activity.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if _, err = e.DB.Pool.Exec(ctx, `INSERT INTO sales(chain,id,collection_policy_id,unit,sold_at_ms,body) VALUES('cardano','s-new','p','u',$1,'{}'),('cardano','s-old','p','u',2,'{}')`, sale.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	e.Provider.Config.HistorySource = "adder"
	if _, err = e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_cursor(chain,height,slot,block_hash,watch_hash,covered_slot,updated_at) VALUES('cardano',6855993,52739426,$1,'w',52739426,0)`, strings.Repeat("c", 64)); err != nil {
		t.Fatal(err)
	}
	status.observeChainTip(provider.Point{Slot: 204288338, Hash: strings.Repeat("e", 64)})
	status.recordJob("market-indexer-item", store.JSON(Work{Kind: "spend-tx"}), jobDone, 8*time.Second)
	m, err = collectWorkerMetrics(ctx, e, status, cpu)
	if err != nil {
		t.Fatal(err)
	}
	f := m.MarketFreshness
	if f == nil || f.CoveredSlot == nil || *f.CoveredSlot != 52739426 || f.CoveredAt == nil || !f.CoveredAt.Equal(SlotTime(52739426, network)) {
		t.Fatalf("covered %+v", f)
	}
	if f.NewestActivityAt == nil || !f.NewestActivityAt.Equal(activity) || f.NewestSaleAt == nil || !f.NewestSaleAt.Equal(sale) {
		t.Fatalf("newest %+v", f)
	}
	if f.HistoryLagSeconds == nil || *f.HistoryLagSeconds != 204288338-52739426 {
		t.Fatalf("history lag %+v", f)
	}
	if f.ActivityLagSeconds == nil || *f.ActivityLagSeconds != 204288338-52739000 {
		t.Fatalf("activity lag %+v", f)
	}
	if len(m.Jobs) != 1 || m.Jobs[0].Kind != "spend-tx" || m.Jobs[0].Done != 1 || m.Jobs[0].TotalMs != 8000 {
		t.Fatalf("jobs %+v", m.Jobs)
	}
	if got := strings.Join(freshnessWarnings(m), ","); got != "history_behind_tip" {
		t.Fatalf("warnings %q", got)
	}
	// The snapshot is the published document: the fields survive JSON.
	body := string(store.JSON(m))
	for _, field := range []string{`"sqlPool":{"acquired":`, `"jobs":[{"queue":"market-indexer-item","kind":"spend-tx"`, `"marketFreshness":{"coveredSlot":52739426`, `"historyLagSeconds":151548912`} {
		if !strings.Contains(body, field) {
			t.Fatalf("snapshot lacks %s: %s", field, body)
		}
	}
}

// The worker loop records one outcome per attempt, with the attempt's cost.
func TestWorkerRecordsJobOutcomes(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	const name = "market-indexer-item"
	e.WorkerStatus = &WorkerStatus{}
	for _, key := range []string{"stats-done", "stats-abandon"} {
		if _, err := queue.Enqueue(ctx, e.DB.Pool, name, Work{Kind: "scan-output", Item: key}, key, 0); err != nil {
			t.Fatal(err)
		}
	}
	abandoned := false
	e.processOverride = func(ctx context.Context, j *queue.Job) error {
		var key string
		if err := e.DB.Pool.QueryRow(ctx, `SELECT idempotency_key FROM indexer_jobs WHERE id=$1::uuid`, j.ID).Scan(&key); err != nil {
			return err
		}
		if key == "stats-abandon" && !abandoned {
			abandoned = true
			time.Sleep(20 * time.Millisecond)
			return queue.ErrLostClaim
		}
		return e.Queue.Commit(ctx, j, func(pgx.Tx) error { return nil })
	}
	workerCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- e.worker(workerCtx, name) }()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var open int
		if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM indexer_jobs WHERE queue=$1 AND finished_at IS NULL`, name).Scan(&open); err != nil {
			t.Fatal(err)
		}
		if open == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d jobs left", open)
		}
		time.Sleep(20 * time.Millisecond)
	}
	stop()
	if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	stats := e.WorkerStatus.drainJobs()
	if len(stats) != 1 || stats[0].Kind != "scan-output" || stats[0].Done != 2 || stats[0].Abandoned != 1 || stats[0].MaxMs < 20 {
		t.Fatalf("outcomes %+v", stats)
	}
}

func TestRestoreJobsMergesAnUnpublishedInterval(t *testing.T) {
	s := &WorkerStatus{}
	spend := store.JSON(Work{Kind: "spend-tx"})
	s.recordJob("market-indexer-item", spend, jobDone, 3*time.Second)
	lost := s.drainJobs()
	s.recordJob("market-indexer-item", spend, jobFailed, 5*time.Second)
	s.restoreJobs(lost)
	s.restoreJobs(nil)
	var nilStatus *WorkerStatus
	nilStatus.restoreJobs(lost)
	got := s.drainJobs()
	if len(got) != 1 || got[0].Done != 1 || got[0].Failed != 1 || got[0].TotalMs != 8000 || got[0].MaxMs != 5000 {
		t.Fatalf("merged %+v", got)
	}
}

// A deadlock victim is returned to its queue without spending an attempt and
// retried, instead of being recorded as a data failure.
func TestWorkerRetriesDeadlockVictimWithoutSpendingAnAttempt(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	const name = "market-indexer-item"
	e.WorkerStatus = &WorkerStatus{}
	if _, err := queue.Enqueue(ctx, e.DB.Pool, name, Work{Kind: "spend-tx"}, "deadlock-victim", 0); err != nil {
		t.Fatal(err)
	}
	var calls int
	e.processOverride = func(ctx context.Context, j *queue.Job) error {
		calls++
		if calls == 1 {
			return fmt.Errorf("commit: %w", &pgconn.PgError{Code: "40P01", Message: "deadlock detected"})
		}
		if j.Attempts != 1 {
			return fmt.Errorf("retry saw attempts %d", j.Attempts)
		}
		return e.Queue.Commit(ctx, j, func(pgx.Tx) error { return nil })
	}
	workerCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- e.worker(workerCtx, name) }()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var open int
		if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM indexer_jobs WHERE queue=$1 AND finished_at IS NULL`, name).Scan(&open); err != nil {
			t.Fatal(err)
		}
		if open == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("deadlock victim never finished")
		}
		time.Sleep(20 * time.Millisecond)
	}
	stop()
	<-done
	var failures int
	if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM queue_failures WHERE queue=$1`, name).Scan(&failures); err != nil {
		t.Fatal(err)
	}
	stats := e.WorkerStatus.drainJobs()
	if failures != 0 || len(stats) != 1 || stats[0].Abandoned != 1 || stats[0].Done != 1 || stats[0].Failed != 0 {
		t.Fatalf("failures=%d stats=%+v", failures, stats)
	}
}
