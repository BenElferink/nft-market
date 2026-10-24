package store

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"cloud.google.com/go/cloudsqlconn"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/jackc/pgx/v5"
)

// The transport seam below reaches only the safety-checked disposable PG peer.
// It exercises real SQL authentication/role caps/pools, not Cloud SQL IAM/TLS.
type localSQLConnector struct {
	target, instance string
	calls, closed    atomic.Int32
	fail             bool
}

func (d *localSQLConnector) Dial(ctx context.Context, instance string, _ ...cloudsqlconn.DialOption) (net.Conn, error) {
	d.calls.Add(1)
	if instance != d.instance || d.fail {
		return nil, errors.New("connector rejected target")
	}
	return (&net.Dialer{}).DialContext(ctx, "tcp", d.target)
}
func (d *localSQLConnector) Close() error { d.closed.Add(1); return nil }

type savedRole struct {
	name                                                    string
	cap                                                     int
	login, super, createDB, createRole, replication, bypass bool
	exists                                                  bool
}

func runtimeSQLFixture(t *testing.T) (*DB, config.Config, string) {
	t.Helper()
	owner, raw := integrationDB(t)
	ctx := context.Background()
	u, _ := url.Parse(raw)
	var actual int
	if err := owner.Pool.QueryRow(ctx, `SELECT current_setting('max_connections')::integer`).Scan(&actual); err != nil {
		t.Fatal(err)
	}
	if actual < 80 {
		t.Skip("runtime role-budget regression requires disposable SQL max_connections>=80")
	}
	budget := config.DatabaseRoleBudget{SchemaVersion: 1, InstanceConnectionName: "fixture-project:us-central1:fixture-sql", MaxConnections: actual, ReservedConnections: 2}
	entries := []struct {
		name, role              string
		pool, max, overlap, cap int
	}{{"api", "aggro_api", 2, 8, 2, 32}, {"authorizer", "aggro_authorizer", 1, 1, 2, 2}, {"worker", "aggro_indexer", 2, 1, 2, 4}, {"console", "aggro_console_web", 1, 1, 2, 2}, {"collector", "aggro_console_collector", 1, 1, 2, 2}, {"controller", "aggro_capacity_controller", 2, 1, 2, 4}, {"migration", "aggro_migrator", 1, 1, 1, 1}, {"operator", "aggro_operator", 1, 1, 1, 1}}
	saved := []savedRole{}
	for _, entry := range entries {
		r := savedRole{name: entry.role}
		err := owner.Pool.QueryRow(ctx, `SELECT rolconnlimit,rolcanlogin,rolsuper,rolcreatedb,rolcreaterole,rolreplication,rolbypassrls FROM pg_roles WHERE rolname=$1`, entry.role).Scan(&r.cap, &r.login, &r.super, &r.createDB, &r.createRole, &r.replication, &r.bypass)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			t.Fatal(err)
		}
		r.exists = err == nil
		saved = append(saved, r)
		name := pgx.Identifier{entry.role}.Sanitize()
		if !r.exists {
			if _, err = owner.Pool.Exec(ctx, "CREATE ROLE "+name+" LOGIN"); err != nil {
				t.Fatal(err)
			}
		}
		if _, err = owner.Pool.Exec(ctx, "ALTER ROLE "+name+" LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS CONNECTION LIMIT "+itoa(entry.cap)); err != nil {
			t.Fatal(err)
		}
		budget.Roles = append(budget.Roles, config.DatabaseRoleAllocation{Role: entry.role, ConnectionLimit: entry.cap, Workloads: []config.DatabaseWorkloadAllocation{{Name: entry.name, PoolSize: entry.pool, MaxInstances: entry.max, RevisionOverlap: entry.overlap}}})
	}
	t.Cleanup(func() {
		for _, r := range saved {
			name := pgx.Identifier{r.name}.Sanitize()
			if !r.exists {
				_, _ = owner.Pool.Exec(context.Background(), "DROP ROLE "+name)
				continue
			}
			flags := ""
			for _, v := range []struct {
				yes  bool
				word string
			}{{r.login, "LOGIN"}, {r.super, "SUPERUSER"}, {r.createDB, "CREATEDB"}, {r.createRole, "CREATEROLE"}, {r.replication, "REPLICATION"}, {r.bypass, "BYPASSRLS"}} {
				if !v.yes {
					flags += "NO"
				}
				flags += v.word + " "
			}
			_, _ = owner.Pool.Exec(context.Background(), "ALTER ROLE "+name+" "+flags+"CONNECTION LIMIT "+itoa(r.cap))
		}
	})
	if err := budget.Validate(); err != nil {
		t.Fatal(err)
	}
	c := config.Config{DatabaseURL: "postgresql://aggro_api@cloudsql/aggro_go_ci", DatabaseMaxConnections: 2, Runtime: config.DatabaseRuntime{Platform: config.RuntimeCloudRun, Mode: config.DatabaseCloudSQL, Workload: "api", InstanceConnectionName: budget.InstanceConnectionName, RoleBudget: &budget, StartupTimeout: time.Second}}
	return owner, c, u.Host
}
func itoa(n int) string { return fmt.Sprint(n) }
func openLocalConnector(t *testing.T, c config.Config, target string) (*DB, *localSQLConnector) {
	t.Helper()
	d := &localSQLConnector{target: target, instance: c.Runtime.InstanceConnectionName}
	db, err := openDatabase(context.Background(), c, func(context.Context) (databaseConnector, error) { return d, nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return db, d
}
func TestRuntimePoolAndFreshCapacityEvidence(t *testing.T) {
	owner, c, target := runtimeSQLFixture(t)
	db, d := openLocalConnector(t, c, target)
	if db.Pool.Config().MaxConns != 2 || db.Pool.Config().MinConns != 0 || db.Pool.Config().MinIdleConns != 0 {
		t.Fatal("runtime multiplied or prewarmed pools")
	}
	evidence, ok := db.CapacityEvidence()
	if !ok || evidence.ActualMaxConnections != c.Runtime.RoleBudget.MaxConnections || evidence.ObservedAt.IsZero() {
		t.Fatal("missing actual capacity evidence", evidence)
	}
	if _, err := owner.Pool.Exec(context.Background(), `ALTER ROLE aggro_api CONNECTION LIMIT 33`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.VerifyCapacity(context.Background()); err == nil {
		t.Fatal("cached startup evidence authorized a changed role cap")
	}
	db.Close()
	db.Close()
	if d.closed.Load() != 1 {
		t.Fatal("connector closed more than once", d.closed.Load())
	}
}
func TestRoleCapsEnforceScaleOutAndRevisionOverlap(t *testing.T) {
	owner, c, target := runtimeSQLFixture(t)
	for i := 0; i < 16; i++ {
		db, _ := openLocalConnector(t, c, target)
		for j := 0; j < 2; j++ {
			conn, err := db.Pool.Acquire(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(conn.Release)
		}
	}
	var active int
	if err := owner.Pool.QueryRow(context.Background(), `SELECT count(*) FROM pg_stat_activity WHERE usename='aggro_api'`).Scan(&active); err != nil || active != 32 {
		t.Fatal("overlapping API revisions lost role cap", active, err)
	}
	d := &localSQLConnector{target: target, instance: c.Runtime.InstanceConnectionName}
	extra, err := openDatabase(context.Background(), c, func(context.Context) (databaseConnector, error) { return d, nil })
	if extra != nil {
		extra.Close()
		t.Fatal("over-cap replica started")
	}
	if err == nil || d.closed.Load() != 1 {
		t.Fatal("role cap was bypassed or failed startup leaked connector", err, d.closed.Load())
	}
	if err := owner.Pool.QueryRow(context.Background(), `SELECT count(*) FROM pg_stat_activity WHERE usename='aggro_api'`).Scan(&active); err != nil || active > 32 {
		t.Fatal("native role cap exceeded", active, err)
	}
}
func TestRuntimeRefusesWrongIdentityCapacityOrMissingRole(t *testing.T) {
	owner, base, target := runtimeSQLFixture(t)
	for _, kind := range []string{"wrong-role", "wrong-database", "wrong-cap", "non-login", "superuser", "missing-role", "lower-capacity"} {
		t.Run(kind, func(t *testing.T) {
			c := base
			b := *base.Runtime.RoleBudget
			c.Runtime.RoleBudget = &b
			if _, err := owner.Pool.Exec(context.Background(), `ALTER ROLE aggro_console_web LOGIN NOSUPERUSER CONNECTION LIMIT 2`); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "wrong-role":
				c.DatabaseURL = "postgresql://aggro_authorizer@cloudsql/aggro_go_ci"
			case "wrong-database":
				c.DatabaseURL = "postgresql://aggro_api@cloudsql/no_such_database"
			case "wrong-cap":
				_, _ = owner.Pool.Exec(context.Background(), `ALTER ROLE aggro_console_web CONNECTION LIMIT 3`)
			case "non-login":
				_, _ = owner.Pool.Exec(context.Background(), `ALTER ROLE aggro_console_web NOLOGIN`)
			case "superuser":
				_, _ = owner.Pool.Exec(context.Background(), `ALTER ROLE aggro_console_web SUPERUSER`)
			case "missing-role":
				if _, err := owner.Pool.Exec(context.Background(), `ALTER ROLE aggro_console_web RENAME TO aggro_console_web_runtime_missing`); err != nil {
					t.Fatal(err)
				}
				defer owner.Pool.Exec(context.Background(), `ALTER ROLE aggro_console_web_runtime_missing RENAME TO aggro_console_web`)
			case "lower-capacity":
				b.MaxConnections++
			}
			d := &localSQLConnector{target: target, instance: c.Runtime.InstanceConnectionName}
			db, err := openDatabase(context.Background(), c, func(context.Context) (databaseConnector, error) { return d, nil })
			if db != nil {
				db.Close()
			}
			if err == nil {
				t.Fatal("unqualified startup accepted")
			}
		})
	}
}
func TestConnectorFailureNeverFallsBackToRawDatabaseTarget(t *testing.T) {
	_, c, target := runtimeSQLFixture(t)
	d := &localSQLConnector{target: target, instance: c.Runtime.InstanceConnectionName, fail: true}
	db, err := openDatabase(context.Background(), c, func(context.Context) (databaseConnector, error) { return d, nil })
	if db != nil {
		db.Close()
	}
	if err == nil || d.calls.Load() != 1 || d.closed.Load() != 1 {
		t.Fatal("connector failure retried a different transport", err, d.calls.Load(), d.closed.Load())
	}
	for _, url := range []string{"postgresql://aggro_api@127.0.0.1/aggro_go_ci", "postgresql://aggro_api@cloudsql:5432/aggro_go_ci", "postgresql://aggro_api@cloudsql/aggro_go_ci?sslmode=disable"} {
		c.DatabaseURL = url
		if _, err := databasePoolConfig(c); err == nil {
			t.Fatal("connector accepted alternate raw target", url)
		}
	}
}
func TestPoolClosureHasBoundAndEventuallyReleasesConnector(t *testing.T) {
	_, c, target := runtimeSQLFixture(t)
	db, d := openLocalConnector(t, c, target)
	conn, err := db.Pool.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err = db.CloseContext(ctx); !errors.Is(err, context.DeadlineExceeded) {
		conn.Release()
		t.Fatal("checked-out pool erased close bound", err)
	}
	conn.Release()
	ctx2, cancel2 := context.WithTimeout(context.Background(), time.Second)
	defer cancel2()
	if err = db.CloseContext(ctx2); err != nil || d.closed.Load() != 1 {
		t.Fatal("released pool did not finish cleanup", err, d.closed.Load())
	}
}

func TestConnectorConstructionCannotEraseStartupDeadline(t *testing.T) {
	_, c, _ := runtimeSQLFixture(t)
	release := make(chan struct{})
	defer close(release)
	start := time.Now()
	db, err := openDatabase(context.Background(), c, func(context.Context) (databaseConnector, error) {
		<-release
		return nil, errors.New("late constructor")
	})
	if db != nil {
		db.Close()
	}
	if err == nil || time.Since(start) > 1500*time.Millisecond {
		t.Fatal("connector construction erased startup bound", err, time.Since(start))
	}
}

func TestRuntimeRejectsEscalatingRoleMembership(t *testing.T) {
	owner, c, target := runtimeSQLFixture(t)
	if _, err := owner.Pool.Exec(context.Background(), `CREATE ROLE aggro_runtime_escalation NOLOGIN CREATEROLE;
 CREATE ROLE aggro_runtime_custom NOLOGIN; CREATE ROLE cloudsqlsuperuser NOLOGIN; GRANT aggro_runtime_escalation TO aggro_runtime_custom`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = owner.Pool.Exec(context.Background(), `DROP ROLE aggro_runtime_custom; DROP ROLE aggro_runtime_escalation; DROP ROLE cloudsqlsuperuser`)
	})
	for _, membership := range []string{"aggro_runtime_escalation", "aggro_runtime_custom", "aggro_authorizer", "pg_read_all_stats", "cloudsqlsuperuser"} {
		t.Run(membership, func(t *testing.T) {
			name := pgx.Identifier{membership}.Sanitize()
			if _, err := owner.Pool.Exec(context.Background(), "GRANT "+name+" TO aggro_api"); err != nil {
				t.Fatal(err)
			}
			defer owner.Pool.Exec(context.Background(), "REVOKE "+name+" FROM aggro_api")
			d := &localSQLConnector{target: target, instance: c.Runtime.InstanceConnectionName}
			db, err := openDatabase(context.Background(), c, func(context.Context) (databaseConnector, error) { return d, nil })
			if db != nil {
				db.Close()
			}
			if err == nil {
				t.Fatal("runtime accepted a LOGIN that can SET ROLE beyond its reviewed application scope")
			}
		})
	}
}

func TestRuntimeAcceptsSafeCustomRoleAndRejectsFreshMembershipDrift(t *testing.T) {
	owner, c, target := runtimeSQLFixture(t)
	if _, err := owner.Pool.Exec(context.Background(), `CREATE ROLE aggro_runtime_custom NOLOGIN; GRANT aggro_runtime_custom TO aggro_api`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = owner.Pool.Exec(context.Background(), `REVOKE aggro_runtime_custom FROM aggro_api; REVOKE aggro_operator FROM aggro_runtime_custom; DROP ROLE aggro_runtime_custom`)
	})
	db, _ := openLocalConnector(t, c, target)
	if _, err := db.VerifyCapacity(context.Background()); err != nil {
		t.Fatal("restricted custom database group was rejected", err)
	}
	if _, err := owner.Pool.Exec(context.Background(), `GRANT aggro_operator TO aggro_runtime_custom`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.VerifyCapacity(context.Background()); err == nil {
		t.Fatal("cached startup metadata accepted a new transitive operator membership")
	}
}
