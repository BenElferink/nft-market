package admin

import (
	"context"
	"errors"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/internal/testdb"
	"github.com/jackc/pgx/v5/pgconn"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func adminIntegrationDB(t *testing.T) *store.DB { t.Helper(); return &store.DB{Pool: testdb.Open(t)} }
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
	for _, role := range []string{"aggro_render_console"} {
		if _, e = conn.Exec(ctx, "SET ROLE "+role); e != nil {
			t.Fatal(e)
		}
		for _, query := range []string{`UPDATE operations.indexer_jobs SET attempts=0`, `DELETE FROM catalogue.collections`, `SELECT * FROM authorizer.fee_authorizations`, `UPDATE operations.database_identity SET sha256='forged'`} {
			_, denied := conn.Exec(ctx, query)
			var pg *pgconn.PgError
			if !errors.As(denied, &pg) || pg.Code != "42501" {
				t.Fatalf("%s query not denied: %s %v", role, query, denied)
			}
		}
		if role == "aggro_render_broker" {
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
