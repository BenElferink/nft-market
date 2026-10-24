package queue

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

func TestSourceCommitRequiresCurrentWorkerFence(t *testing.T) {
	db := integrationDB(t)
	q := Queue{DB: db, SourceLeaseRequired: true}
	ctx := context.Background()
	if _, err := Enqueue(ctx, db.Pool, "chain-indexer-discover", map[string]string{"kind": "chain-discover"}, "source", 0); err != nil {
		t.Fatal(err)
	}
	j, err := q.Claim(ctx, "chain-indexer-discover")
	if err != nil || j == nil {
		t.Fatal(j, err)
	}
	called := false
	if err = q.Commit(ctx, j, func(tx pgx.Tx) error { called = true; return nil }); !errors.Is(err, store.ErrWorkerLeaseLost) || called {
		t.Fatalf("unfenced write called=%v error=%v", called, err)
	}
	first, err := db.AcquireWorkerLease(ctx, "chain-source:mainnet", "old", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err = first.Release(ctx); err != nil {
		t.Fatal(err)
	}
	second, err := db.AcquireWorkerLease(ctx, first.Name, "new", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err = q.Commit(store.WithWorkerLease(ctx, first), j, func(tx pgx.Tx) error { called = true; return nil }); !errors.Is(err, store.ErrWorkerLeaseLost) || called {
		t.Fatalf("stale write called=%v error=%v", called, err)
	}
	if err = q.Commit(store.WithWorkerLease(ctx, second), j, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO home_rollups(scope,body) VALUES('source-fence','{}')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestSourceLeaseExpiryInsideCommitRollsBackEffectsAndCompletion(t *testing.T) {
	db := integrationDB(t)
	q := Queue{DB: db, SourceLeaseRequired: true}
	ctx := context.Background()
	if _, err := Enqueue(ctx, db.Pool, "chain-indexer-discover", map[string]string{"kind": "chain-discover"}, "source", 0); err != nil {
		t.Fatal(err)
	}
	j, err := q.Claim(ctx, "chain-indexer-discover")
	if err != nil || j == nil {
		t.Fatal(j, err)
	}
	lease, err := db.AcquireWorkerLease(ctx, "chain-source:mainnet", "owner", 200*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	called := false
	err = q.Commit(store.WithWorkerLease(ctx, lease), j, func(tx pgx.Tx) error {
		called = true
		if _, err := tx.Exec(ctx, `INSERT INTO home_rollups(scope,body) VALUES('expired-source','{}')`); err != nil {
			return err
		}
		// now() remains before the deadline; the precommit check must use the
		// advancing database wall clock after the callback has crossed it.
		_, err := tx.Exec(ctx, `SELECT pg_sleep(0.25)`)
		return err
	})
	if !errors.Is(err, store.ErrWorkerLeaseLost) || !called {
		t.Fatalf("expired callback committed or never started: called=%v error=%v", called, err)
	}
	var effects int
	var finished bool
	if err = db.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM home_rollups WHERE scope='expired-source'),finished_at IS NOT NULL FROM indexer_jobs WHERE id=$1`, j.ID).Scan(&effects, &finished); err != nil || effects != 0 || finished {
		t.Fatalf("partial source effects=%d finished=%v error=%v", effects, finished, err)
	}
	replacement, err := db.AcquireWorkerLease(ctx, lease.Name, "replacement", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err = q.Commit(store.WithWorkerLease(ctx, replacement), j, func(tx pgx.Tx) error { return nil }); err != nil {
		t.Fatalf("replacement could not replay rolled back work: %v", err)
	}
}

func TestReplacementSourceImmediatelyFencesInterruptedJobClaims(t *testing.T) {
	db := integrationDB(t)
	q := Queue{DB: db, SourceLeaseRequired: true}
	ctx := context.Background()
	if _, err := Enqueue(ctx, db.Pool, "chain-indexer-discover", map[string]string{"kind": "chain-discover"}, "crashed-source", 0); err != nil {
		t.Fatal(err)
	}
	old, err := q.Claim(ctx, "chain-indexer-discover")
	if err != nil || old == nil {
		t.Fatal(old, err)
	}
	lease, err := db.AcquireWorkerLease(ctx, "chain-source:mainnet", "replacement", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err = q.RecoverSourceClaims(store.WithWorkerLease(ctx, lease)); err != nil {
		t.Fatal(err)
	}
	if err = q.Renew(ctx, old); !errors.Is(err, ErrLostClaim) {
		t.Fatalf("crashed worker renewed after handoff: %v", err)
	}
	if err = q.Fail(ctx, old, errors.New("stale")); !errors.Is(err, ErrLostClaim) {
		t.Fatalf("crashed worker delayed replacement: %v", err)
	}
	next, err := q.Claim(ctx, "chain-indexer-discover")
	if err != nil || next == nil || next.ID != old.ID || next.Attempts != old.Attempts+1 || next.Token <= old.Token {
		t.Fatalf("handoff did not replay same interrupted work: old=%+v next=%+v error=%v", old, next, err)
	}
	if err = q.Commit(store.WithWorkerLease(ctx, lease), next, func(pgx.Tx) error { return nil }); err != nil {
		t.Fatal(err)
	}
}

func TestAbandonReturnsOnlyCurrentInterruptedClaim(t *testing.T) {
	db := integrationDB(t)
	q := Queue{DB: db}
	ctx := context.Background()
	enqueue(t, q, "interrupted")
	first := claim(t, q)
	if err := q.Abandon(ctx, first); err != nil {
		t.Fatal(err)
	}
	second := claim(t, q)
	if second.Attempts != first.Attempts || second.Token != first.Token+1 {
		t.Fatalf("interruption consumed retry or fence: %+v %+v", first, second)
	}
	if err := q.Abandon(ctx, first); !errors.Is(err, ErrLostClaim) {
		t.Fatalf("stale abandonment: %v", err)
	}
	if err := q.Commit(ctx, second, func(tx pgx.Tx) error { return nil }); err != nil {
		t.Fatal(err)
	}
}
