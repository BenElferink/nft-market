// Package testdb constructs explicitly disposable PostgreSQL18 test databases.
// Production database constructors never accept a local or implicit bypass.
package testdb

import (
	"context"
	"net"
	"net/url"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/baseline"
	"github.com/jackc/pgx/v5/pgxpool"
)

const AdvisoryLock int64 = 714903518

var databaseName = regexp.MustCompile(`^aggro_[a-z0-9_]+_ci$`)

func Open(t testing.TB) *pgxpool.Pool {
	t.Helper()
	return OpenNamed(t, "TEST_DATABASE_URL", "aggro_go_ci")
}

// OpenExisting connects a subprocess or replica to a fixture whose parent owns
// the shared lock. It validates the same disposable peer and baseline identity,
// and never resets schema or acquires another fixture lock.
func OpenExisting(t testing.TB) *pgxpool.Pool {
	t.Helper()
	return open(t, "TEST_DATABASE_URL", "aggro_go_ci", false)
}
func OpenNamed(t testing.TB, environment, name string) *pgxpool.Pool {
	t.Helper()
	return open(t, environment, name, true)
}
func open(t testing.TB, environment, name string, reset bool) *pgxpool.Pool {
	t.Helper()
	raw := os.Getenv(environment)
	if raw == "" {
		t.Skip(environment + " absent; disposable PostgreSQL18 integration not run")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "postgresql" && u.Scheme != "postgres") || u.Hostname() != "127.0.0.1" || !databaseName.MatchString(name) || u.Path != "/"+name || u.RawQuery != "" || u.Fragment != "" {
		t.Fatal("test database requires exact literal-loopback aggro_*_ci URL")
	}
	cfg, err := pgxpool.ParseConfig(raw)
	if err != nil {
		t.Fatal("invalid test database configuration")
	}
	cfg.MaxConns = 8
	cfg.MinConns = 0
	cfg.ConnConfig.TLSConfig = nil
	cfg.ConnConfig.Fallbacks = nil
	cfg.ConnConfig.ConnectTimeout = 5 * time.Second
	cfg.ConnConfig.RuntimeParams = map[string]string{"search_path": baseline.SearchPath, "application_name": "aggro:testdb"}
	cfg.ConnConfig.LookupFunc = func(context.Context, string) ([]string, error) { return []string{"127.0.0.1"}, nil }
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal("test pool unavailable")
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		pool.Close()
		t.Fatal("test database unavailable")
	}
	cleanup := func() {
		c, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if conn != nil {
			if reset {
				_, _ = conn.Exec(c, "SELECT pg_advisory_unlock($1)", AdvisoryLock)
			}
			conn.Release()
		}
		pool.Close()
	}
	t.Cleanup(cleanup)
	host, _, err := net.SplitHostPort(conn.Conn().PgConn().Conn().RemoteAddr().String())
	if err != nil || host != "127.0.0.1" {
		t.Fatal("test database peer is not loopback")
	}
	var actual string
	var version int
	if err = conn.QueryRow(ctx, "SELECT current_database(),current_setting('server_version_num')::integer").Scan(&actual, &version); err != nil || actual != name || version < 180000 || version >= 190000 {
		t.Fatal("test database requires exact disposable identity and PostgreSQL18")
	}
	if !reset {
		if err = baseline.VerifyIdentity(ctx, conn.Conn()); err != nil {
			t.Fatal(err)
		}
		conn.Release()
		conn = nil
		return pool
	}
	for {
		var locked bool
		if err = conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", AdvisoryLock).Scan(&locked); err != nil {
			t.Fatal(err)
		}
		if locked {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("test fixture lock timed out")
		case <-time.After(25 * time.Millisecond):
		}
	}
	if _, err = conn.Exec(ctx, `DROP EXTENSION IF EXISTS pg_trgm CASCADE; DROP SCHEMA IF EXISTS catalogue,application,operations,authorizer,console_auth,console_observe CASCADE; DROP SCHEMA public CASCADE; CREATE SCHEMA public`); err != nil {
		t.Fatal(err)
	}
	if err = baseline.ProvisionGroups(ctx, conn.Conn()); err != nil {
		t.Fatal(err)
	}
	if _, err = baseline.Apply(ctx, conn.Conn()); err != nil {
		t.Fatal(err)
	}
	if _, err := baseline.ApplyProviderRecoveryUpgrade(ctx, conn.Conn()); err != nil {
		t.Fatal(err)
	}
	return pool
}
