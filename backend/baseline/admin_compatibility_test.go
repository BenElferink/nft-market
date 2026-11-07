package baseline_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/benelferink/nft-market/backend/internal/admin"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgreSQL18RestrictedConsoleAndBrokerObservations(t *testing.T) {
	owner := fixture(t)
	apply(t, owner)
	exec(t, owner, "INSERT INTO operations.provider_admission_ports(network,provider,port_id) VALUES('mainnet','ogmios',$1)", strings.Repeat("a", 64))
	console := runtimeDB(t, owner, "aggro_render_console")
	broker := runtimeDB(t, owner, "aggro_render_broker")
	// Match the production observer's one-connection pool, independently of
	// the broker's main worker pool and the console's two-connection pool.
	pc := broker.Pool.Config()
	broker.Pool.Close()
	pc.MaxConns = 1
	var err error
	broker.Pool, err = pgxpool.NewWithConfig(context.Background(), pc)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(broker.Pool.Close)
	// Exercise the security-definer projections with a real non-superuser
	// database owner, without pg_read_all_stats or another runtime role.
	const diagnosticOwner = "aggro_baseline_diagnostic_owner"
	const ownerPassword = "diagnostic_owner_fixture_0123456789_ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	var originalOwner string
	if err := owner.QueryRow(context.Background(), "SELECT current_user").Scan(&originalOwner); err != nil {
		t.Fatal(err)
	}
	exec(t, owner, "CREATE ROLE "+diagnosticOwner+" LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS PASSWORD '"+ownerPassword+"'")
	t.Cleanup(func() {
		owner.Exec(context.Background(), "ALTER DATABASE aggro_baseline_ci OWNER TO "+pgx.Identifier{originalOwner}.Sanitize())
		owner.Exec(context.Background(), "ALTER TABLE operations.forward_upgrades OWNER TO "+pgx.Identifier{originalOwner}.Sanitize())
		owner.Exec(context.Background(), "ALTER FUNCTION operations.provider_ogmios_session_admit(text,text,text,text,text,smallint,bigint,integer,integer,integer) OWNER TO "+pgx.Identifier{originalOwner}.Sanitize())
		for _, function := range []string{"database_activity", "database_diagnostics"} {
			owner.Exec(context.Background(), "ALTER FUNCTION console_observe."+function+"() OWNER TO "+pgx.Identifier{originalOwner}.Sanitize())
		}
		owner.Exec(context.Background(), "DROP OWNED BY "+diagnosticOwner)
		owner.Exec(context.Background(), "DROP ROLE "+diagnosticOwner)
	})
	exec(t, owner, "ALTER DATABASE aggro_baseline_ci OWNER TO "+diagnosticOwner)
	exec(t, owner, "GRANT USAGE ON SCHEMA catalogue,application,operations,authorizer,console_auth,console_observe TO "+diagnosticOwner)
	exec(t, owner, "GRANT CREATE ON SCHEMA console_observe TO "+diagnosticOwner)
	exec(t, owner, "GRANT SELECT ON ALL TABLES IN SCHEMA catalogue,application,operations,authorizer,console_auth,console_observe TO "+diagnosticOwner)
	// Keep required forward objects owned by the actual database owner while
	// exercising the existing restricted diagnostics-owner fixture.
	exec(t, owner, "ALTER TABLE operations.forward_upgrades OWNER TO "+diagnosticOwner)
	exec(t, owner, "ALTER FUNCTION operations.provider_ogmios_session_admit(text,text,text,text,text,smallint,bigint,integer,integer,integer) OWNER TO "+diagnosticOwner)
	for _, function := range []string{"database_activity", "database_diagnostics"} {
		exec(t, owner, "ALTER FUNCTION console_observe."+function+"() OWNER TO "+diagnosticOwner)
	}
	u, _ := url.Parse(os.Getenv("BASELINE_TEST_DATABASE_URL"))
	u.User = url.UserPassword(diagnosticOwner, ownerPassword)
	limitedOwner, err := pgx.Connect(context.Background(), u.String())
	if err != nil {
		t.Fatal("restricted owner connection failed")
	}
	t.Cleanup(func() { limitedOwner.Close(context.Background()) })
	var fullStats, super bool
	if err := limitedOwner.QueryRow(context.Background(), "SELECT pg_has_role(current_user,'pg_read_all_stats','USAGE'),rolsuper FROM pg_roles WHERE rolname=current_user").Scan(&fullStats, &super); err != nil || fullStats || super {
		t.Fatal("fixture owner has broad statistics authority", err)
	}
	for _, db := range []*pgxpool.Pool{broker.Pool, console.Pool} {
		var raw []byte
		if err := db.QueryRow(context.Background(), "SELECT console_observe.database_activity()").Scan(&raw); err != nil {
			t.Fatal("PG18 activity projection failed", err)
		}
		var activity map[string]any
		if json.Unmarshal(raw, &activity) != nil {
			t.Fatal("invalid activity projection")
		}
		if activity["capability"].(map[string]any)["status"] != "partial" || activity["summary"].(map[string]any)["active"] != nil {
			t.Fatal("restricted activity became healthy zero", activity)
		}
		if err := db.QueryRow(context.Background(), "SELECT console_observe.database_diagnostics()").Scan(&raw); err != nil {
			t.Fatal("PG18 diagnostics projection failed", err)
		}
		var diagnostics map[string]any
		if json.Unmarshal(raw, &diagnostics) != nil {
			t.Fatal("invalid diagnostics projection")
		}
		if diagnostics["maintenance"].(map[string]any)["progressVersion"] != float64(18) || diagnostics["capabilities"].(map[string]any)["status"] != "partial" {
			t.Fatal("PG18 partial capability missing", diagnostics)
		}
		wal := diagnostics["durability"].(map[string]any)["wal"].(map[string]any)
		if wal["writes"] == nil || wal["syncs"] == nil || wal["writeMs"] != nil || wal["syncMs"] != nil {
			t.Fatal("PG18 WAL I/O or disabled timing semantics", wal)
		}
		if strings.Contains(string(raw), "queryText") || strings.Contains(string(raw), ownerPassword) {
			t.Fatal("diagnostics exposed private fields")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	done := make(chan error, 1)
	go func() { done <- admin.RunSQLCollector(ctx, broker) }()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
				t.Error(err)
			}
		case <-time.After(3 * time.Second):
			t.Error("SQL observer failed to drain")
		}
	}()
	for {
		var count int
		if err := console.Pool.QueryRow(ctx, "SELECT count(*) FROM console_observe.snapshots WHERE section IN ('pipeline','database','databaseActivity')").Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count == 3 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("broker did not publish all SQL observations")
		case <-time.After(50 * time.Millisecond):
		}
	}
	for _, section := range []string{"pipeline", "database", "databaseActivity"} {
		observed, err := admin.ReadObservation(ctx, console, section)
		if err != nil || observed.SampledAt.IsZero() {
			t.Fatal(section, observed, err)
		}
		if section == "database" && observed.Status != "partial" {
			t.Fatal("unprovisioned diagnostics became healthy", observed)
		}
	}
	var google int
	if err := console.Pool.QueryRow(ctx, "SELECT count(*) FROM console_observe.snapshots WHERE section IN ('kubernetes','exporter','backups')").Scan(&google); err != nil || google != 0 {
		t.Fatal("SQL observer fabricated Google observations", google, err)
	}
	password := "console-baseline-fixture-password"
	hash, err := admin.HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	server := admin.NewServer(console, admin.Settings{Origin: "https://console.aggro.pro", PasswordHash: hash, RuntimePlatform: config.RuntimeRender}, fstest.MapFS{"index.html": {Data: []byte("console fixture")}})
	request := func(method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "https://console.aggro.pro"+path, strings.NewReader(body))
		r.RemoteAddr = "192.0.2.1:1234"
		r.Header.Set("Origin", "https://console.aggro.pro")
		r.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		server.Handler().ServeHTTP(w, r)
		return w
	}
	if w := request("GET", "/api/v1/runtime", "", nil); w.Code != 401 {
		t.Fatal("anonymous runtime", w.Code)
	}
	login := request("POST", "/api/v1/session", `{"password":"`+password+`"}`, nil)
	if login.Code != 200 || len(login.Result().Cookies()) != 1 {
		t.Fatal("restricted SQL login failed", login.Code, login.Body.String())
	}
	cookie := login.Result().Cookies()[0]
	if !cookie.Secure || !cookie.HttpOnly {
		t.Fatal("production session cookie weakened")
	}
	w := request("GET", "/api/v1/runtime", "", cookie)
	var runtime admin.RuntimeDiagnostics
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &runtime) != nil {
		t.Fatal("runtime SQL reads", w.Code, w.Body.String())
	}
	if runtime.Platform != config.RuntimeRender || runtime.Sources["capacity"].Source != "" || runtime.Sources["renderRecovery"].Status != "unavailable" {
		t.Fatal(runtime)
	}
	for _, source := range []string{"provider", "archive"} {
		if runtime.Sources[source].Status == "unavailable" {
			t.Fatal("restricted safe SQL projection unavailable", source, runtime.Sources[source])
		}
	}
	for _, check := range []struct {
		pool *pgxpool.Pool
		sql  string
	}{{console.Pool, "UPDATE catalogue.assets SET body='{}'"}, {console.Pool, "UPDATE console_observe.snapshots SET status='ok'"}, {broker.Pool, "SELECT * FROM console_auth.sessions"}} {
		_, err := check.pool.Exec(ctx, check.sql)
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != "42501" {
			t.Fatal("runtime gained unrelated authority", check.sql, err)
		}
	}
}
