package store

import (
	"context"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/testdb"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func startPoolFixture(t *testing.T, workload string, verified *atomic.Int32) *DB {
	t.Helper()
	testdb.Open(t) // validates the disposable database and applies the baseline
	pc, err := pgxpool.ParseConfig(os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	pc.MaxConns = 2
	pc.ConnConfig.TLSConfig = nil
	pc.ConnConfig.Fallbacks = nil
	pc.ConnConfig.RuntimeParams = map[string]string{"application_name": "aggro:" + workload}
	c := config.Config{Runtime: config.DatabaseRuntime{Workload: workload, StartupTimeout: 20 * time.Second}}
	db, err := startPool(context.Background(), c, pc, func(context.Context, *pgx.Conn) error {
		verified.Add(1)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return db
}

func TestStartPoolWorkerGetsBoundedLeasePool(t *testing.T) {
	var verified atomic.Int32
	db := startPoolFixture(t, "worker", &verified)
	if db.LeasePool == nil || db.LeasePool.Config().MaxConns != 1 {
		t.Fatalf("worker lease pool: %+v", db.LeasePool)
	}
	if db.LeasePool == db.Pool {
		t.Fatal("lease pool is the shared pool")
	}
	// Shared pool verified one connection (ping); the lease pool must also run
	// the hook for its own connection.
	if verified.Load() < 2 {
		t.Fatalf("verify hook ran %d times, want shared and lease connections", verified.Load())
	}
	var app, lock, stmt string
	err := db.LeasePool.QueryRow(context.Background(), `SELECT current_setting('application_name'),current_setting('lock_timeout'),current_setting('statement_timeout')`).Scan(&app, &lock, &stmt)
	if err != nil || app != "aggro:worker-lease" || lock != "5s" || stmt != "8s" {
		t.Fatalf("lease session params: %q %q %q %v", app, lock, stmt, err)
	}
	if err = db.Pool.QueryRow(context.Background(), `SELECT current_setting('application_name')`).Scan(&app); err != nil || app != "aggro:worker" {
		t.Fatalf("shared pool params leaked or changed: %q %v", app, err)
	}
}

func TestStartPoolAPIHasNoLeasePool(t *testing.T) {
	var verified atomic.Int32
	if db := startPoolFixture(t, "api", &verified); db.LeasePool != nil {
		t.Fatal("api workload opened a lease pool")
	}
}

func leaseDeadlinePassed(t *testing.T, db *DB, l *WorkerLease) bool {
	t.Helper()
	var passed bool
	if err := db.Pool.QueryRow(context.Background(), `SELECT lease_until<=clock_timestamp() FROM worker_leases WHERE name=$1`, l.Name).Scan(&passed); err != nil {
		t.Fatal(err)
	}
	return passed
}

func TestWorkerLeaseReleaseUsesLeasePoolAndFallsBack(t *testing.T) {
	db, _ := integrationDB(t)
	ctx := context.Background()
	cfg := db.Pool.Config()
	cfg.MaxConns, cfg.MinConns = 1, 0
	reserved, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer reserved.Close()
	db.LeasePool = reserved

	// Normal path: the reserved connection releases even with the shared pool
	// fully held.
	first, err := db.AcquireWorkerLease(ctx, "chain-source:release-a", "owner", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	for {
		bctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		tx, err := db.Pool.Begin(bctx)
		cancel()
		if err != nil {
			break
		}
		defer tx.Rollback(ctx)
	}
	rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	err = first.Release(rctx)
	cancel()
	if err != nil {
		t.Fatalf("release on reserved connection: %v", err)
	}

	var passed bool
	if err = reserved.QueryRow(ctx, `SELECT lease_until<=clock_timestamp() FROM worker_leases WHERE name=$1`, first.Name).Scan(&passed); err != nil || !passed {
		t.Fatalf("lease not released: %v %v", passed, err)
	}
}

func TestWorkerLeaseReleaseFallsBackToSharedPool(t *testing.T) {
	db, _ := integrationDB(t)
	ctx := context.Background()
	cfg := db.Pool.Config()
	cfg.MaxConns, cfg.MinConns = 1, 0
	reserved, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	db.LeasePool = reserved
	lease, err := db.AcquireWorkerLease(ctx, "chain-source:release-b", "owner", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	reserved.Close() // the reserved connection is unusable
	if err = lease.Release(ctx); err != nil {
		t.Fatalf("fallback release: %v", err)
	}
	if !leaseDeadlinePassed(t, db, lease) {
		t.Fatal("fallback did not release the lease")
	}
}
