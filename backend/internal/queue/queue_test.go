package queue

import (
	"context"
	"errors"
	"net"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

// This lock is shared with store's integration tests. Never reset an arbitrary
// developer database, or race another package resetting this dedicated fixture.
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
		t.Fatalf("unsafe integration connection: database=%q host=%q error=%v", name, host, err)
	}
	if _, err = conn.Exec(ctx, "DROP SCHEMA IF EXISTS console_auth CASCADE; DROP SCHEMA IF EXISTS console_observe CASCADE; DROP SCHEMA public CASCADE; CREATE SCHEMA public"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	return db
}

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
