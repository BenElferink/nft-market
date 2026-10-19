package admin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// This is the same explicit privileged binding required by the operator. It is
// deliberately absent from ordinary migrations and runtime collector startup.
func bindDiagnosticTestFunctions(t *testing.T, db *store.DB) {
	t.Helper()
	sql, err := os.ReadFile("../../../deploy/gke/console-diagnostics.sql")
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Pool.Exec(context.Background(), string(sql))
	if err != nil {
		t.Fatal(err)
	}
}

func diagnosticRoleDB(t *testing.T, db *store.DB, role string) *store.DB {
	t.Helper()
	pc := db.Pool.Config().Copy()
	pc.MaxConns = 1
	pc.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		if _, err := c.Exec(ctx, `SET track_io_timing=off;SET track_wal_io_timing=off`); err != nil {
			return err
		}
		_, err := c.Exec(ctx, "SET ROLE "+pgx.Identifier{role}.Sanitize())
		return err
	}
	pool, err := pgxpool.NewWithConfig(context.Background(), pc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return &store.DB{Pool: pool}
}
func diagnosticObject(t *testing.T, m map[string]any, key string) map[string]any {
	t.Helper()
	out, ok := m[key].(map[string]any)
	if !ok {
		t.Fatalf("missing object %s: %v", key, m)
	}
	return out
}
func diagnosticRows(t *testing.T, m map[string]any, key string) []any {
	t.Helper()
	out, ok := m[key].([]any)
	if !ok {
		t.Fatalf("missing array %s", key)
	}
	return out
}
func diagnosticDenied(t *testing.T, db *store.DB, query string) {
	t.Helper()
	_, err := db.Pool.Exec(context.Background(), query)
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "42501" {
		t.Fatalf("expected permission denial: %s: %v", query, err)
	}
}

func TestDiagnosticRoleIsolationAndSafePayload(t *testing.T) {
	db := adminIntegrationDB(t)
	bindDiagnosticTestFunctions(t, db)
	ctx := context.Background()
	collector := diagnosticRoleDB(t, db, "aggro_console_collector")
	web := diagnosticRoleDB(t, db, "aggro_console_web")
	diagnosticDenied(t, web, `SELECT console_observe.database_diagnostics()`)
	diagnosticDenied(t, web, `SELECT console_observe.database_activity()`)
	diagnosticDenied(t, collector, `SELECT * FROM console_auth.sessions`)
	diagnosticDenied(t, collector, `UPDATE public.indexer_jobs SET attempts=0`)
	diagnosticDenied(t, collector, `CREATE TABLE public.not_allowed(i integer)`)
	var statsMember bool
	if err := collector.Pool.QueryRow(ctx, `SELECT pg_has_role(current_user,'pg_read_all_stats','MEMBER')`).Scan(&statsMember); err != nil || statsMember {
		t.Fatal("runtime inherited full statistics", statsMember, err)
	}
	// Cross-schema lookalikes and a caller-selected path cannot intercept a fixed projection.
	if _, err := db.Pool.Exec(ctx, `CREATE SCHEMA diagnostic_evil;CREATE VIEW diagnostic_evil.pg_stat_activity AS SELECT 'RAW_QUERY_SECRET'::text AS query;GRANT USAGE ON SCHEMA diagnostic_evil TO aggro_console_collector;ALTER ROLE aggro_console_collector SET search_path=diagnostic_evil,public`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db.Pool.Exec(context.Background(), `ALTER ROLE aggro_console_collector RESET search_path;DROP SCHEMA IF EXISTS diagnostic_evil CASCADE`)
	})
	if _, err := collector.Pool.Exec(ctx, `SET search_path=diagnostic_evil,public`); err != nil {
		t.Fatal(err)
	}
	data, err := collectDatabase(ctx, collector)
	if err != nil {
		t.Fatal(err)
	}
	cap := diagnosticObject(t, data, "capabilities")
	if cap["status"] != "ok" {
		t.Fatal("privileged diagnostics unavailable", cap)
	}
	if cap["trackIoTiming"] != false || data["blocksReadMs"] != nil || data["blockWriteMs"] != nil {
		t.Fatal("disabled IO timing reported zero")
	}
	wal := diagnosticObject(t, diagnosticObject(t, data, "durability"), "wal")
	if cap["trackWalIoTiming"] != false || wal["writeMs"] != nil || wal["syncMs"] != nil {
		t.Fatal("disabled WAL timing reported zero")
	}
	if len(diagnosticRows(t, diagnosticObject(t, data, "storage"), "topRelations")) > 20 {
		t.Fatal("top relations unbounded")
	}
	activity, err := collectDatabaseActivity(ctx, collector)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal([]any{data, activity})
	for _, forbidden := range []string{`"query"`, `"queryText"`, `"client_addr"`, `"clientAddress"`, `"application_name"`, `RAW_QUERY_SECRET`, `"slot_name"`} {
		if strings.Contains(string(raw), forbidden) {
			t.Fatalf("sensitive field leaked: %s", forbidden)
		}
	}
	if _, err := collector.Pool.Exec(ctx, `BEGIN READ ONLY;SELECT console_observe.database_diagnostics();SELECT console_observe.database_activity();ROLLBACK`); err != nil {
		t.Fatal("diagnostics cannot run read-only", err)
	}
	// Only the fixed functions, not new schema objects or business tables, belong to the definer.
	var owner string
	var security bool
	var path []string
	if err := db.Pool.QueryRow(ctx, `SELECT r.rolname,p.prosecdef,p.proconfig FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace JOIN pg_roles r ON r.oid=p.proowner WHERE n.nspname='console_observe' AND p.proname='database_activity'`).Scan(&owner, &security, &path); err != nil || owner != "aggro_console_diagnostics" || !security || !strings.Contains(strings.Join(path, ","), "search_path=pg_catalog") {
		t.Fatal("unsafe function metadata", owner, security, path, err)
	}
	diag := diagnosticRoleDB(t, db, "aggro_console_diagnostics")
	diagnosticDenied(t, diag, `UPDATE public.collections SET title='not_allowed'`)
	diagnosticDenied(t, diag, `CREATE TABLE console_observe.not_allowed(i integer)`)
}

func TestDiagnosticUnboundFallback(t *testing.T) {
	db := adminIntegrationDB(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `ALTER FUNCTION console_observe.database_diagnostics() OWNER TO CURRENT_USER;ALTER FUNCTION console_observe.database_activity() OWNER TO CURRENT_USER`); err != nil {
		t.Fatal(err)
	}
	collector := diagnosticRoleDB(t, db, "aggro_console_collector")
	data, err := collectDatabase(ctx, collector)
	if err != nil {
		t.Fatal("basic fallback unavailable", err)
	}
	if diagnosticObject(t, data, "capabilities")["status"] != "unsupported" || data["logicalBytes"] == nil {
		t.Fatal("fallback hides capability gap", data)
	}
	if diagnosticObject(t, data, "durability")["wal"] != nil {
		t.Fatal("unsupported WAL presented as healthy")
	}
	if _, err = collectDatabaseActivity(ctx, collector); err == nil {
		t.Fatal("unbound activity owner accepted")
	}
	bindDiagnosticTestFunctions(t, db)
	if data, err = collectDatabase(ctx, collector); err != nil || diagnosticObject(t, data, "capabilities")["status"] != "ok" {
		t.Fatal("binding failed to restore diagnostics", err)
	}
}

func TestDiagnosticBoundedRelationsAndEmptyArrays(t *testing.T) {
	db := adminIntegrationDB(t)
	bindDiagnosticTestFunctions(t, db)
	ctx := context.Background()
	for i := 0; i < 110; i++ {
		if _, err := db.Pool.Exec(ctx, fmt.Sprintf(`CREATE TABLE public.diag_bound_%03d(i integer PRIMARY KEY)`, i)); err != nil {
			t.Fatal(err)
		}
	}
	collector := diagnosticRoleDB(t, db, "aggro_console_collector")
	data, err := collectDatabase(ctx, collector)
	if err != nil {
		t.Fatal(err)
	}
	web := diagnosticRoleDB(t, db, "aggro_console_web")
	var tablesCount, indexesCount int
	if err = web.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM console_observe.database_tables),(SELECT count(*) FROM console_observe.database_indexes)`).Scan(&tablesCount, &indexesCount); err != nil || tablesCount <= 100 || indexesCount <= 100 {
		t.Fatal("safe detail views are not pageable beyond sample cap", tablesCount, indexesCount, err)
	}
	storage := diagnosticObject(t, data, "storage")
	coverage := diagnosticObject(t, storage, "coverage")
	if len(diagnosticRows(t, storage, "tables")) != 100 || len(diagnosticRows(t, storage, "indexes")) != 100 || coverage["truncated"] != true {
		t.Fatal("relation cap missing", coverage)
	}
	// The two ranked cohorts stay visible even when >100 table totals dominate
	// a combined ranking. Both cohorts use deterministic size/key tie breaking.
	expected := map[string]bool{}
	for _, kind := range []string{"table", "index"} {
		section := "tables"
		if kind == "index" {
			section = "indexes"
		}
		for _, item := range diagnosticRows(t, storage, section)[:10] {
			row := item.(map[string]any)
			expected[kind+":"+row["key"].(string)] = true
		}
	}
	top := diagnosticRows(t, storage, "topRelations")
	if len(top) != 20 {
		t.Fatalf("expected ten tables plus ten indexes, got %d", len(top))
	}
	counts := map[string]int{}
	for i, item := range top {
		row := item.(map[string]any)
		kind := row["kind"].(string)
		key := row["key"].(string)
		if !expected[kind+":"+key] {
			t.Fatalf("unexpected ranked relation %s:%s", kind, key)
		}
		delete(expected, kind+":"+key)
		counts[kind]++
		if i > 0 {
			previous := top[i-1].(map[string]any)
			if previous["bytes"].(float64) < row["bytes"].(float64) || (previous["bytes"] == row["bytes"] && previous["key"].(string) > key) {
				t.Fatal("ranked relations lost deterministic size/key order")
			}
		}
	}
	if counts["table"] != 10 || counts["index"] != 10 || len(expected) != 0 {
		t.Fatal("ranked cohorts missing", counts, expected)
	}
	for _, key := range []string{"replication", "replicationSlots"} {
		if rows := diagnosticRows(t, diagnosticObject(t, data, "durability"), key); rows == nil {
			t.Fatal("null empty array", key)
		}
	}
	holder, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Rollback(ctx)
	names := make([]string, 110)
	for i := range names {
		names[i] = fmt.Sprintf("public.diag_bound_%03d", i)
	}
	if _, err = holder.Exec(ctx, "LOCK TABLE "+strings.Join(names, ",")+" IN ACCESS SHARE MODE"); err != nil {
		t.Fatal(err)
	}
	activity, err := collectDatabaseActivity(ctx, collector)
	if err != nil {
		t.Fatal(err)
	}
	if err = validateDatabaseDiagnostics(activity, true); err != nil {
		t.Fatal(err)
	}
	if len(diagnosticRows(t, activity, "locks")) != 100 || activity["truncated"] != true {
		t.Fatal("live lock cap missing", activity)
	}
}

func TestDiagnosticCrossSessionBlocking(t *testing.T) {
	db := adminIntegrationDB(t)
	bindDiagnosticTestFunctions(t, db)
	ctx := context.Background()
	_, err := db.Pool.Exec(ctx, `DO $$ BEGIN IF NOT EXISTS(SELECT FROM pg_roles WHERE rolname='console_diagnostic_actor')THEN CREATE ROLE console_diagnostic_actor LOGIN PASSWORD 'diagnostic_fixture_only' NOSUPERUSER NOCREATEDB NOCREATEROLE;END IF;END $$;
 CREATE TABLE public.diag_lock_fixture(i integer PRIMARY KEY,n integer);INSERT INTO public.diag_lock_fixture VALUES(1,0);GRANT USAGE ON SCHEMA public TO console_diagnostic_actor;GRANT SELECT,UPDATE ON public.diag_lock_fixture TO console_diagnostic_actor`)
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword("console_diagnostic_actor", "diagnostic_fixture_only")
	actors, err := store.Open(ctx, config.Config{DatabaseURL: u.String()})
	if err != nil {
		t.Fatal(err)
	}
	defer actors.Close()
	holder, err := actors.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Rollback(ctx)
	if _, err = holder.Exec(ctx, `UPDATE public.diag_lock_fixture SET n=n+1 WHERE i=1 /* RAW_QUERY_SECRET */`); err != nil {
		t.Fatal(err)
	}
	waitCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, e := actors.Pool.Exec(waitCtx, `UPDATE public.diag_lock_fixture SET n=n+1 WHERE i=1 /* RAW_QUERY_SECRET */`)
		done <- e
	}()
	collector := diagnosticRoleDB(t, db, "aggro_console_collector")
	var activity map[string]any
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		activity, err = collectDatabaseActivity(ctx, collector)
		if err != nil {
			t.Fatal(err)
		}
		if len(diagnosticRows(t, activity, "blockingEdges")) > 0 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	edges := diagnosticRows(t, activity, "blockingEdges")
	if len(edges) == 0 {
		t.Fatal("cross-session blocker invisible", activity)
	}
	edge := edges[0].(map[string]any)
	if edge["blockedBackendStart"] == nil || edge["blockerBackendStart"] == nil || edge["blockerKind"] != "backend" {
		t.Fatal("blocking identity incomplete", edge)
	}
	roleSeen := false
	for _, item := range diagnosticRows(t, activity, "sessions") {
		s := item.(map[string]any)
		if s["role"] == "console_diagnostic_actor" {
			roleSeen = true
			if s["backendStart"] == nil || s["key"] == nil {
				t.Fatal("session identity missing", s)
			}
		}
	}
	if !roleSeen {
		t.Fatal("other role's sessions hidden")
	}
	raw, _ := json.Marshal(activity)
	if strings.Contains(string(raw), "RAW_QUERY_SECRET") {
		t.Fatal("query leaked")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("blocked fixture did not cancel")
	}
}

func TestDiagnosticDisabledActivityCapability(t *testing.T) {
	db := adminIntegrationDB(t)
	bindDiagnosticTestFunctions(t, db)
	ctx := context.Background()
	conn, err := db.Pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err = conn.Exec(ctx, `SET track_activities=off;SET ROLE aggro_console_collector`); err != nil {
		t.Fatal(err)
	}
	defer conn.Exec(ctx, `RESET ROLE;SET track_activities=on`)
	var raw []byte
	if err = conn.QueryRow(ctx, `SELECT console_observe.database_activity()`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var data map[string]any
	if err = json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	cap := diagnosticObject(t, data, "capability")
	if cap["status"] != "partial" || cap["trackActivities"] != false || cap["reason"] == "" {
		t.Fatal("disabled activity lacks explicit capability", cap)
	}
	summary := diagnosticObject(t, data, "summary")
	for _, key := range []string{"active", "idle", "idleInTransaction"} {
		if summary[key] != nil {
			t.Fatal("disabled state counter reported zero", key, summary)
		}
	}
}

func TestDiagnosticOwnerMustBeNonLoginAndInheritStatistics(t *testing.T) {
	db := adminIntegrationDB(t)
	bindDiagnosticTestFunctions(t, db)
	ctx := context.Background()
	collector := diagnosticRoleDB(t, db, "aggro_console_collector")
	defer db.Pool.Exec(ctx, `ALTER ROLE aggro_console_diagnostics NOLOGIN;GRANT pg_read_all_stats TO aggro_console_diagnostics WITH INHERIT TRUE`)
	if _, err := db.Pool.Exec(ctx, `ALTER ROLE aggro_console_diagnostics LOGIN`); err != nil {
		t.Fatal(err)
	}
	diagnosticDenied(t, collector, `SELECT console_observe.database_activity()`)
	if _, err := db.Pool.Exec(ctx, `ALTER ROLE aggro_console_diagnostics NOLOGIN;GRANT pg_read_all_stats TO aggro_console_diagnostics WITH INHERIT FALSE`); err != nil {
		t.Fatal(err)
	}
	diagnosticDenied(t, collector, `SELECT console_observe.database_activity()`)
}

// The migrator is deliberately not a member of the diagnostic owner or builtin
// statistics role. Real ownership transfer must not break later grant replay.
func TestDiagnosticOrdinaryOwnerGrantReplayAfterBinding(t *testing.T) {
	admin := adminIntegrationDB(t)
	ctx := context.Background()
	const role = "aggro_qa_diagnostic_owner"
	if _, err := admin.Pool.Exec(ctx, `CREATE ROLE aggro_qa_diagnostic_owner LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS PASSWORD 'diagnostic_owner_fixture_only'`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, err := admin.Pool.Exec(ctx, `DROP SCHEMA IF EXISTS console_auth CASCADE;DROP SCHEMA IF EXISTS console_observe CASCADE;DROP SCHEMA public CASCADE;CREATE SCHEMA public;REVOKE CREATE ON DATABASE aggro_go_ci FROM aggro_qa_diagnostic_owner;DROP ROLE aggro_qa_diagnostic_owner`)
		if err != nil {
			t.Error("ordinary-owner fixture cleanup", err)
		}
	})
	if _, err := admin.Pool.Exec(ctx, `DROP SCHEMA IF EXISTS console_auth CASCADE;DROP SCHEMA IF EXISTS console_observe CASCADE;DROP SCHEMA public CASCADE;CREATE SCHEMA public AUTHORIZATION aggro_qa_diagnostic_owner;GRANT CREATE ON DATABASE aggro_go_ci TO aggro_qa_diagnostic_owner`); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(os.Getenv("TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(role, "diagnostic_owner_fixture_only")
	t.Setenv("DATABASE_URL", u.String())
	owner, err := store.Open(ctx, config.Config{DatabaseURL: u.String()})
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	if _, err = owner.Migrate(ctx); err != nil {
		t.Fatal("ordinary-role migration before binding", err)
	}
	collector := diagnosticRoleDB(t, admin, "aggro_console_collector")
	web := diagnosticRoleDB(t, admin, "aggro_console_web")
	assertBoundary := func() {
		t.Helper()
		var superuser, createRole, ownerMember, statsMember bool
		if err := owner.Pool.QueryRow(ctx, `SELECT r.rolsuper,r.rolcreaterole,pg_has_role(current_user,'aggro_console_diagnostics','MEMBER'),pg_has_role(current_user,'pg_read_all_stats','MEMBER') FROM pg_roles r WHERE rolname=current_user`).Scan(&superuser, &createRole, &ownerMember, &statsMember); err != nil || superuser || createRole || ownerMember || statsMember {
			t.Fatal("ordinary migrator gained diagnostic authority", superuser, createRole, ownerMember, statsMember, err)
		}
		for _, runtime := range []string{"aggro_console_web", "aggro_console_collector"} {
			var member bool
			if err := admin.Pool.QueryRow(ctx, `SELECT pg_has_role($1,'aggro_console_diagnostics','MEMBER') OR pg_has_role($1,'pg_read_all_stats','MEMBER')`, runtime).Scan(&member); err != nil || member {
				t.Fatal("runtime inherited diagnostic authority", runtime, member, err)
			}
		}
		diagnosticDenied(t, web, `SELECT console_observe.database_diagnostics()`)
		diagnosticDenied(t, web, `SELECT console_observe.database_activity()`)
	}
	ordinaryGrants := func() {
		t.Helper()
		if err := Run(ctx, "console-grants"); err != nil {
			t.Fatal("ordinary console-grants entrypoint after ownership transfer", err)
		}
		var authGrant, viewGrant bool
		if err := web.Pool.QueryRow(ctx, `SELECT has_table_privilege(current_user,'console_auth.sessions','INSERT'),has_table_privilege(current_user,'console_observe.database_indexes','SELECT')`).Scan(&authGrant, &viewGrant); err != nil || !authGrant || !viewGrant {
			t.Fatal("console-grants did not replay both auth and observation grants", authGrant, viewGrant, err)
		}
		assertBoundary()
	}
	assertBoundary()
	diagnosticDenied(t, collector, `SELECT console_observe.database_activity()`)
	bindDiagnosticTestFunctions(t, admin)
	// Removing one grant from each schema proves the real command invokes both
	// reconciliation entrypoints, rather than merely succeeding as a no-op.
	if _, err = owner.Pool.Exec(ctx, `REVOKE INSERT ON console_auth.sessions FROM aggro_console_web;REVOKE SELECT ON console_observe.database_indexes FROM aggro_console_web`); err != nil {
		t.Fatal(err)
	}
	ordinaryGrants()
	ordinaryGrants()
	bindDiagnosticTestFunctions(t, admin)
	bindDiagnosticTestFunctions(t, admin)
	assertBoundary()
	diagnosticDenied(t, owner, `ALTER FUNCTION console_observe.database_activity() OWNER TO CURRENT_USER`)
	// A missing late EXECUTE grant must stay missing after ordinary reconciliation;
	// only the explicit operator step is allowed to restore this function ACL.
	if _, err = admin.Pool.Exec(ctx, `REVOKE EXECUTE ON FUNCTION console_observe.database_diagnostics(),console_observe.database_activity() FROM aggro_console_collector`); err != nil {
		t.Fatal(err)
	}
	ordinaryGrants()
	diagnosticDenied(t, collector, `SELECT console_observe.database_diagnostics()`)
	diagnosticDenied(t, collector, `SELECT console_observe.database_activity()`)
	var canReadViews bool
	if err = collector.Pool.QueryRow(ctx, `SELECT has_table_privilege(current_user,'console_observe.database_tables','SELECT') AND has_table_privilege(current_user,'console_observe.database_indexes','SELECT')`).Scan(&canReadViews); err != nil || !canReadViews {
		t.Fatal("ordinary safe view grants missing", canReadViews, err)
	}
	bindDiagnosticTestFunctions(t, admin)
	bindDiagnosticTestFunctions(t, admin)
	data, err := collectDatabase(ctx, collector)
	if err != nil || diagnosticObject(t, data, "capabilities")["status"] != "ok" {
		t.Fatal("operator binding did not restore privileged database diagnostics", err)
	}
	if _, err = collectDatabaseActivity(ctx, collector); err != nil {
		t.Fatal("operator binding did not restore activity", err)
	}
	assertBoundary()
}
