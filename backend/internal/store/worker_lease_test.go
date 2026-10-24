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
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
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
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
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
