package indexer

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/queue"
)

func TestClaimRenewalErrorClassification(t *testing.T) {
	sqlError := errors.New("renewal SQL unavailable")
	for _, test := range []struct {
		name   string
		err    error
		cancel bool
		want   error
	}{
		{"completion", context.Canceled, true, nil},
		{"wrapped-completion", fmt.Errorf("SQL transport: %w", context.Canceled), true, nil},
		{"cancellation-with-live-context", context.Canceled, false, context.Canceled},
		{"real-error", sqlError, false, sqlError},
		{"real-error-concurrent-completion", sqlError, true, sqlError},
		{"lost-claim", queue.ErrLostClaim, false, queue.ErrLostClaim},
		{"lost-claim-concurrent-completion", queue.ErrLostClaim, true, queue.ErrLostClaim},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ticks := make(chan time.Time, 1)
			ticks <- time.Now()
			called := false
			err := renewJobClaim(ctx, ticks, func(context.Context) error {
				called = true
				if test.cancel {
					cancel()
				}
				return test.err
			})
			if !called || !errors.Is(err, test.want) {
				t.Fatal(called, err, test.want)
			}
		})
	}
}

func TestClaimRenewalOrdinaryStopAndContinuedRenewals(t *testing.T) {
	parent := context.Background()
	jobCtx, cancel := context.WithCancel(parent)
	ticks := make(chan time.Time, 2)
	ticks <- time.Now()
	ticks <- time.Now()
	calls := 0
	if err := renewJobClaim(jobCtx, ticks, func(context.Context) error {
		calls++
		if calls == 2 {
			cancel()
		}
		return nil
	}); err != nil || calls != 2 || parent.Err() != nil {
		t.Fatal(err, calls, parent.Err())
	}
	// Each subsequent job retains a fresh renewal lifecycle on the live worker.
	next, stop := context.WithCancel(parent)
	defer stop()
	ticks <- time.Now()
	if err := renewJobClaim(next, ticks, func(context.Context) error { stop(); return nil }); err != nil {
		t.Fatal(err)
	}
}

// Force Queue.Renew to be genuinely in flight behind a PostgreSQL row lock,
// then perform the worker's Process-complete cancellation while its parent lives.
func TestClaimRenewalCompletionCancelsBlockedPG18Renewal(t *testing.T) {
	e := integrationEngine(t)
	parent, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	if _, err := queue.Enqueue(parent, e.DB.Pool, "chain-indexer-discover", Work{Kind: "chain-start"}, "renewal-completion", 0); err != nil {
		t.Fatal(err)
	}
	job, err := e.Queue.Claim(parent, "chain-indexer-discover")
	if err != nil || job == nil {
		t.Fatal(job, err)
	}
	lock, err := e.DB.Pool.Begin(parent)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Rollback(context.Background())
	if _, err = lock.Exec(parent, `SELECT id FROM indexer_jobs WHERE id=$1::uuid FOR UPDATE`, job.ID); err != nil {
		t.Fatal(err)
	}
	jobCtx, completed := context.WithCancel(parent)
	defer completed()
	ticks := make(chan time.Time, 1)
	ticks <- time.Now()
	result := make(chan error, 1)
	sqlResult := make(chan error, 1)
	go func() {
		result <- renewJobClaim(jobCtx, ticks, func(ctx context.Context) error { err := e.Queue.Renew(ctx, job); sqlResult <- err; return err })
	}()
	for {
		var blocked bool
		if err = e.DB.Pool.QueryRow(parent, `SELECT EXISTS(SELECT FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock' AND query LIKE 'UPDATE indexer_jobs SET locked_until=%')`).Scan(&blocked); err != nil {
			t.Fatal(err)
		}
		if blocked {
			break
		}
		select {
		case <-parent.Done():
			t.Fatal("renewal never reached actual row lock", parent.Err())
		case <-time.After(5 * time.Millisecond):
		}
	}
	completed()
	select {
	case err = <-result:
		if err != nil {
			t.Fatal("ordinary job completion became fatal renewal", err)
		}
	case <-parent.Done():
		t.Fatal("renewal failed to join", parent.Err())
	}
	if err = <-sqlResult; !errors.Is(err, context.Canceled) {
		t.Fatal("did not exercise SQL cancellation", err)
	}
	if parent.Err() != nil {
		t.Fatal("worker parent canceled", parent.Err())
	}
	if err = lock.Rollback(parent); err != nil {
		t.Fatal(err)
	}
	// A true stale claim remains observable; it is not reclassified as stop.
	stale := *job
	stale.Token++
	liveTicks := make(chan time.Time, 1)
	liveTicks <- time.Now()
	if err = renewJobClaim(parent, liveTicks, func(ctx context.Context) error { return e.Queue.Renew(ctx, &stale) }); !errors.Is(err, queue.ErrLostClaim) {
		t.Fatal("stale token hidden", err)
	}
	// A real PostgreSQL error also remains observable through the same loop.
	brokenTicks := make(chan time.Time, 1)
	brokenTicks <- time.Now()
	if err = renewJobClaim(parent, brokenTicks, func(ctx context.Context) error { _, err := e.DB.Pool.Exec(ctx, `SELECT 1/0`); return err }); err == nil || errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "22012") {
		t.Fatal("real SQL error hidden", err)
	}
}
