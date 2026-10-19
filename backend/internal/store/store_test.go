package store

import (
	"context"
	"errors"
	"net"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/jackc/pgx/v5/pgconn"
)

const integrationLock = 714903518 // shared with queue integration tests

func integrationDB(t *testing.T) (*DB, string) {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL absent; PostgreSQL integration not run")
	}
	u, err := url.Parse(raw)
	if err != nil || !config.Loopback(u.Hostname()) || u.Path != "/aggro_go_ci" || u.RawQuery != "" {
		t.Fatal("integration tests require an unmodified loopback URL to aggro_go_ci")
	}
	ctx := context.Background()
	db, err := Open(ctx, config.Config{DatabaseURL: raw})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.Pool.Acquire(ctx)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	// Do not hold a PostgreSQL statement snapshot while waiting: that can
	// deadlock another fixture's CREATE INDEX CONCURRENTLY validation.
	for {
		var locked bool
		if err = conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", integrationLock).Scan(&locked); err != nil {
			conn.Release()
			db.Close()
			t.Fatal(err)
		}
		if locked {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Cleanup(func() { conn.Exec(ctx, "SELECT pg_advisory_unlock($1)", integrationLock); conn.Release(); db.Close() })
	// Check the actual dialed peer: Docker publishes a loopback port but PostgreSQL
	// reports its private container address from inet_server_addr().
	host, _, peerErr := net.SplitHostPort(conn.Conn().PgConn().Conn().RemoteAddr().String())
	if peerErr != nil || !config.Loopback(host) {
		t.Fatalf("unsafe integration peer %q: %v", host, peerErr)
	}
	var name string
	if err = conn.QueryRow(ctx, "SELECT current_database()").Scan(&name); err != nil || name != "aggro_go_ci" || !config.Loopback(host) {
		t.Fatalf("unsafe integration connection: database=%q host=%q error=%v", name, host, err)
	}
	if _, err = conn.Exec(ctx, "DROP SCHEMA IF EXISTS console_auth CASCADE; DROP SCHEMA IF EXISTS console_observe CASCADE; DROP SCHEMA public CASCADE; CREATE SCHEMA public"); err != nil {
		t.Fatal(err)
	}
	return db, raw
}

func TestDatabaseURLRejectsTLSAndHostOverrides(t *testing.T) {
	for _, query := range []string{"host=remote.example", "hostaddr=192.0.2.1", "options=-c%20statement_timeout%3D0", "sslmode=disable", "sslrootcert=/tmp/ca", "ssl=no-verify"} {
		t.Run(query, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			db, err := Open(ctx, config.Config{DatabaseURL: "postgresql://qa@localhost/qa?" + query})
			if db != nil {
				db.Close()
				t.Fatal("URL override accepted")
			}
			// pgx may reject a missing certificate before the explicit override
			// check. Both paths must fail configuration before network I/O.
			if err == nil || (!strings.Contains(err.Error(), "may not override") && !strings.Contains(err.Error(), "invalid database configuration")) {
				t.Fatalf("override was not rejected before connecting: %v", err)
			}
		})
	}
}

func TestRemoteDatabaseRequiresVerifiedTLS(t *testing.T) {
	db, err := Open(context.Background(), config.Config{DatabaseURL: "postgresql://qa@postgres.internal/qa"})
	if db != nil {
		db.Close()
		t.Fatal("remote connection accepted without TLS identity")
	}
	if err == nil || !strings.Contains(err.Error(), "CA file and DNS identity") {
		t.Fatalf("expected verified TLS precondition, got %v", err)
	}
}

func TestConcurrentFreshMigrationsAndReplay(t *testing.T) {
	db, _ := integrationDB(t)
	ctx := context.Background()
	type result struct {
		applied []string
		err     error
	}
	results := make(chan result, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); applied, err := db.Migrate(ctx); results <- result{applied, err} }()
	}
	wg.Wait()
	close(results)
	counts := map[string]int{}
	for r := range results {
		if r.err != nil {
			t.Fatal(r.err)
		}
		for _, id := range r.applied {
			counts[id]++
		}
	}
	if counts["001_init"] != 1 || counts["002_queue_recovery"] != 1 || counts["003_search"] != 1 || counts["004_market_volume"] != 1 || counts["005_ogmios_history"] != 1 || counts["006_history_metadata"] != 1 || counts["007_loyalty"] != 1 || counts["008_holder_benefits"] != 1 || counts["009_authorizer_recovery"] != 1 || counts["010_indexer_loyalty_suspension"] != 1 || counts["012_datum_repair"] != 1 || counts["013_blockfrost_budget"] != 1 || counts["014_console_auth"] != 1 || counts["015_console_observations"] != 1 || counts["016_console_pipeline"] != 1 || counts["017_console_diagnostics"] != 1 || counts["018_console_pipeline_summary"] != 1 || counts["019_console_hierarchy_indexes"] != 1 || len(counts) != 18 {
		t.Fatalf("concurrent migrations must each apply once: %v", counts)
	}
	if applied, err := db.Migrate(ctx); err != nil || len(applied) != 0 {
		t.Fatalf("replay applied=%v error=%v", applied, err)
	}
	var valid bool
	if err := db.Pool.QueryRow(ctx, "SELECT bool_and(indisvalid) FROM pg_index WHERE indexrelid IN ('offers_best_amount'::regclass,'offers_created_slot'::regclass)").Scan(&valid); err != nil || !valid {
		t.Fatalf("concurrent indexes invalid: %v %v", valid, err)
	}
}

func TestMigrationRejectsChangedAppliedChecksum(t *testing.T) {
	db, _ := integrationDB(t)
	ctx := context.Background()
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, "UPDATE schema_migrations SET checksum='tampered' WHERE id='001_init'"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(ctx); err == nil || !strings.Contains(err.Error(), "has changed") {
		t.Fatalf("changed applied baseline accepted: %v", err)
	}
}

func TestMigrationRejectsLegacyDatabaseWithoutAdoptingIt(t *testing.T) {
	db, _ := integrationDB(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, "CREATE TABLE schema_migrations(id text PRIMARY KEY,applied_at timestamptz NOT NULL DEFAULT now()); INSERT INTO schema_migrations(id) VALUES('001_init')"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Migrate(ctx); err == nil || !strings.Contains(err.Error(), "legacy database") {
		t.Fatalf("legacy migration history adopted: %v", err)
	}
	var untouched bool
	if err := db.Pool.QueryRow(ctx, "SELECT to_regclass('public.collections') IS NULL AND NOT EXISTS(SELECT FROM information_schema.columns WHERE table_schema='public' AND table_name='schema_migrations' AND column_name='checksum')").Scan(&untouched); err != nil || !untouched {
		t.Fatalf("legacy database modified: %v %v", untouched, err)
	}
}

func TestMigrationWorksAsSchemaOwnerAndServicesCannotAlterHistory(t *testing.T) {
	admin, raw := integrationDB(t)
	ctx := context.Background()
	created := []string{}
	t.Cleanup(func() {
		admin.Pool.Exec(ctx, "REVOKE CREATE ON DATABASE aggro_go_ci FROM aggro_qa_schema_owner")
		if _, err := admin.Pool.Exec(ctx, "DROP SCHEMA IF EXISTS console_auth CASCADE; DROP SCHEMA IF EXISTS console_observe CASCADE; DROP SCHEMA public CASCADE; CREATE SCHEMA public"); err != nil {
			t.Error(err)
			return
		}
		for i := len(created) - 1; i >= 0; i-- {
			if _, err := admin.Pool.Exec(ctx, "DROP ROLE "+created[i]); err != nil {
				t.Error(err)
			}
		}
	})
	for _, name := range []string{"aggro_api", "aggro_indexer", "aggro_authorizer", "aggro_qa_schema_owner"} {
		var exists bool
		if err := admin.Pool.QueryRow(ctx, "SELECT EXISTS(SELECT FROM pg_roles WHERE rolname=$1)", name).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if !exists {
			if _, err := admin.Pool.Exec(ctx, "CREATE ROLE "+name+" LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD 'qa-owner-only'"); err != nil {
				t.Fatal(err)
			}
			created = append(created, name)
		}
	}
	if _, err := admin.Pool.Exec(ctx, "ALTER SCHEMA public OWNER TO aggro_qa_schema_owner"); err != nil {
		t.Fatal(err)
	}
	// Production's migrator owns its database. CREATE is required by trusted
	// extensions; API/indexer roles receive neither this grant nor superuser.
	if _, err := admin.Pool.Exec(ctx, "GRANT CREATE ON DATABASE aggro_go_ci TO aggro_qa_schema_owner"); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(raw)
	u.User = url.UserPassword("aggro_qa_schema_owner", "qa-owner-only")
	owner, err := Open(ctx, config.Config{DatabaseURL: u.String()})
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	var superuser, createrole bool
	if err = owner.Pool.QueryRow(ctx, "SELECT rolsuper,rolcreaterole FROM pg_roles WHERE rolname=current_user").Scan(&superuser, &createrole); err != nil || superuser || createrole {
		t.Fatalf("migration role is privileged: superuser=%v createrole=%v error=%v", superuser, createrole, err)
	}
	if _, err = owner.Migrate(ctx); err != nil {
		t.Fatalf("non-superuser migration: %v", err)
	}
	for _, service := range []string{"aggro_api", "aggro_indexer"} {
		var canRead, canWriteHistory, canWriteData bool
		if err = admin.Pool.QueryRow(ctx, "SELECT has_table_privilege($1,'public.collections','SELECT'),has_table_privilege($1,'public.schema_migrations','UPDATE'),has_table_privilege($1,'public.media','INSERT')", service).Scan(&canRead, &canWriteHistory, &canWriteData); err != nil || !canRead || canWriteHistory || canWriteData != (service == "aggro_api") {
			t.Fatalf("%s role boundary: read=%v history=%v media=%v error=%v", service, canRead, canWriteHistory, canWriteData, err)
		}
	}
	for _, role := range []string{"aggro_api", "aggro_indexer", "aggro_authorizer"} {
		var read, insert, update, remove, probe bool
		err = admin.Pool.QueryRow(ctx, `SELECT has_table_privilege($1,'blockfrost_budget','SELECT'),has_table_privilege($1,'blockfrost_budget','INSERT'),has_table_privilege($1,'blockfrost_budget','UPDATE'),has_table_privilege($1,'blockfrost_budget','DELETE'),has_table_privilege($1,'datum_lookup_state','UPDATE')`, role).Scan(&read, &insert, &update, &remove, &probe)
		allowed := true
		if err != nil || read != allowed || insert != allowed || update != allowed || remove || probe != (role == "aggro_indexer") {
			t.Fatalf("provider role boundary %s: %v/%v/%v/%v/%v %v", role, read, insert, update, remove, probe, err)
		}
	}
	var indexerRateAccess bool
	if err = admin.Pool.QueryRow(ctx, "SELECT has_table_privilege('aggro_indexer','public.request_rate_limits','INSERT')").Scan(&indexerRateAccess); err != nil || indexerRateAccess {
		t.Fatalf("indexer gained public limiter permissions: %v %v", indexerRateAccess, err)
	}
	// Prove PostgreSQL denies actual execution rather than relying only on grants.
	conn, err := admin.Pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err = conn.Exec(ctx, "SET ROLE aggro_indexer"); err != nil {
		t.Fatal(err)
	}
	_, denied := conn.Exec(ctx, "UPDATE schema_migrations SET checksum='forged'")
	if _, err = conn.Exec(ctx, "RESET ROLE"); err != nil {
		t.Fatal(err)
	}
	var pgErr *pgconn.PgError
	if !errors.As(denied, &pgErr) || pgErr.Code != "42501" {
		t.Fatalf("indexer can alter migration history: %v", denied)
	}
}
