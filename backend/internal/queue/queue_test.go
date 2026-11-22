package queue

import (
	"context"
	"errors"
	"github.com/benelferink/nft-market/backend/internal/testdb"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

func integrationDB(t *testing.T) *store.DB { t.Helper(); return &store.DB{Pool: testdb.Open(t)} }

func enqueue(t *testing.T, q Queue, key string) {
	t.Helper()
	ok, err := Enqueue(context.Background(), q.DB.Pool, "qa", map[string]any{"unit": key}, key, 0)
	if err != nil || !ok {
		t.Fatalf("enqueue: inserted=%v error=%v", ok, err)
	}
}

func claim(t *testing.T, q Queue) *Job {
	t.Helper()
	j, err := q.Claim(context.Background(), "qa")
	if err != nil || j == nil {
		t.Fatalf("claim: job=%v error=%v", j, err)
	}
	return j
}

func TestConcurrentClaimsAreExclusive(t *testing.T) {
	db := integrationDB(t)
	q := Queue{DB: db}
	ctx := context.Background()
	for i := 0; i < 8; i++ {
		if _, err := Enqueue(ctx, db.Pool, "qa", map[string]int{"index": i}, "", 0); err != nil {
			t.Fatal(err)
		}
	}
	var wg sync.WaitGroup
	jobs := make(chan *Job, 8)
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			j, err := q.Claim(ctx, "qa")
			if err != nil {
				errs <- err
				return
			}
			jobs <- j
		}()
	}
	wg.Wait()
	close(jobs)
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	seen := map[string]bool{}
	for j := range jobs {
		if j == nil {
			t.Error("missing claim")
			continue
		}
		if seen[j.ID] {
			t.Errorf("duplicate claim %s", j.ID)
		}
		seen[j.ID] = true
		if j.Attempts != 1 || j.Token != 1 {
			t.Errorf("unexpected first claim %+v", j)
		}
	}
	if len(seen) != 8 {
		t.Fatalf("claimed %d distinct jobs, want 8", len(seen))
	}
	if j, err := q.Claim(ctx, "qa"); err != nil || j != nil {
		t.Fatalf("leased jobs reclaimed: %v %v", j, err)
	}
}

func TestReplacedClaimCannotWriteRenewOrFail(t *testing.T) {
	db := integrationDB(t)
	q := Queue{DB: db}
	ctx := context.Background()
	enqueue(t, q, "fenced")
	first := claim(t, q)
	if _, err := db.Pool.Exec(ctx, "UPDATE indexer_jobs SET locked_until=now()-interval '1 second' WHERE id=$1::uuid", first.ID); err != nil {
		t.Fatal(err)
	}
	second := claim(t, q)
	if second.ID != first.ID || second.Token <= first.Token || second.Attempts != 2 {
		t.Fatalf("replacement did not fence old claim: %v %v", first, second)
	}
	if err := q.Renew(ctx, first); !errors.Is(err, ErrLostClaim) {
		t.Fatalf("old renew: %v", err)
	}
	if err := q.Fail(ctx, first, errors.New("stale")); !errors.Is(err, ErrLostClaim) {
		t.Fatalf("old fail: %v", err)
	}
	called := false
	err := q.Commit(ctx, first, func(pgx.Tx) error { called = true; return nil })
	if !errors.Is(err, ErrLostClaim) || called {
		t.Fatalf("old commit callback ran=%v error=%v", called, err)
	}
	if err = q.Commit(ctx, second, func(tx pgx.Tx) error {
		_, e := tx.Exec(ctx, "INSERT INTO home_rollups(scope,body) VALUES('fenced','{}')")
		return e
	}); err != nil {
		t.Fatal(err)
	}
	var finished bool
	if err = db.Pool.QueryRow(ctx, "SELECT finished_at IS NOT NULL FROM indexer_jobs WHERE id=$1::uuid", second.ID).Scan(&finished); err != nil || !finished {
		t.Fatalf("replacement failed to finish: %v %v", finished, err)
	}
}

func TestCommitRollsBackWritesWhenLeaseExpires(t *testing.T) {
	db := integrationDB(t)
	q := Queue{DB: db}
	ctx := context.Background()
	enqueue(t, q, "expired")
	j := claim(t, q)
	err := q.Commit(ctx, j, func(tx pgx.Tx) error {
		if _, e := tx.Exec(ctx, "INSERT INTO home_rollups(scope,body) VALUES('must-rollback','{}')"); e != nil {
			return e
		}
		_, e := tx.Exec(ctx, "UPDATE indexer_jobs SET locked_until=clock_timestamp()-interval '1 second' WHERE id=$1::uuid", j.ID)
		return e
	})
	if !errors.Is(err, ErrLostClaim) {
		t.Fatalf("expired callback commit: %v", err)
	}
	var count int
	if err = db.Pool.QueryRow(ctx, "SELECT count(*) FROM home_rollups WHERE scope='must-rollback'").Scan(&count); err != nil || count != 0 {
		t.Fatalf("expired claim persisted writes: count=%d error=%v", count, err)
	}
}

func TestDuplicateWindowCompletionsAreAtomic(t *testing.T) {
	db := integrationDB(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, "INSERT INTO work_windows(id,pipeline,entity_key,start_slot,end_slot,pending,body) VALUES('window','chain','policy',1,10,2,'{}')"); err != nil {
		t.Fatal(err)
	}
	complete := func(item string) int {
		var wg sync.WaitGroup
		results := make(chan bool, 6)
		for i := 0; i < 6; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				var closed bool
				err := db.WithTx(ctx, func(tx pgx.Tx) error { var e error; closed, e = CompleteWindow(ctx, tx, "window", item); return e })
				if err != nil {
					t.Error(err)
				}
				results <- closed
			}()
		}
		wg.Wait()
		close(results)
		count := 0
		for closed := range results {
			if closed {
				count++
			}
		}
		return count
	}
	if closed := complete("a"); closed != 0 {
		t.Fatalf("first item prematurely closed %d windows", closed)
	}
	var pending int
	if err := db.Pool.QueryRow(ctx, "SELECT pending FROM work_windows WHERE id='window'").Scan(&pending); err != nil || pending != 1 {
		t.Fatalf("duplicate item decremented more than once: %d %v", pending, err)
	}
	if closed := complete("b"); closed != 1 {
		t.Fatalf("final item closes=%d, want 1", closed)
	}
	var completed bool
	var completions int
	if err := db.Pool.QueryRow(ctx, "SELECT pending,completed_at IS NOT NULL,(SELECT count(*) FROM window_completions WHERE window_id='window') FROM work_windows WHERE id='window'").Scan(&pending, &completed, &completions); err != nil || pending != 0 || !completed || completions != 2 {
		t.Fatalf("window final state: %d %v %d %v", pending, completed, completions, err)
	}
}

func TestFinalFailureIsDurableAndNormalFailureRetries(t *testing.T) {
	db := integrationDB(t)
	q := Queue{DB: db}
	ctx := context.Background()
	enqueue(t, q, "failure")
	j := claim(t, q)
	if err := q.Fail(ctx, j, errors.New(strings.Repeat("x", 2100))); err != nil {
		t.Fatal(err)
	}
	var finished, delayed bool
	var length int
	if err := db.Pool.QueryRow(ctx, "SELECT finished_at IS NOT NULL,run_at>now(),length(last_error) FROM indexer_jobs WHERE id=$1::uuid", j.ID).Scan(&finished, &delayed, &length); err != nil || finished || !delayed || length != 2000 {
		t.Fatalf("normal failure state: %v %v %d %v", finished, delayed, length, err)
	}
	if _, err := db.Pool.Exec(ctx, "UPDATE indexer_jobs SET attempts=5,run_at=now() WHERE id=$1::uuid", j.ID); err != nil {
		t.Fatal(err)
	}
	j = claim(t, q)
	if err := q.Fail(ctx, j, errors.New("final failure")); err != nil {
		t.Fatal(err)
	}
	var failures int
	if err := db.Pool.QueryRow(ctx, "SELECT count(*) FROM queue_failures WHERE job_id=$1::uuid AND resolved_at IS NULL", j.ID).Scan(&failures); err != nil || failures != 1 {
		t.Fatalf("final failure lacks durable deadletter: %d %v", failures, err)
	}
}

func TestFinalAttemptCrashRecoversAfterCooldown(t *testing.T) {
	db := integrationDB(t)
	q := Queue{DB: db}
	ctx := context.Background()
	enqueue(t, q, "crash")
	if _, err := db.Pool.Exec(ctx, "UPDATE indexer_jobs SET attempts=5 WHERE idempotency_key='crash'"); err != nil {
		t.Fatal(err)
	}
	j := claim(t, q)
	if err := q.Recover(ctx, "qa"); err != nil {
		t.Fatal(err)
	}
	var finished bool
	if err := db.Pool.QueryRow(ctx, "SELECT finished_at IS NOT NULL FROM indexer_jobs WHERE id=$1::uuid", j.ID).Scan(&finished); err != nil || finished {
		t.Fatalf("live final claim swept: %v %v", finished, err)
	}
	if _, err := db.Pool.Exec(ctx, "UPDATE indexer_jobs SET locked_until=now()-interval '1 second' WHERE id=$1::uuid", j.ID); err != nil {
		t.Fatal(err)
	}
	if err := q.Recover(ctx, "qa"); err != nil {
		t.Fatal(err)
	}
	var failures int
	if err := db.Pool.QueryRow(ctx, "SELECT count(*) FROM queue_failures WHERE job_id=$1::uuid AND resolved_at IS NULL", j.ID).Scan(&failures); err != nil || failures != 1 {
		t.Fatalf("crashed claim not deadlettered: %d %v", failures, err)
	}
	if fresh, err := q.Claim(ctx, "qa"); err != nil || fresh != nil {
		t.Fatalf("cooldown bypassed: %v %v", fresh, err)
	}
	if _, err := db.Pool.Exec(ctx, "UPDATE queue_failures SET failed_at=now()-interval '31 minutes' WHERE job_id=$1::uuid", j.ID); err != nil {
		t.Fatal(err)
	}
	if err := q.Recover(ctx, "qa"); err != nil {
		t.Fatal(err)
	}
	retry := claim(t, q)
	if retry.ID == j.ID || retry.Attempts != 1 || string(retry.Payload) != string(j.Payload) {
		t.Fatalf("invalid recovered job: old=%+v new=%+v", j, retry)
	}
	var resolved bool
	if err := db.Pool.QueryRow(ctx, "SELECT resolved_at IS NOT NULL FROM queue_failures WHERE job_id=$1::uuid", j.ID).Scan(&resolved); err != nil || !resolved {
		t.Fatalf("recovered deadletter unresolved: %v %v", resolved, err)
	}
}

func TestPoisonRecoveryEventuallyParksWithoutReportingSuccess(t *testing.T) {
	db := integrationDB(t)
	q := Queue{DB: db}
	ctx := context.Background()
	enqueue(t, q, "poison")
	for generation := 0; generation <= 3; generation++ {
		j := claim(t, q)
		if _, err := db.Pool.Exec(ctx, `UPDATE indexer_jobs SET max_attempts=attempts WHERE id=$1::uuid`, j.ID); err != nil {
			t.Fatal(err)
		}
		if err := q.Fail(ctx, j, errors.New("deterministic failure")); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Pool.Exec(ctx, `UPDATE queue_failures SET failed_at=now()-interval '31 minutes' WHERE resolved_at IS NULL`); err != nil {
			t.Fatal(err)
		}
		if err := q.Recover(ctx, "qa"); err != nil {
			t.Fatal(err)
		}
	}
	if j, err := q.Claim(ctx, "qa"); err != nil || j != nil {
		t.Fatalf("poison retried without bound: %+v %v", j, err)
	}
	var open int
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM queue_failures WHERE resolved_at IS NULL AND parked_at IS NOT NULL`).Scan(&open); err != nil || open != 1 {
		t.Fatalf("parked failure hidden: %d %v", open, err)
	}
}

// Recovery retries several keys in one transaction, as an indexer commit
// enqueues several. Both must take them in key order, whatever failed first.
func TestRecoverTakesKeysInTheOrderEnqueuersDo(t *testing.T) {
	db := integrationDB(t)
	q := Queue{DB: db}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, f := range []struct {
		key string
		age int
	}{{"refresh:b", 50}, {"refresh:a", 49}} {
		enqueue(t, q, f.key)
		if _, err := db.Pool.Exec(ctx, `UPDATE indexer_jobs SET finished_at=now(),attempts=5 WHERE idempotency_key=$1`, f.key); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Pool.Exec(ctx, `INSERT INTO queue_failures(job_id,queue,payload,idempotency_key,failed_at)
		 SELECT id,queue,payload,idempotency_key,now()-make_interval(mins=>$2) FROM indexer_jobs WHERE idempotency_key=$1`, f.key, f.age); err != nil {
			t.Fatal(err)
		}
	}
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(context.Background())
	if _, err := Enqueue(ctx, tx, "qa", map[string]any{"unit": "a"}, "refresh:a", 0); err != nil {
		t.Fatal(err)
	}
	recovered := make(chan error, 1)
	go func() { recovered <- q.Recover(ctx, "qa") }()
	for waiting := false; !waiting; {
		if err := db.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock')`).Scan(&waiting); err != nil {
			t.Fatal("recovery did not reach the held key", err)
		}
		if !waiting {
			time.Sleep(10 * time.Millisecond)
		}
	}
	_, err = Enqueue(ctx, tx, "qa", map[string]any{"unit": "b"}, "refresh:b", 0)
	if err == nil {
		err = tx.Commit(ctx)
	}
	if recoverErr := <-recovered; err != nil || recoverErr != nil {
		t.Fatal("recovery deadlocked with an enqueue", err, recoverErr)
	}
}
