package main

import (
	"context"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/baseline"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// An older dump restores into an EMPTY target: the temporary console group is
// created through the owner-only pool (no baseline identity exists yet), the dump
// is restored, then the identity-verifying pool runs the retirement.
// Runs only in the serialized (-p 1) suite: it commits cluster-wide console roles.
func TestEmptyTargetRestoreOfOlderDumpThenRetirement(t *testing.T) {
	raw, bin := os.Getenv("TEST_DATABASE_URL"), os.Getenv("BACKUP_TEST_CLIENT_BIN")
	if raw == "" || !filepath.IsAbs(bin) {
		t.Skip("PG18 integration fixture or client tools absent")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	admin, err := pgx.Connect(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	cleanup := func(c context.Context) {
		for _, db := range []string{"aggro_cmd_restore_old_source", "aggro_cmd_restore_empty_target"} {
			admin.Exec(c, "DROP DATABASE IF EXISTS "+db+" WITH (FORCE)")
		}
		for _, role := range []string{"aggro_render_console_login", "aggro_render_console"} {
			admin.Exec(c, "DROP OWNED BY "+role)
			admin.Exec(c, "DROP ROLE IF EXISTS "+role)
		}
	}
	cleanup(ctx)
	t.Cleanup(func() { cleanup(context.Background()) })
	for _, db := range []string{"aggro_cmd_restore_old_source", "aggro_cmd_restore_empty_target"} {
		if _, err = admin.Exec(ctx, "CREATE DATABASE "+db); err != nil {
			t.Fatal(err)
		}
	}
	base, _ := url.Parse(raw)
	withPath := func(db string) string { u := *base; u.Path = "/" + db; return u.String() }
	// A pre-retirement database (base and recovery) and its dump.
	source, err := pgx.Connect(ctx, withPath("aggro_cmd_restore_old_source"))
	if err != nil {
		t.Fatal(err)
	}
	if err = baseline.ProvisionGroups(ctx, source); err != nil {
		t.Fatal(err)
	}
	if _, err = baseline.Apply(ctx, source); err != nil {
		t.Fatal(err)
	}
	if _, err = baseline.ApplyProviderRecoveryUpgrade(ctx, source); err != nil {
		t.Fatal(err)
	}
	source.Close(ctx)
	env := []string{"PGHOST=127.0.0.1", "PGPORT=" + base.Port(), "PGUSER=" + base.User.Username(), "PGSSLMODE=disable", "PGGSSENCMODE=disable", "PGPASSFILE=/dev/null"}
	// CI clusters use password auth; never fall back to a password file.
	if password, ok := base.User.Password(); ok {
		env = append(env, "PGPASSWORD="+password)
	}
	run := func(name string, args ...string) {
		t.Helper()
		cmd := exec.Command(filepath.Join(bin, name), args...)
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(name, err, string(out))
		}
	}
	dump := filepath.Join(t.TempDir(), "old.dump")
	run("pg_dump", "--format=custom", "--no-owner", "--file="+dump, "--dbname=aggro_cmd_restore_old_source")
	// The source holds console grants; drop it so the role can later be dropped.
	if _, err = admin.Exec(ctx, "DROP DATABASE aggro_cmd_restore_old_source WITH (FORCE)"); err != nil {
		t.Fatal(err)
	}
	// The restore target is a different cluster in practice: no console group yet.
	if _, err = admin.Exec(ctx, "DROP ROLE aggro_render_console"); err != nil {
		t.Fatal(err)
	}

	pool := func(identity bool) (*store.DB, error) {
		pc, err := pgxpool.ParseConfig(withPath("aggro_cmd_restore_empty_target"))
		if err != nil {
			t.Fatal(err)
		}
		pc.MaxConns = 1
		return store.StartOwnerPool(ctx, config.Config{}, pc, identity)
	}
	// The identity-verifying owner pool cannot open on an empty target.
	if db, err := pool(true); err == nil {
		db.Close()
		t.Fatal("identity-verifying pool opened on an empty target")
	}
	db, err := pool(false)
	if err != nil {
		t.Fatal("owner-only pool refused an empty target", err)
	}
	conn, err := db.Pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if created, err := baseline.ProvisionRetiredConsoleGroup(ctx, conn.Conn()); err != nil || !created {
		t.Fatal(created, err)
	}
	conn.Release()
	db.Close()
	run("pg_restore", "--exit-on-error", "--no-owner", "--dbname=aggro_cmd_restore_empty_target", dump)

	db, err = pool(true)
	if err != nil {
		t.Fatal("identity pool refused the restored target", err)
	}
	defer db.Close()
	conn, err = db.Pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if applied, err := baseline.ApplyConsoleRetirement(ctx, conn.Conn(), true); err != nil || !applied {
		t.Fatal("retire restored dump", applied, err)
	}
	var refusal *baseline.Refusal
	if _, err = baseline.ProvisionRetiredConsoleGroup(ctx, conn.Conn()); !errors.As(err, &refusal) || refusal.Code != "already-retired" {
		t.Fatal("retired database regained the console group", err)
	}
	if err = baseline.VerifyForwardUpgrade(ctx, conn.Conn()); err != nil {
		t.Fatal(err)
	}
}
