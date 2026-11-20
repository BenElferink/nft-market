package baseline_test

import (
	"context"
	"errors"
	"github.com/benelferink/nft-market/backend/baseline"
	"net"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func fixture(t *testing.T) *pgx.Conn {
	t.Helper()
	raw := os.Getenv("BASELINE_TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("BASELINE_TEST_DATABASE_URL absent; PostgreSQL18 integration not run")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() != "127.0.0.1" || u.Path != "/aggro_baseline_ci" || u.RawQuery != "" {
		t.Fatal("baseline tests require exact loopback aggro_baseline_ci URL without query overrides")
	}
	ctx := context.Background()
	c, err := pgx.Connect(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close(context.Background()) })
	host, _, err := net.SplitHostPort(c.PgConn().Conn().RemoteAddr().String())
	if err != nil || host != "127.0.0.1" {
		t.Fatal("unexpected database peer")
	}
	var v int
	if err = c.QueryRow(ctx, "SELECT current_setting('server_version_num')::int").Scan(&v); err != nil || v < 180000 || v >= 190000 {
		t.Fatalf("PostgreSQL18 required: %d %v", v, err)
	}
	if _, err = c.Exec(ctx, `DROP EXTENSION IF EXISTS pg_trgm CASCADE; DROP SCHEMA IF EXISTS catalogue,application,operations,authorizer,console_auth,console_observe CASCADE; DROP SCHEMA public CASCADE; CREATE SCHEMA public`); err != nil {
		t.Fatal(err)
	}
	// Console roles are cluster-wide. A leftover one, with grants in this database,
	// would make a retirement or Install in another database refuse.
	dropConsoleRoles := func(ctx context.Context) {
		c.Exec(ctx, `DROP SCHEMA IF EXISTS console_auth,console_observe CASCADE; DROP SCHEMA IF EXISTS operations CASCADE`)
		for _, role := range []string{"aggro_render_console_login", "aggro_render_console"} {
			c.Exec(ctx, "DROP OWNED BY "+role) // test-only superuser cleanup of leftover grants
			c.Exec(ctx, "DROP ROLE IF EXISTS "+role)
		}
	}
	dropConsoleRoles(ctx)
	t.Cleanup(func() { dropConsoleRoles(context.Background()) })
	if err = baseline.ProvisionGroups(ctx, c); err != nil {
		t.Fatal(err)
	}
	return c
}

func exec(t *testing.T, c *pgx.Conn, sql string, args ...any) {
	t.Helper()
	if _, err := c.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}
func expectDenied(t *testing.T, c *pgx.Conn, sql string) {
	t.Helper()
	_, err := c.Exec(context.Background(), sql)
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "42501" {
		t.Fatalf("wanted insufficient privilege, got %v", err)
	}
}

// apply installs the current contract (base, recovery and console retirement).
func apply(t *testing.T, c *pgx.Conn) {
	t.Helper()
	installed, err := baseline.Install(context.Background(), c)
	if err != nil || !installed {
		t.Fatalf("baseline install: %v %v", installed, err)
	}
}

// applyPre installs the base and recovery only: the state of a live database
// before the console retirement upgrade. It leaves the console group committed.
func applyPre(t *testing.T, c *pgx.Conn) {
	t.Helper()
	installed, err := baseline.Apply(context.Background(), c)
	if err != nil || !installed {
		t.Fatalf("baseline install: %v %v", installed, err)
	}
	if _, err := baseline.ApplyProviderRecoveryUpgrade(context.Background(), c); err != nil {
		t.Fatal(err)
	}
}

func TestPostgreSQL18FreshIdentityAndReset(t *testing.T) {
	c := fixture(t)
	apply(t, c)
	installed, err := baseline.Apply(context.Background(), c)
	if err != nil || installed {
		t.Fatalf("idempotent apply: %v %v", installed, err)
	}
	var identity string
	var count int
	if err = c.QueryRow(context.Background(), "SELECT identity FROM operations.database_identity").Scan(&identity); err != nil || identity != baseline.Identity {
		t.Fatal(identity, err)
	}
	for _, table := range []string{"catalogue.assets", "catalogue.chain_history_outputs", "operations.chain_history_cursor", "operations.indexer_jobs", "operations.durable_schedules", "application.loyalty_credits", "application.loyalty_programs", "authorizer.fee_authorizations", "authorizer.loyalty_sessions"} {
		if err = c.QueryRow(context.Background(), "SELECT count(*) FROM "+table).Scan(&count); err != nil || count != 0 {
			t.Fatalf("reset table %s: %d %v", table, count, err)
		}
	}
	exec(t, c, "UPDATE operations.database_identity SET sha256=repeat('a',64)")
	if _, err = baseline.Apply(context.Background(), c); err == nil {
		t.Fatal("changed baseline identity accepted")
	}
}

func TestPostgreSQL18RefusesLegacyAndUnownedSchemas(t *testing.T) {
	for _, setup := range []string{"CREATE TABLE public.schema_migrations(id text)", "CREATE TABLE public.assets(id text)", "CREATE SCHEMA unrelated"} {
		t.Run(setup, func(t *testing.T) {
			c := fixture(t)
			exec(t, c, setup)
			t.Cleanup(func() { c.Exec(context.Background(), "DROP SCHEMA IF EXISTS unrelated CASCADE") })
			if _, err := baseline.Apply(context.Background(), c); err == nil || !strings.Contains(err.Error(), "populated or legacy") {
				t.Fatalf("legacy acceptance: %v", err)
			}
			var exists bool
			if err := c.QueryRow(context.Background(), "SELECT to_regnamespace('operations') IS NOT NULL").Scan(&exists); err != nil || exists {
				t.Fatal("partial baseline left behind", err)
			}
		})
	}
}

func TestPostgreSQL18CapabilityIsolation(t *testing.T) {
	c := fixture(t)
	apply(t, c)
	for _, role := range baseline.Groups {
		t.Run(role, func(t *testing.T) {
			exec(t, c, "SET ROLE "+role)
			defer exec(t, c, "RESET ROLE")
			expectDenied(t, c, "CREATE TABLE public.injected(id int)")
			expectDenied(t, c, "CREATE TABLE catalogue.injected(id int)")
			if role != "aggro_render_broker" {
				expectDenied(t, c, "UPDATE operations.indexer_jobs SET claim_token=100")
			}
			expectDenied(t, c, "UPDATE operations.database_identity SET identity='aggro-render-v1'")
			expectDenied(t, c, "SELECT operations.operator_queue_kick('chain')")
			expectDenied(t, c, "UPDATE application.loyalty_programs SET enabled=true")
			if role != "aggro_render_authorizer" && role != "aggro_render_backup" {
				expectDenied(t, c, "SELECT wallet_cbor FROM authorizer.fee_authorizations")
			}
			if role == "aggro_render_backup" {
				expectDenied(t, c, "INSERT INTO operations.indexer_jobs(queue,payload) VALUES('chain','{}')")
			}
			if role == "aggro_render_broker" {
				expectDenied(t, c, "INSERT INTO operations.backup_runs(bucket,object_key,database_identity) VALUES('bucket','test','aggro-render-v1')")
				expectDenied(t, c, "DELETE FROM operations.evidence_archive_restore_proofs")
			}
		})
	}
	exec(t, c, "SET ROLE aggro_render_api")
	exec(t, c, "SELECT * FROM catalogue.assets LIMIT 1")
	exec(t, c, "SELECT application.suspend_loyalty_program('mainnet')")
	exec(t, c, "RESET ROLE")
	var remains bool
	if err := c.QueryRow(context.Background(), `SELECT to_regnamespace('console_auth') IS NOT NULL OR to_regnamespace('console_observe') IS NOT NULL OR EXISTS(SELECT FROM pg_roles WHERE rolname LIKE 'aggro_render_console%')`).Scan(&remains); err != nil || remains {
		t.Fatal("console schema or role survives a current install", err)
	}
	if _, err := c.Exec(context.Background(), "SET ROLE aggro_render_console"); err == nil {
		t.Fatal("retired console role usable")
	}
}

func TestPostgreSQL18HistoryUnknownFeeAndBytes(t *testing.T) {
	c := fixture(t)
	apply(t, c)
	exec(t, c, `INSERT INTO catalogue.chain_history_transactions(transaction_id,slot,outputs) VALUES('unknown',1,'[]'),('known-empty',2,'[]')`)
	exec(t, c, `UPDATE catalogue.chain_history_transactions SET spending_inputs='[]',transaction_mint='{}',transaction_fee='18446744073709551615' WHERE transaction_id='known-empty'`)
	var unknown, empty bool
	if err := c.QueryRow(context.Background(), `SELECT (SELECT spending_inputs IS NULL FROM catalogue.chain_history_transactions WHERE transaction_id='unknown'),(SELECT spending_inputs='[]' AND transaction_mint='{}' AND transaction_fee='18446744073709551615' FROM catalogue.chain_history_transactions WHERE transaction_id='known-empty')`).Scan(&unknown, &empty); err != nil || !unknown || !empty {
		t.Fatal("unknown/empty or fee precision lost", err)
	}
	for _, fee := range []string{"-1", "18446744073709551616", "1.2", "00"} {
		if _, err := c.Exec(context.Background(), "UPDATE catalogue.chain_history_transactions SET transaction_fee=$1 WHERE transaction_id='unknown'", fee); err == nil {
			t.Fatal("invalid exact fee accepted", fee)
		}
	}
	exec(t, c, "INSERT INTO catalogue.chain_history_datums(hash,cbor) VALUES(repeat('a',64),'1801')")
	var cbor string
	if err := c.QueryRow(context.Background(), "SELECT cbor FROM catalogue.chain_history_datums").Scan(&cbor); err != nil || cbor != "1801" {
		t.Fatal("original noncanonical CBOR changed", cbor, err)
	}
}

func TestPostgreSQL18ProviderAdmissionAndImmutableVersions(t *testing.T) {
	c := fixture(t)
	apply(t, c)
	exec(t, c, "SET ROLE aggro_render_broker")
	for i := 0; i < 6; i++ {
		var allowed bool
		var retry int
		err := c.QueryRow(context.Background(), "SELECT * FROM operations.provider_request_reserve('mainnet','kupo',repeat('a',64),$1::smallint,5)", int16(i%2)).Scan(&allowed, &retry)
		if err != nil || allowed != (i < 5) {
			t.Fatalf("admission %d: %v %v", i, allowed, err)
		}
	}
	exec(t, c, "RESET ROLE")
	exec(t, c, `INSERT INTO application.media(id,content_type,object_bucket,object_key,object_version_id,content_hash,size_bytes) VALUES('media','image/png','fixture-bucket','cardano/policy/logo','opaque.S3+version/1',repeat('a',64),12)`)
	var version string
	if err := c.QueryRow(context.Background(), "SELECT object_version_id FROM application.media WHERE id='media'").Scan(&version); err != nil || version != "opaque.S3+version/1" {
		t.Fatal(version, err)
	}
	for _, bad := range []string{"", "null"} {
		if _, err := c.Exec(context.Background(), "UPDATE application.media SET object_version_id=$1", bad); err == nil {
			t.Fatal("unversioned media accepted")
		}
	}
	if _, err := c.Exec(context.Background(), `INSERT INTO operations.backup_runs(state,bucket,object_key,database_identity) VALUES('complete','backup-bucket','dump','aggro-render-v1')`); err == nil {
		t.Fatal("unverified backup accepted")
	}
}

func TestPostgreSQL18RuntimeAdmissionAndTrustedPath(t *testing.T) {
	c := fixture(t)
	apply(t, c)
	if err := baseline.Verify(context.Background(), c, "aggro_render_api"); err == nil {
		t.Fatal("schema owner admitted as API")
	}
	password := "local_fixture_password_0123456789_ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	for _, group := range baseline.Groups {
		spec, _ := baseline.LoginForGroup(group)
		if err := baseline.ProvisionLogin(context.Background(), c, group, password); err != nil {
			t.Fatal(group, err)
		}
		if err := baseline.ProvisionLogin(context.Background(), c, group, password); err != nil {
			t.Fatal("safe repeated provisioning", err)
		}
		u, _ := url.Parse(os.Getenv("BASELINE_TEST_DATABASE_URL"))
		u.User = url.UserPassword(spec.Name, password)
		runtime, err := pgx.Connect(context.Background(), u.String())
		if err != nil {
			t.Fatal("runtime connection failed")
		}
		if err = baseline.Verify(context.Background(), runtime, group); err != nil {
			runtime.Close(context.Background())
			t.Fatal(group, err)
		}
		if group != "aggro_render_api" {
			if err := baseline.Verify(context.Background(), runtime, "aggro_render_api"); err == nil {
				t.Fatal("wrong workload admitted")
			}
		}
		expectDenied(t, runtime, "CREATE TEMP TABLE shadow(id int)")
		expectDenied(t, runtime, "SET ROLE "+group)
		if group == "aggro_render_api" {
			exec(t, c, "GRANT UPDATE(object_key) ON application.media TO aggro_render_api_login")
			if err := baseline.Verify(context.Background(), runtime, group); err == nil {
				t.Fatal("direct column privilege admitted")
			}
			if err := baseline.ProvisionLogin(context.Background(), c, group, password); err == nil {
				t.Fatal("direct column privilege repaired")
			}
			exec(t, c, "REVOKE UPDATE(object_key) ON application.media FROM aggro_render_api_login")
			var schema string
			if err = runtime.QueryRow(context.Background(), "SELECT n.nspname FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE c.oid='collections'::regclass").Scan(&schema); err != nil || schema != "catalogue" {
				t.Fatal("trusted domain path differs", schema, err)
			}
		}
		runtime.Close(context.Background())
	}
	exec(t, c, "SET ROLE aggro_render_api_login")
	if err := baseline.Verify(context.Background(), c, "aggro_render_api"); err == nil {
		t.Fatal("privileged session impersonating runtime admitted")
	}
	exec(t, c, "RESET ROLE")
	exec(t, c, "ALTER ROLE aggro_render_api_login CREATEDB")
	if err := baseline.ProvisionLogin(context.Background(), c, "aggro_render_api", password); err == nil {
		t.Fatal("unsafe login repaired")
	}
	exec(t, c, "ALTER ROLE aggro_render_api_login NOCREATEDB; GRANT aggro_render_authorizer TO aggro_render_api_login")
	if err := baseline.ProvisionLogin(context.Background(), c, "aggro_render_api", password); err == nil {
		t.Fatal("cross-workload membership accepted")
	}
	exec(t, c, "REVOKE aggro_render_authorizer FROM aggro_render_api_login")
}

func TestPostgreSQL18ConcurrentBaselineApply(t *testing.T) {
	c := fixture(t)
	other, err := pgx.Connect(context.Background(), os.Getenv("BASELINE_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close(context.Background())
	type result struct {
		installed bool
		err       error
	}
	results := make(chan result, 2)
	for _, conn := range []*pgx.Conn{c, other} {
		go func(conn *pgx.Conn) { ok, e := baseline.Apply(context.Background(), conn); results <- result{ok, e} }(conn)
	}
	count := 0
	for i := 0; i < 2; i++ {
		r := <-results
		if r.err != nil {
			t.Fatal(r.err)
		}
		if r.installed {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("expected one atomic installer, got %d", count)
	}
}

func TestPostgreSQL18NonSuperuserOwnerInstallsBaseline(t *testing.T) {
	c := fixture(t)
	exec(t, c, "DROP DATABASE IF EXISTS aggro_baseline_owned")
	exec(t, c, "DROP ROLE IF EXISTS aggro_baseline_owner")
	const password = "non_superuser_owner_fixture_0123456789_ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	// This is a public, synthetic fixture password, never a deployed credential.
	exec(t, c, "CREATE ROLE aggro_baseline_owner LOGIN NOSUPERUSER CREATEDB CREATEROLE NOREPLICATION NOBYPASSRLS PASSWORD '"+password+"'")
	exec(t, c, "CREATE DATABASE aggro_baseline_owned OWNER aggro_baseline_owner")
	t.Cleanup(func() {
		c.Exec(context.Background(), "DROP DATABASE IF EXISTS aggro_baseline_owned WITH (FORCE)")
		c.Exec(context.Background(), "DROP ROLE IF EXISTS aggro_baseline_owner")
	})
	u, _ := url.Parse(os.Getenv("BASELINE_TEST_DATABASE_URL"))
	u.User = url.UserPassword("aggro_baseline_owner", password)
	u.Path = "/aggro_baseline_owned"
	owner, err := pgx.Connect(context.Background(), u.String())
	if err != nil {
		t.Fatal("non-superuser owner connection failed")
	}
	defer owner.Close(context.Background())
	var super bool
	if err = owner.QueryRow(context.Background(), "SELECT rolsuper FROM pg_roles WHERE rolname=current_user").Scan(&super); err != nil || super {
		t.Fatal("owner is not restricted", err)
	}
	if err = baseline.ProvisionGroups(context.Background(), owner); err != nil {
		t.Fatal(err)
	}
	apply(t, owner)
	var count int
	if err = owner.QueryRow(context.Background(), "SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='catalogue' AND c.relkind='r'").Scan(&count); err != nil || count < 10 {
		t.Fatal("non-superuser schema incomplete", count, err)
	}
}

func TestPostgreSQL18BootstrapPasswordFiles(t *testing.T) {
	c := fixture(t)
	password := "bootstrap_fixture_password_0123456789_ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	for _, name := range []string{"API", "BROKER", "AUTHORIZER", "BACKUP"} {
		file := t.TempDir() + "/password"
		if err := os.WriteFile(file, []byte(password+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("BASELINE_"+name+"_PASSWORD_FILE", file)
	}
	if err := baseline.BootstrapFromFiles(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if err := baseline.BootstrapFromFiles(context.Background(), c); err != nil {
		t.Fatal("safe bootstrap retry", err)
	}
	t.Setenv("BASELINE_CONSOLE_PASSWORD_FILE", "/not-read")
	if err := baseline.BootstrapFromFiles(context.Background(), c); err == nil {
		t.Fatal("retired console password file accepted")
	}
	t.Setenv("BASELINE_CONSOLE_PASSWORD_FILE", "")
	os.Unsetenv("BASELINE_CONSOLE_PASSWORD_FILE")
	t.Setenv("BASELINE_UNEXPECTED_PASSWORD_FILE", "/not-read")
	if err := baseline.BootstrapFromFiles(context.Background(), c); err == nil || strings.Contains(err.Error(), password) {
		t.Fatal("unexpected role accepted or password leaked")
	}
}
