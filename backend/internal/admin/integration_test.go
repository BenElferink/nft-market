package admin

import (
	"context"
	"errors"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5/pgconn"
	"net"
	"net/url"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func adminIntegrationDB(t *testing.T) *store.DB {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL absent; PostgreSQL integration not run")
	}
	u, e := url.Parse(raw)
	if e != nil || !config.Loopback(u.Hostname()) || u.Path != "/aggro_go_ci" || u.RawQuery != "" {
		t.Fatal("console integration requires unmodified loopback aggro_go_ci")
	}
	ctx := context.Background()
	db, e := store.Open(ctx, config.Config{DatabaseURL: raw})
	if e != nil {
		t.Fatal(e)
	}
	conn, e := db.Pool.Acquire(ctx)
	if e != nil {
		db.Close()
		t.Fatal(e)
	}
	for {
		var locked bool
		if e = conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(714903518)`).Scan(&locked); e != nil {
			t.Fatal(e)
		}
		if locked {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Cleanup(func() { conn.Exec(ctx, `SELECT pg_advisory_unlock(714903518)`); conn.Release(); db.Close() })
	host, _, e := net.SplitHostPort(conn.Conn().PgConn().Conn().RemoteAddr().String())
	if e != nil || !config.Loopback(host) {
		t.Fatal("unsafe database peer")
	}
	var name string
	if e = conn.QueryRow(ctx, `SELECT current_database()`).Scan(&name); e != nil || name != "aggro_go_ci" {
		t.Fatal("unsafe database")
	}
	if _, e = conn.Exec(ctx, `DROP SCHEMA IF EXISTS console_auth CASCADE;DROP SCHEMA IF EXISTS console_observe CASCADE;DROP SCHEMA public CASCADE;CREATE SCHEMA public`); e != nil {
		t.Fatal(e)
	}
	for _, role := range []string{"aggro_console_web", "aggro_console_collector"} {
		if _, e = conn.Exec(ctx, `DO $$ BEGIN IF NOT EXISTS(SELECT FROM pg_roles WHERE rolname='`+role+`')THEN CREATE ROLE `+role+` NOSUPERUSER NOCREATEDB NOCREATEROLE;END IF;END $$`); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = db.Migrate(ctx); e != nil {
		t.Fatal(e)
	}
	bindDiagnosticTestFunctions(t, db)
	return db
}
func TestSharedSQLAdmissionAndRevocation(t *testing.T) {
	db := adminIntegrationDB(t)
	s := SQLSessions{db}
	ctx := context.Background()
	now := time.Now().UTC()
	var accepted atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, e := s.Reserve(ctx, digest("same-client"), now)
			if e != nil {
				t.Error(e)
			}
			if ok {
				accepted.Add(1)
			}
		}()
	}
	wg.Wait()
	if accepted.Load() != 8 {
		t.Fatalf("admission=%d expected8", accepted.Load())
	}
	if ok, e := s.Reserve(ctx, digest("same-client"), now.Add(15*time.Minute)); e != nil || !ok {
		t.Fatal("window did not reopen", e)
	}
	token, version := digest("token"), digest("version")
	if e := s.Create(ctx, token, version, now.Add(time.Hour)); e != nil {
		t.Fatal(e)
	}
	if _, ok, e := s.Find(ctx, token, version, now); e != nil || !ok {
		t.Fatal("session missing", e)
	}
	if _, ok, _ := s.Find(ctx, token, digest("new-version"), now); ok {
		t.Fatal("old credential session accepted")
	}
	if e := s.Delete(ctx, token); e != nil {
		t.Fatal(e)
	}
	if _, ok, _ := s.Find(ctx, token, version, now); ok {
		t.Fatal("revoked session accepted")
	}
}
func TestConsoleRoleDenials(t *testing.T) {
	db := adminIntegrationDB(t)
	ctx := context.Background()
	conn, e := db.Pool.Acquire(ctx)
	if e != nil {
		t.Fatal(e)
	}
	defer conn.Release()
	for _, role := range []string{"aggro_console_web", "aggro_console_collector"} {
		if _, e = conn.Exec(ctx, "SET ROLE "+role); e != nil {
			t.Fatal(e)
		}
		for _, query := range []string{`UPDATE public.indexer_jobs SET attempts=0`, `DELETE FROM public.collections`, `SELECT * FROM public.fee_authorizations`, `UPDATE public.schema_migrations SET checksum='forged'`} {
			_, denied := conn.Exec(ctx, query)
			var pg *pgconn.PgError
			if !errors.As(denied, &pg) || pg.Code != "42501" {
				t.Fatalf("%s query not denied: %s %v", role, query, denied)
			}
		}
		if role == "aggro_console_collector" {
			_, denied := conn.Exec(ctx, `SELECT * FROM console_auth.sessions`)
			var pg *pgconn.PgError
			if !errors.As(denied, &pg) || pg.Code != "42501" {
				t.Fatal("collector can read sessions", denied)
			}
		} else {
			_, denied := conn.Exec(ctx, `INSERT INTO console_observe.snapshots(section,source,status,sampled_at,interval_seconds)VALUES('pipeline','x','ok',now(),15)`)
			var pg *pgconn.PgError
			if !errors.As(denied, &pg) || pg.Code != "42501" {
				t.Fatal("web can write observations", denied)
			}
		}
		if _, e = conn.Exec(ctx, "RESET ROLE"); e != nil {
			t.Fatal(e)
		}
	}
}
