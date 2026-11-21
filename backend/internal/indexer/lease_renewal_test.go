package indexer

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/internal/testdb"
)

type scriptedRenewer struct {
	mu    sync.Mutex
	calls int
	errs  []error // consumed in order; the last repeats
}

func (r *scriptedRenewer) Renew(ctx context.Context, _ time.Duration) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	return r.errs[min(r.calls-1, len(r.errs)-1)]
}

func (r *scriptedRenewer) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

// ttl 400ms and interval 20ms give a 360ms retry budget.
func fastRenewal() leaseRenewal {
	return leaseRenewal{ttl: 400 * time.Millisecond, interval: 20 * time.Millisecond, attemptTimeout: 20 * time.Millisecond, backoff: 5 * time.Millisecond, now: time.Now}
}

func runRenewal(ctx context.Context, r leaseRenewer, p leaseRenewal) (context.Context, context.CancelFunc, <-chan error) {
	leaseCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- renewSourceLease(leaseCtx, cancel, r, p, time.Now()) }()
	return leaseCtx, cancel, done
}

func TestLeaseRenewalTransientFailureDoesNotCancel(t *testing.T) {
	r := &scriptedRenewer{errs: []error{errors.New("connection reset"), context.DeadlineExceeded, nil}}
	leaseCtx, cancel, done := runRenewal(context.Background(), r, fastRenewal())
	defer cancel()
	deadline := time.Now().Add(2 * time.Second)
	for r.count() < 6 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if r.count() < 6 {
		t.Fatalf("renewal did not continue after transient failures: %d calls", r.count())
	}
	if leaseCtx.Err() != nil {
		t.Fatal("transient failure cancelled the pipelines")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("clean stop returned %v", err)
	}
}

func TestLeaseRenewalBudgetExhaustionCancelsWithLastError(t *testing.T) {
	transient := errors.New("pool exhausted")
	r := &scriptedRenewer{errs: []error{transient}}
	start := time.Now()
	leaseCtx, cancel, done := runRenewal(context.Background(), r, fastRenewal())
	defer cancel()
	select {
	case err := <-done:
		if !errors.Is(err, transient) {
			t.Fatalf("want last error, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("budget never exhausted")
	}
	if leaseCtx.Err() == nil {
		t.Fatal("pipelines not cancelled")
	}
	if elapsed := time.Since(start); elapsed < 340*time.Millisecond || elapsed > 700*time.Millisecond {
		t.Fatalf("cancelled after %v, want about the 360ms budget", elapsed)
	}
	if r.count() < 3 {
		t.Fatalf("expected retries, got %d attempts", r.count())
	}
}

func TestLeaseRenewalDefinitiveLossCancelsImmediately(t *testing.T) {
	for name, lost := range map[string]error{"plain": store.ErrWorkerLeaseLost, "wrapped": errors.Join(errors.New("ctx"), store.ErrWorkerLeaseLost)} {
		t.Run(name, func(t *testing.T) {
			r := &scriptedRenewer{errs: []error{lost}}
			start := time.Now()
			leaseCtx, cancel, done := runRenewal(context.Background(), r, fastRenewal())
			defer cancel()
			err := <-done
			if !errors.Is(err, store.ErrWorkerLeaseLost) || leaseCtx.Err() == nil {
				t.Fatalf("err %v, cancelled %v", err, leaseCtx.Err() != nil)
			}
			if r.count() != 1 || time.Since(start) > 150*time.Millisecond {
				t.Fatalf("waited for budget: %d attempts in %v", r.count(), time.Since(start))
			}
		})
	}
}

func TestLeaseRenewalShutdownDuringBackoffReturnsPromptly(t *testing.T) {
	p := fastRenewal()
	p.ttl, p.backoff = time.Hour, time.Hour // budget and first backoff far exceed the test
	r := &scriptedRenewer{errs: []error{errors.New("network down")}}
	parent, stop := context.WithCancel(context.Background())
	defer stop()
	_, cancel, done := runRenewal(parent, r, p)
	defer cancel()
	for r.count() == 0 {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond) // now inside the backoff pause
	begin := time.Now()
	stop()
	select {
	case err := <-done:
		if err != nil || time.Since(begin) > time.Second {
			t.Fatalf("err %v after %v", err, time.Since(begin))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown waited for backoff")
	}
}

func TestLeaseRenewalAgainstDatabaseLoss(t *testing.T) {
	db := &store.DB{Pool: testdb.Open(t)}
	ctx := context.Background()
	expire := func(l *store.WorkerLease) {
		if _, err := db.Pool.Exec(ctx, `UPDATE worker_leases SET lease_until=clock_timestamp()-interval '1 second' WHERE name=$1`, l.Name); err != nil {
			t.Fatal(err)
		}
	}
	for name, takeover := range map[string]func(*store.WorkerLease){
		"other owner with new fence": func(l *store.WorkerLease) {
			expire(l)
			if _, err := db.AcquireWorkerLease(ctx, l.Name, "other", time.Minute); err != nil {
				t.Fatal(err)
			}
		},
		"expired deadline": expire,
	} {
		t.Run(name, func(t *testing.T) {
			lease, err := db.AcquireWorkerLease(ctx, "chain-source:"+name, "me", time.Minute)
			if err != nil {
				t.Fatal(err)
			}
			p := fastRenewal()
			p.ttl, p.backoff = time.Minute, time.Hour // a transient classification would hang
			takeover(lease)
			leaseCtx, cancel, done := runRenewal(ctx, lease, p)
			defer cancel()
			select {
			case err := <-done:
				if !errors.Is(err, store.ErrWorkerLeaseLost) || leaseCtx.Err() == nil {
					t.Fatalf("err %v, cancelled %v", err, leaseCtx.Err() != nil)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("definitive loss was retried")
			}
		})
	}
}

// failures that sum to more than the 360ms budget, but are separated by
// successes, must never cancel.
type flappingRenewer struct {
	mu    sync.Mutex
	calls int
}

func (r *flappingRenewer) Renew(ctx context.Context, _ time.Duration) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	if r.calls%4 == 0 { // success after three straight failures
		return nil
	}
	return errors.New("transient")
}

func TestLeaseRenewalSuccessResetsBudget(t *testing.T) {
	r := &flappingRenewer{}
	p := fastRenewal()
	p.ttl = 200 * time.Millisecond // budget 160ms; each failure run plus backoff stays inside it
	p.interval = 20 * time.Millisecond
	p.backoff = 5 * time.Millisecond
	leaseCtx, cancel, done := runRenewal(context.Background(), r, p)
	defer cancel()
	time.Sleep(900 * time.Millisecond) // many times the 160ms budget in total
	r.mu.Lock()
	calls := r.calls
	r.mu.Unlock()
	if leaseCtx.Err() != nil {
		t.Fatalf("budget not reset by successes (%d calls)", calls)
	}
	if calls < 12 {
		t.Fatalf("too few attempts: %d", calls)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestLeaseRenewalRejectsAttemptTimeoutAboveInterval(t *testing.T) {
	p := fastRenewal()
	p.attemptTimeout = 2 * p.interval
	ctx, cancel := context.WithCancel(context.Background())
	if err := renewSourceLease(ctx, cancel, &scriptedRenewer{errs: []error{nil}}, p, time.Now()); err == nil {
		t.Fatal("invalid policy accepted")
	}
}
