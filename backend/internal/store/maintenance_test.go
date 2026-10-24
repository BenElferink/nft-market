package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/maintenance"
	"github.com/benelferink/nft-market/backend/migrations"
	"github.com/jackc/pgx/v5"
)

func singleConnectionDB(t *testing.T, raw, role string) *DB {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if role != "" {
		u.User = url.User(role)
	}
	db, err := Open(context.Background(), config.Config{DatabaseURL: u.String(), DatabaseMaxConnections: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if db.Pool.Config().MaxConns != 1 {
		t.Fatal("operator fixture must use exactly one connection")
	}
	return db
}

func maintenanceRoles(t *testing.T, db *DB) {
	t.Helper()
	for _, role := range []string{"aggro_operator", "aggro_migrator", "aggro_api", "aggro_indexer", "aggro_authorizer", "aggro_console_web", "aggro_console_collector", "aggro_capacity_controller"} {
		var exists bool
		if err := db.Pool.QueryRow(context.Background(), `SELECT EXISTS(SELECT FROM pg_roles WHERE rolname=$1)`, role).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if exists {
			continue
		}
		quoted := pgx.Identifier{role}.Sanitize()
		if _, err := db.Pool.Exec(context.Background(), "CREATE ROLE "+quoted+" LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if _, err := db.Pool.Exec(context.Background(), "DROP OWNED BY "+quoted+"; DROP ROLE "+quoted); err != nil {
				t.Error(err)
			}
		})
	}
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
	maintenanceRoles(t, db)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	operator := singleConnectionDB(t, raw, "aggro_operator")
	for _, role := range []string{"aggro_api", "aggro_indexer", "aggro_authorizer", "aggro_console_web", "aggro_console_collector", "aggro_capacity_controller"} {
		var mutate, acquire, recover, assert bool
		err := db.Pool.QueryRow(ctx, `SELECT has_table_privilege($1,'public.platform_change_fence','UPDATE'),has_function_privilege($1,'public.maintenance_acquire(text,text)','EXECUTE'),has_function_privilege($1,'public.maintenance_recover(text,text,bigint,text)','EXECUTE'),has_function_privilege($1,'public.maintenance_assert_owner(text,text,bigint)','EXECUTE')`, role).Scan(&mutate, &acquire, &recover, &assert)
		if err != nil || mutate || acquire || recover || assert {
			t.Fatalf("%s maintenance escalation: %v/%v/%v/%v %v", role, mutate, acquire, recover, assert, err)
		}
	}
	if _, err := operator.Pool.Exec(ctx, `UPDATE public.platform_change_fence SET kind=''`); err == nil {
		t.Fatal("operator gained direct fence mutation")
	}
	if _, err := operator.Pool.Exec(ctx, `INSERT INTO public.platform_change_recoveries(kind,owner,token,receipt_sha256) VALUES('repair','invented',1,repeat('a',64))`); err == nil {
		t.Fatal("operator gained direct recovery mutation")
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
		if _, err = db.Pool.Exec(work, `SELECT public.capacity_begin_resize($1)`, strings.Repeat("b", 32)); err == nil {
			t.Fatal("resize overlapped durable operation after acquisition session returned")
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
	if err = db.Pool.QueryRow(ctx, `SELECT count(*) FROM public.platform_change_recoveries WHERE owner='qa-crash' AND token=$1`, abandoned.Token).Scan(&receipts); err != nil || receipts != 1 {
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

func applyOldMigrationsThrough(t *testing.T, db *DB, last string) {
	t.Helper()
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `CREATE TABLE schema_migrations(id text PRIMARY KEY,checksum text NOT NULL,applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		t.Fatal(err)
	}
	entries, err := migrations.Files.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") || entry.Name() > last {
			continue
		}
		data, err := migrations.Files.ReadFile(entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		tx, err := db.Pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = tx.Exec(ctx, string(data)); err == nil {
			_, err = tx.Exec(ctx, `INSERT INTO schema_migrations(id,checksum) VALUES($1,$2)`, strings.TrimSuffix(entry.Name(), ".sql"), hex.EncodeToString(sum[:]))
		}
		if err != nil {
			tx.Rollback(ctx)
			t.Fatal(err)
		}
		if err = tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMaintenanceMigrationUpgradePoolOneAndFailureFence(t *testing.T) {
	db, raw := integrationDB(t)
	applyOldMigrationsThrough(t, db, "036_capacity_controller.sql")
	one := singleConnectionDB(t, raw, "")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, err := one.Migrate(ctx); err != nil {
		t.Fatalf("036 to038 upgrade failed with pool1: %v", err)
	}
	fence, err := maintenance.ReadFence(ctx, one.Pool)
	if err != nil || fence.Kind != "" || fence.Token < 1 {
		t.Fatalf("upgrade ownership: %+v %v", fence, err)
	}
	var checksum string
	if err = db.Pool.QueryRow(ctx, `SELECT checksum FROM schema_migrations WHERE id='001_init'`).Scan(&checksum); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Pool.Exec(ctx, `UPDATE schema_migrations SET checksum='tampered' WHERE id='001_init'`); err != nil {
		t.Fatal(err)
	}
	if _, err = one.Migrate(ctx); err == nil || !strings.Contains(err.Error(), "retain maintenance owner") {
		t.Fatalf("failed migration concealed owner: %v", err)
	}
	fence, err = maintenance.ReadFence(ctx, one.Pool)
	if err != nil || fence.Kind != "migration" {
		t.Fatalf("failure cleared fence: %+v %v", fence, err)
	}
	if _, err = db.Pool.Exec(ctx, `UPDATE schema_migrations SET checksum=$1 WHERE id='001_init'`, checksum); err != nil {
		t.Fatal(err)
	}
	if _, err = one.Migrate(ctx); !errors.Is(err, maintenance.ErrBusy) {
		t.Fatalf("retry replaced abandoned migration: %v", err)
	}
	guard, err := maintenance.Lock(ctx, one.Pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = guard.Recover(ctx, fence, strings.Repeat("d", 64)); err != nil {
		t.Fatal(err)
	}
	guard.Close()
	if _, err = one.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestMaintenanceFreshBootstrapCrashRetainsFirst036Owner(t *testing.T) {
	db, raw := integrationDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	blocker, err := db.Pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Release()
	const pauseKey = 98177217
	if _, err = blocker.Exec(ctx, `SELECT pg_advisory_lock($1)`, pauseKey); err != nil {
		t.Fatal(err)
	}
	defer blocker.Exec(context.Background(), `SELECT pg_advisory_unlock($1)`, pauseKey)
	// This test-only DDL hook pauses the first command AFTER036 commits. No
	// migration bytes or production runner seams are changed for fault injection.
	if _, err = db.Pool.Exec(ctx, fmt.Sprintf(`CREATE FUNCTION public.qa_pause_after036() RETURNS event_trigger LANGUAGE plpgsql AS $$ BEGIN IF to_regclass('public.schema_migrations') IS NOT NULL THEN IF EXISTS(SELECT FROM public.schema_migrations WHERE id='036_capacity_controller') THEN PERFORM pg_advisory_lock(%d); PERFORM pg_advisory_unlock(%d); END IF; END IF; END $$; CREATE EVENT TRIGGER qa_pause_migration ON ddl_command_start EXECUTE FUNCTION public.qa_pause_after036()`, pauseKey, pauseKey)); err != nil {
		t.Fatal(err)
	}
	defer db.Pool.Exec(context.Background(), `DROP EVENT TRIGGER IF EXISTS qa_pause_migration`)
	one := singleConnectionDB(t, raw, "")
	done := make(chan error, 1)
	go func() { _, err := one.Migrate(ctx); done <- err }()
	var pid uint32
	var fence maintenance.Fence
	for {
		err = db.Pool.QueryRow(ctx, `SELECT a.pid FROM pg_stat_activity a JOIN pg_locks l ON l.pid=a.pid WHERE l.locktype='advisory' AND l.objid=$1 AND NOT l.granted`, pauseKey).Scan(&pid)
		if err == nil {
			break
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			t.Fatal("migration did not reach post036 pause", err)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(10 * time.Millisecond):
		}
	}
	fence, err = maintenance.ReadFence(ctx, db.Pool)
	if err != nil || fence.Kind != "migration" || fence.Token != 1 {
		t.Fatalf("committed036 exposed an unfenced bootstrap: %+v %v", fence, err)
	}
	var stopped bool
	if err = db.Pool.QueryRow(ctx, `SELECT pg_terminate_backend($1)`, pid).Scan(&stopped); err != nil || !stopped {
		t.Fatal("terminate migrating session", stopped, err)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("terminated migration succeeded")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	// Remove the test hook before retries. The durable owner must survive loss
	// of its physical migration session and the absent038 helper upgrade.
	if _, err = db.Pool.Exec(ctx, `DROP EVENT TRIGGER qa_pause_migration`); err != nil {
		t.Fatal(err)
	}
	if _, err = blocker.Exec(ctx, `SELECT pg_advisory_unlock($1)`, pauseKey); err != nil {
		t.Fatal(err)
	}
	if _, err = one.Migrate(ctx); !errors.Is(err, maintenance.ErrBusy) {
		t.Fatalf("post-crash bootstrap was adopted automatically: %v", err)
	}
	guard, err := maintenance.Lock(ctx, one.Pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = guard.Recover(ctx, fence, strings.Repeat("c", 64)); err != nil {
		t.Fatal(err)
	}
	guard.Close()
	if _, err = one.Migrate(ctx); err != nil {
		t.Fatalf("reviewed bootstrap recovery failed: %v", err)
	}
	var empty bool
	if err = db.Pool.QueryRow(ctx, `SELECT kind='' FROM public.platform_change_fence WHERE singleton`).Scan(&empty); err != nil || !empty {
		t.Fatal("completed recovered migration retained fence", empty, err)
	}
}

func TestMaintenanceActiveIntentRefusesAdmissionReleaseAndRecovery(t *testing.T) {
	db, raw := integrationDB(t)
	maintenanceRoles(t, db)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	operator := singleConnectionDB(t, raw, "aggro_operator")
	if _, err := db.Pool.Exec(ctx, `INSERT INTO capacity_decisions(decision_id,target_hash,network,observed_at,decision) VALUES(repeat('1',64),repeat('2',64),'mainnet',clock_timestamp(),'{}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO capacity_intents(intent_id,decision_id,target_hash,status,intent) VALUES(repeat('3',32),repeat('1',64),repeat('2',64),'ambiguous','{}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := maintenance.BeginOperation(ctx, operator.Pool, "repair", "qa-intent-blocked"); !errors.Is(err, maintenance.ErrBusy) {
		t.Fatal("ambiguous intent allowed maintenance", err)
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE capacity_intents SET status='cancelled'`); err != nil {
		t.Fatal(err)
	}
	operation, err := maintenance.BeginOperation(ctx, operator.Pool, "repair", "qa-intent-blocked")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Pool.Exec(ctx, `UPDATE capacity_intents SET status='prepared'`); err != nil {
		t.Fatal(err)
	}
	if err = operation.Release(ctx); !errors.Is(err, maintenance.ErrBusy) {
		t.Fatal("release ignored unresolved intent", err)
	}
	guard, err := maintenance.Lock(ctx, operator.Pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = guard.Recover(ctx, operation.Fence, strings.Repeat("e", 64)); !errors.Is(err, maintenance.ErrBusy) {
		t.Fatal("recovery ignored unresolved intent", err)
	}
	guard.Close()
	if _, err = db.Pool.Exec(ctx, `UPDATE capacity_intents SET status='cancelled'`); err != nil {
		t.Fatal(err)
	}
	if err = operation.Release(ctx); err != nil {
		t.Fatal(err)
	}
}
