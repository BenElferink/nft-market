package store

import (
	"context"
	"errors"
	"github.com/benelferink/nft-market/backend/baseline"
	"github.com/benelferink/nft-market/backend/internal/maintenance"
	"github.com/jackc/pgx/v5/pgxpool"
	"strings"
	"testing"
	"time"
)

func singleConnectionDB(t *testing.T, raw, role string) *DB {
	t.Helper()
	pc, err := pgxpool.ParseConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	if role != "" {
		pc.ConnConfig.User = role
	}
	pc.MaxConns = 1
	pc.ConnConfig.RuntimeParams = map[string]string{"search_path": baseline.SearchPath}
	pool, err := pgxpool.NewWithConfig(context.Background(), pc)
	if err != nil {
		t.Fatal(err)
	}
	db := &DB{Pool: pool}
	t.Cleanup(db.Close)
	return db
}

func TestMaintenanceBorrowedConnectionUnlocksExactlyOnce(t *testing.T) {
	db, raw := integrationDB(t)
	one := singleConnectionDB(t, raw, "")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := one.Pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Release()
	guard, err := maintenance.LockConn(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	guard.Close()
	guard.Close()
	var answer int
	if err = c.QueryRow(ctx, `SELECT 42`).Scan(&answer); err != nil || answer != 42 {
		t.Fatalf("borrowed handle released or poisoned: %d %v", answer, err)
	}
	contender, err := maintenance.Lock(ctx, db.Pool)
	if err != nil {
		t.Fatalf("advisory count remained: %v", err)
	}
	contender.Close()
}

func TestMaintenanceOperatorPoolOneExactRecoveryAndPermissions(t *testing.T) {
	db, raw := integrationDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	operator := singleConnectionDB(t, raw, "")
	for _, role := range baseline.Groups {
		var mutate, acquire, recover, assert bool
		err := db.Pool.QueryRow(ctx, `SELECT has_table_privilege($1,'operations.platform_change_fence','UPDATE'),has_function_privilege($1,'operations.maintenance_acquire(text,text)','EXECUTE'),has_function_privilege($1,'operations.maintenance_recover(text,text,bigint,text)','EXECUTE'),has_function_privilege($1,'operations.maintenance_assert_owner(text,text,bigint)','EXECUTE')`, role).Scan(&mutate, &acquire, &recover, &assert)
		if err != nil || mutate || acquire || recover || assert {
			t.Fatalf("%s maintenance escalation: %v/%v/%v/%v %v", role, mutate, acquire, recover, assert, err)
		}
	}
	if err := maintenance.Run(ctx, operator.Pool, "repair", "qa-repair", func(work context.Context) error {
		f, ok := maintenance.OperationFromContext(work)
		if !ok || f.Kind != "repair" {
			t.Fatal("missing exact operation context")
		}
		tx, err := operator.Pool.Begin(work)
		if err != nil {
			return err
		}
		defer tx.Rollback(work)
		var x int
		if err = tx.QueryRow(work, `SELECT 7`).Scan(&x); err != nil {
			return err
		}
		if _, err = maintenance.BeginOperation(work, db.Pool, "repair", "overlap"); !errors.Is(err, maintenance.ErrBusy) {
			t.Fatal("durable operations overlapped", err)
		}
		return tx.Commit(work)
	}); err != nil {
		t.Fatalf("pool1 callback deadlocked: %v", err)
	}
	fence, err := maintenance.ReadFence(ctx, operator.Pool)
	if err != nil || fence.Kind != "" {
		t.Fatalf("completed owner retained: %+v %v", fence, err)
	}
	// A real server-side termination releases advisory ownership, never the durable
	// owner. Recovery is exact and requires a separately reviewed receipt.
	guard, abandoned, err := maintenance.AcquireMaintenance(ctx, operator.Pool, "repair", "qa-crash")
	if err != nil {
		t.Fatal(err)
	}
	pid := guard.Conn.Conn().PgConn().PID()
	var terminated bool
	if err = db.Pool.QueryRow(ctx, `SELECT pg_terminate_backend($1)`, pid).Scan(&terminated); err != nil || !terminated {
		t.Fatal("terminate old session", terminated, err)
	}
	guard.Close()
	if _, err = maintenance.BeginOperation(ctx, operator.Pool, "repair", "qa-replacement"); !errors.Is(err, maintenance.ErrBusy) {
		t.Fatalf("crash cleared durable owner: %v", err)
	}
	recovery, err := maintenance.Lock(ctx, operator.Pool)
	if err != nil {
		t.Fatal(err)
	}
	wrong := abandoned
	wrong.Token++
	if err = recovery.Recover(ctx, wrong, strings.Repeat("a", 64)); !errors.Is(err, maintenance.ErrBusy) {
		t.Fatalf("stale recovery accepted: %v", err)
	}
	if err = recovery.Recover(ctx, abandoned, strings.Repeat("a", 64)); err != nil {
		t.Fatal(err)
	}
	recovery.Close()
	replacement, err := maintenance.BeginOperation(ctx, operator.Pool, "repair", "qa-replacement")
	if err != nil {
		t.Fatal(err)
	}
	recovery, err = maintenance.Lock(ctx, operator.Pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = recovery.Recover(ctx, abandoned, strings.Repeat("a", 64)); !errors.Is(err, maintenance.ErrBusy) {
		t.Fatalf("old receipt cleared new owner: %v", err)
	}
	recovery.Close()
	if err = replacement.Release(ctx); err != nil {
		t.Fatal(err)
	}
	var receipts int
	if err = db.Pool.QueryRow(ctx, `SELECT count(*) FROM operations.platform_change_recoveries WHERE owner='qa-crash' AND token=$1`, abandoned.Token).Scan(&receipts); err != nil || receipts != 1 {
		t.Fatalf("recovery receipt not atomic: %d %v", receipts, err)
	}
	err = maintenance.Run(ctx, operator.Pool, "repair", "qa-failed", func(context.Context) error { return errors.New("business failure") })
	if err == nil || !strings.Contains(err.Error(), "retains maintenance owner") {
		t.Fatalf("failed work concealed retained owner: %v", err)
	}
	failed, err := maintenance.ReadFence(ctx, operator.Pool)
	if err != nil || failed.Kind != "repair" {
		t.Fatal("failed callback released owner", failed, err)
	}
	cleanup, err := maintenance.Lock(ctx, operator.Pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = cleanup.Recover(ctx, failed, strings.Repeat("f", 64)); err != nil {
		t.Fatal(err)
	}
	cleanup.Close()
}
