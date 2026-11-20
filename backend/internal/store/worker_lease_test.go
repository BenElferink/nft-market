package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestWorkerLeaseExclusivityAndReplacement(t *testing.T) {
	db, _ := integrationDB(t)
	ctx := context.Background()
	first, err := db.AcquireWorkerLease(ctx, "chain-source:mainnet", "first", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.AcquireWorkerLease(ctx, first.Name, "second", time.Minute); !errors.Is(err, ErrWorkerLeaseHeld) {
		t.Fatalf("concurrent source admitted: %v", err)
	}
	if err = first.Release(ctx); err != nil {
		t.Fatal(err)
	}
	second, err := db.AcquireWorkerLease(ctx, first.Name, "second", time.Minute)
	if err != nil || second.Token <= first.Token {
		t.Fatalf("nonmonotonic replacement: %+v %v", second, err)
	}
	if err = first.Renew(ctx, time.Minute); !errors.Is(err, ErrWorkerLeaseLost) {
		t.Fatalf("stale renewal: %v", err)
	}
	if err = first.Release(ctx); !errors.Is(err, ErrWorkerLeaseLost) {
		t.Fatalf("stale release: %v", err)
	}
	if err = db.WithTx(ctx, func(tx pgx.Tx) error { return first.Assert(ctx, tx) }); !errors.Is(err, ErrWorkerLeaseLost) {
		t.Fatalf("stale fence admitted: %v", err)
	}
	if err = db.WithTx(ctx, func(tx pgx.Tx) error { return second.Assert(ctx, tx) }); err != nil {
		t.Fatal(err)
	}
}

func TestWorkerLeaseExpiredFenceCannotRenew(t *testing.T) {
	db, _ := integrationDB(t)
	ctx := context.Background()
	l, err := db.AcquireWorkerLease(ctx, "chain-source:mainnet", "first", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Pool.Exec(ctx, `UPDATE worker_leases SET lease_until=clock_timestamp()-interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	if err = l.Renew(ctx, time.Minute); !errors.Is(err, ErrWorkerLeaseLost) {
		t.Fatalf("expired lease revived: %v", err)
	}
	if err = db.WithTx(ctx, func(tx pgx.Tx) error { return l.Assert(ctx, tx) }); !errors.Is(err, ErrWorkerLeaseLost) {
		t.Fatalf("expired lease admitted: %v", err)
	}
	replacement, err := db.AcquireWorkerLease(ctx, l.Name, "replacement", time.Minute)
	if err != nil || replacement.Token != l.Token+1 {
		t.Fatalf("replacement %+v %v", replacement, err)
	}
}

func TestWorkerLeaseCheckDoesNotBlockRenew(t *testing.T) {
	db, _ := integrationDB(t)
	ctx := context.Background()
	l, err := db.AcquireWorkerLease(ctx, "chain-source:mainnet", "first", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	err = db.WithTx(ctx, func(tx pgx.Tx) error {
		if err := l.Check(ctx, tx); err != nil {
			return err
		}
		rctx, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		return l.Renew(rctx, time.Minute)
	})
	if err != nil {
		t.Fatalf("renew blocked behind Check: %v", err)
	}
	if _, err = db.Pool.Exec(ctx, `UPDATE worker_leases SET lease_until=clock_timestamp()-interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	if err = db.WithTx(ctx, func(tx pgx.Tx) error { return l.Check(ctx, tx) }); !errors.Is(err, ErrWorkerLeaseLost) {
		t.Fatalf("expired lease passed Check: %v", err)
	}
}

func TestWorkerLeaseAssertLocksUntilCommit(t *testing.T) {
	db, _ := integrationDB(t)
	ctx := context.Background()
	a, err := db.AcquireWorkerLease(ctx, "chain-source:mainnet", "a", 300*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	var bErr error
	err = db.WithTx(ctx, func(tx pgx.Tx) error {
		if err := a.Assert(ctx, tx); err != nil {
			return err
		}
		time.Sleep(400 * time.Millisecond) // lease expires while the lock is held
		bctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		defer cancel()
		_, bErr = db.AcquireWorkerLease(bctx, a.Name, "b", time.Minute)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if bErr == nil {
		t.Fatal("replacement acquired through a locked lease row")
	}
	b, err := db.AcquireWorkerLease(ctx, a.Name, "b", time.Minute)
	if err != nil || b.Token != a.Token+1 {
		t.Fatalf("replacement after commit: %+v %v", b, err)
	}
}

func TestWorkerLeaseAcquireBehindLockReportsHeld(t *testing.T) {
	db, _ := integrationDB(t)
	ctx := context.Background()
	a, err := db.AcquireWorkerLease(ctx, "chain-source:mainnet", "a", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	err = db.WithTx(ctx, func(tx pgx.Tx) error {
		if err := a.Assert(ctx, tx); err != nil {
			return err
		}
		start := time.Now()
		_, bErr := db.AcquireWorkerLease(ctx, a.Name, "b", time.Minute)
		if !errors.Is(bErr, ErrWorkerLeaseHeld) || time.Since(start) > 8*time.Second {
			t.Fatalf("acquire behind lock: %v after %s", bErr, time.Since(start))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
