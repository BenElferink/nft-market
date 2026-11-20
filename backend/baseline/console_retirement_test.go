package baseline_test

import (
	"context"
	"net/url"
	"os"
	osexec "os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/baseline"
	"github.com/jackc/pgx/v5"
)

// aclDigest lists every privilege on objects outside the console schemas as
// text, optionally dropping entries granted to console roles. It excludes
// installed_at-style data: only catalog ACL facts, roles and memberships.
func aclDigest(t *testing.T, c *pgx.Conn, withoutConsoleGrantee bool) string {
	t.Helper()
	var out string
	err := c.QueryRow(context.Background(), `WITH s AS (SELECT oid,nspname FROM pg_namespace WHERE nspname NOT LIKE 'pg\_%' AND nspname NOT IN ('public','information_schema','console_auth','console_observe')),
 g(role) AS (SELECT CASE WHEN $1 THEN 'aggro_render_console' END),
 e AS (
  SELECT 'schema '||n.nspname AS obj, a.grantee, a.privilege_type, a.is_grantable FROM s n CROSS JOIN LATERAL aclexplode(coalesce((SELECT nspacl FROM pg_namespace WHERE oid=n.oid),acldefault('n',(SELECT nspowner FROM pg_namespace WHERE oid=n.oid)))) a
  UNION ALL SELECT 'rel '||s.nspname||'.'||c.relname, a.grantee, a.privilege_type, a.is_grantable FROM pg_class c JOIN s ON s.oid=c.relnamespace CROSS JOIN LATERAL aclexplode(c.relacl) a
  UNION ALL SELECT 'col '||s.nspname||'.'||c.relname||'.'||x.attname, a.grantee, a.privilege_type, a.is_grantable FROM pg_attribute x JOIN pg_class c ON c.oid=x.attrelid JOIN s ON s.oid=c.relnamespace CROSS JOIN LATERAL aclexplode(x.attacl) a
  UNION ALL SELECT 'fn '||s.nspname||'.'||p.proname||'('||pg_get_function_identity_arguments(p.oid)||')', a.grantee, a.privilege_type, a.is_grantable FROM pg_proc p JOIN s ON s.oid=p.pronamespace CROSS JOIN LATERAL aclexplode(p.proacl) a
 )
 SELECT coalesce(string_agg(l,E'\n' ORDER BY l),'') FROM (SELECT e.obj||'|'||CASE WHEN e.grantee=0 THEN 'PUBLIC' ELSE pg_get_userbyid(e.grantee) END||'|'||e.privilege_type||'|'||e.is_grantable AS l, e.grantee FROM e WHERE NOT (e.grantee<>0 AND pg_get_userbyid(e.grantee) LIKE 'aggro\_render\_console%' AND $1)) q`, withoutConsoleGrantee).Scan(&out)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func catalogFacts(t *testing.T, c *pgx.Conn) string {
	t.Helper()
	acl := aclDigest(t, c, false)
	var roles, defaults, db string
	err := c.QueryRow(context.Background(), `SELECT
 (SELECT coalesce(string_agg(r.rolname||'|'||g.rolname||'|'||m.admin_option||m.inherit_option||m.set_option,E'\n' ORDER BY r.rolname,g.rolname),'') FROM pg_auth_members m JOIN pg_roles r ON r.oid=m.member JOIN pg_roles g ON g.oid=m.roleid WHERE g.rolname LIKE 'aggro\_render\_%' OR r.rolname LIKE 'aggro\_render\_%'),
 (SELECT coalesce(string_agg(coalesce(n.nspname,'')||'|'||d.defaclobjtype::text||'|'||d.defaclacl::text,E'\n' ORDER BY coalesce(n.nspname,''),d.defaclobjtype::text,d.defaclacl::text),'') FROM pg_default_acl d LEFT JOIN pg_namespace n ON n.oid=d.defaclnamespace),
 (SELECT coalesce(string_agg(rolname,',' ORDER BY rolname),'') FROM pg_roles WHERE rolname LIKE 'aggro\_render\_%')`).Scan(&roles, &defaults, &db)
	if err != nil {
		t.Fatal(err)
	}
	return acl + "\n--\n" + roles + "\n--\n" + defaults + "\n--\n" + db
}

// factsDiff names the lines present in only one of two catalogFacts values.
func factsDiff(a, b string) string {
	seen := map[string]int{}
	for _, l := range strings.Split(a, "\n") {
		seen[l]++
	}
	for _, l := range strings.Split(b, "\n") {
		seen[l]--
	}
	var out []string
	for l, n := range seen {
		if n != 0 {
			out = append(out, map[bool]string{true: "-", false: "+"}[n > 0]+l)
		}
	}
	sort.Strings(out)
	return strings.Join(out, "\n")
}

func receipts(t *testing.T, c *pgx.Conn) string {
	t.Helper()
	var s string
	if err := c.QueryRow(context.Background(), `SELECT coalesce(string_agg(id||'|'||artifact_sha256||'|'||base_sha256,E'\n' ORDER BY id),'') FROM operations.forward_upgrades`).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

// assertPreState proves a refused retirement changed nothing.
func assertPreState(t *testing.T, c *pgx.Conn) {
	t.Helper()
	var ok bool
	if err := c.QueryRow(context.Background(), `SELECT to_regnamespace('console_auth') IS NOT NULL AND to_regnamespace('console_observe') IS NOT NULL
 AND EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_render_console')
 AND (SELECT count(*) FROM operations.forward_upgrades)=1`).Scan(&ok); err != nil || !ok {
		t.Fatal("refused retirement changed the database", err)
	}
}

func retire(c *pgx.Conn) (bool, error) {
	return baseline.ApplyConsoleRetirement(context.Background(), c, true)
}

func TestConsoleRetirementAppliesOnceAndKeepsBase(t *testing.T) {
	c := fixture(t)
	applyPre(t, c)
	ctx := context.Background()
	var before, after string
	if err := c.QueryRow(ctx, "SELECT sha256 FROM operations.database_identity").Scan(&before); err != nil {
		t.Fatal(err)
	}
	// A pre-state runtime must still be admitted, including the live console grant.
	exec(t, c, "GRANT SELECT ON operations.forward_upgrades TO aggro_render_console")
	if err := baseline.VerifyForwardUpgrade(ctx, c); err != nil {
		t.Fatal("pre-state runtime refused", err)
	}
	if err := baseline.VerifyConsoleRetirement(ctx, c); err == nil {
		t.Fatal("unretired database passes retirement verification")
	}
	aclBefore := aclDigest(t, c, true)
	for _, want := range []bool{true, false} {
		got, err := retire(c)
		if err != nil || got != want {
			t.Fatal(got, err)
		}
	}
	if err := c.QueryRow(ctx, "SELECT sha256 FROM operations.database_identity").Scan(&after); err != nil || before != after {
		t.Fatal("base receipt changed", err)
	}
	if got := receipts(t, c); strings.Count(got, "\n") != 1 || !strings.Contains(got, baseline.ConsoleRetirementUpgrade+"|"+baseline.ConsoleRetirementSHA256()) {
		t.Fatal("receipts", got)
	}
	// No remaining role gained privilege and none outside the console lost any.
	if got := aclDigest(t, c, false); got != aclBefore {
		t.Fatalf("ACL set changed:\n%s\n---\n%s", aclBefore, got)
	}
	if err := baseline.VerifyConsoleRetirement(ctx, c); err != nil {
		t.Fatal(err)
	}
	for _, role := range baseline.Groups {
		exec(t, c, "SET ROLE "+role)
		if err := baseline.VerifyForwardUpgrade(ctx, c); err != nil {
			t.Fatal(role, err)
		}
		expectDenied(t, c, "UPDATE operations.forward_upgrades SET artifact_sha256=repeat('a',64)")
		exec(t, c, "RESET ROLE")
	}
	if _, err := c.Exec(ctx, "SET ROLE aggro_render_console"); err == nil {
		t.Fatal("console role survives")
	}
	for _, schema := range []string{"console_observe", "console_auth"} {
		exec(t, c, "SELECT 1 WHERE to_regnamespace('"+schema+"') IS NULL")
	}
	// The kept operator tools survive.
	exec(t, c, "SELECT operations.provider_admission_metrics()")
	exec(t, c, "SELECT operations.provider_session_recovery_metrics()")
}

func TestConsoleRetirementDryRunRollsBack(t *testing.T) {
	c := fixture(t)
	applyPre(t, c)
	would, err := baseline.ApplyConsoleRetirement(context.Background(), c, false)
	if err != nil || !would {
		t.Fatal(would, err)
	}
	assertPreState(t, c)
	if applied, err := retire(c); err != nil || !applied {
		t.Fatal(applied, err)
	}
	if would, err = baseline.ApplyConsoleRetirement(context.Background(), c, false); err != nil || would {
		t.Fatal("dry run after retirement", would, err)
	}
}

func TestConsoleRetirementFreshInstallEqualsRetiredUpgrade(t *testing.T) {
	c := fixture(t)
	apply(t, c)
	fresh := catalogFacts(t, c)
	freshReceipts := strings.Count(receipts(t, c), "\n")
	c = fixture(t)
	applyPre(t, c)
	if applied, err := retire(c); err != nil || !applied {
		t.Fatal(applied, err)
	}
	if got := catalogFacts(t, c); got != fresh {
		t.Fatalf("catalogs differ:\n%s", factsDiff(fresh, got))
	}
	if strings.Count(receipts(t, c), "\n") != freshReceipts {
		t.Fatal("receipt sets differ")
	}
}

func TestConsoleRetirementConcurrentInstallsOnce(t *testing.T) {
	c := fixture(t)
	applyPre(t, c)
	other, err := pgx.Connect(context.Background(), os.Getenv("BASELINE_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close(context.Background())
	var wg sync.WaitGroup
	var mu sync.Mutex
	installed := 0
	for _, conn := range []*pgx.Conn{c, other} {
		wg.Add(1)
		go func(conn *pgx.Conn) {
			defer wg.Done()
			ok, e := retire(conn)
			mu.Lock()
			defer mu.Unlock()
			if e != nil {
				t.Error(e)
			}
			if ok {
				installed++
			}
		}(conn)
	}
	wg.Wait()
	if installed != 1 {
		t.Fatalf("expected one installer, got %d", installed)
	}
}

func TestConsoleRetirementRefusesAndLeavesNoChange(t *testing.T) {
	const login = "aggro_render_console_login"
	other := "aggro_retire_other"
	cases := []struct {
		name  string
		setup func(t *testing.T, c *pgx.Conn)
	}{
		{"extra console table", func(t *testing.T, c *pgx.Conn) { exec(t, c, "CREATE TABLE console_observe.extra(id int)") }},
		{"extra console function", func(t *testing.T, c *pgx.Conn) {
			exec(t, c, "CREATE FUNCTION console_auth.extra() RETURNS int LANGUAGE sql AS 'SELECT 1'")
		}},
		{"outside view on console data", func(t *testing.T, c *pgx.Conn) {
			exec(t, c, "CREATE VIEW operations.depends_on_console AS SELECT * FROM console_observe.history")
		}},
		{"login in the api group", func(t *testing.T, c *pgx.Conn) {
			exec(t, c, "CREATE ROLE "+login+" LOGIN; GRANT aggro_render_console TO "+login+"; GRANT aggro_render_api TO "+login)
		}},
		{"group inside the api group", func(t *testing.T, c *pgx.Conn) { exec(t, c, "GRANT aggro_render_api TO aggro_render_console") }},
		{"connect on a second database", func(t *testing.T, c *pgx.Conn) {
			exec(t, c, "DROP DATABASE IF EXISTS "+other)
			exec(t, c, "CREATE DATABASE "+other)
			t.Cleanup(func() { c.Exec(context.Background(), "DROP DATABASE IF EXISTS "+other+" WITH (FORCE)") })
			exec(t, c, "CREATE ROLE "+login+" LOGIN; GRANT aggro_render_console TO "+login+"; GRANT CONNECT ON DATABASE "+other+" TO "+login)
		}},
		{"console default privileges", func(t *testing.T, c *pgx.Conn) {
			exec(t, c, "ALTER DEFAULT PRIVILEGES FOR ROLE aggro_render_console IN SCHEMA public GRANT SELECT ON TABLES TO aggro_render_api")
		}},
		{"busy fence", func(t *testing.T, c *pgx.Conn) {
			exec(t, c, "UPDATE operations.platform_change_fence SET kind='repair',owner='test',token=token+1,started_at=clock_timestamp()")
		}},
		{"event trigger fails the drop", func(t *testing.T, c *pgx.Conn) {
			exec(t, c, `CREATE FUNCTION public.deny_drop() RETURNS event_trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'drop denied'; END $$;
 CREATE EVENT TRIGGER deny_console_drop ON sql_drop EXECUTE FUNCTION public.deny_drop()`)
			t.Cleanup(func() {
				c.Exec(context.Background(), "DROP EVENT TRIGGER IF EXISTS deny_console_drop; DROP FUNCTION IF EXISTS public.deny_drop()")
			})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := fixture(t)
			applyPre(t, c)
			tc.setup(t, c)
			if applied, err := retire(c); err == nil || applied {
				t.Fatal("unsafe retirement accepted", applied, err)
			}
			if tc.name == "busy fence" {
				exec(t, c, "UPDATE operations.platform_change_fence SET kind='',owner='',started_at=NULL")
			}
			assertPreState(t, c)
		})
	}

	t.Run("runtime role caller", func(t *testing.T) {
		c := fixture(t)
		applyPre(t, c)
		exec(t, c, "SET ROLE aggro_render_api")
		applied, err := retire(c)
		exec(t, c, "RESET ROLE")
		if err == nil || applied {
			t.Fatal("runtime role retired the console", applied, err)
		}
		assertPreState(t, c)
	})
	t.Run("cancelled context", func(t *testing.T) {
		c := fixture(t)
		applyPre(t, c)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if applied, err := baseline.ApplyConsoleRetirement(ctx, c, true); err == nil || applied {
			t.Fatal("cancelled retirement accepted")
		}
		fresh, err := pgx.Connect(context.Background(), os.Getenv("BASELINE_TEST_DATABASE_URL"))
		if err != nil {
			t.Fatal(err)
		}
		defer fresh.Close(context.Background())
		assertPreState(t, fresh)
	})
	t.Run("base only database", func(t *testing.T) {
		c := fixture(t)
		if installed, err := baseline.Apply(context.Background(), c); err != nil || !installed {
			t.Fatal(installed, err)
		}
		if applied, err := retire(c); err == nil || applied {
			t.Fatal("retirement ran before the recovery upgrade")
		}
	})
	t.Run("live console session", func(t *testing.T) {
		c := fixture(t)
		applyPre(t, c)
		const password = "console_login_fixture_password_0123456789_ABCDEFGH"
		exec(t, c, "CREATE ROLE "+login+" LOGIN PASSWORD '"+password+"'; GRANT aggro_render_console TO "+login+"; GRANT CONNECT ON DATABASE aggro_baseline_ci TO "+login)
		u, _ := url.Parse(os.Getenv("BASELINE_TEST_DATABASE_URL"))
		u.User = url.UserPassword(login, password)
		session, err := pgx.Connect(context.Background(), u.String())
		if err != nil {
			t.Fatal("console login connection failed", err)
		}
		defer session.Close(context.Background())
		if applied, err := retire(c); err == nil || applied {
			t.Fatal("retired while a console session was live")
		}
		assertPreState(t, c)
		session.Close(context.Background())
		deadline := time.Now().Add(5 * time.Second)
		for {
			var live bool
			if err := c.QueryRow(context.Background(), "SELECT EXISTS(SELECT FROM pg_stat_activity WHERE usename=$1)", login).Scan(&live); err != nil {
				t.Fatal(err)
			}
			if !live {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("console session did not close")
			}
			time.Sleep(50 * time.Millisecond)
		}
		if applied, err := retire(c); err != nil || !applied {
			t.Fatal("retirement after the session closed", applied, err)
		}
		var gone bool
		if err := c.QueryRow(context.Background(), "SELECT NOT EXISTS(SELECT FROM pg_roles WHERE rolname LIKE 'aggro\\_render\\_console%')").Scan(&gone); err != nil || !gone {
			t.Fatal("console login survives", err)
		}
	})
}

func TestConsoleRetirementPostStateTamperingFailsVerification(t *testing.T) {
	for _, mutation := range []string{
		"CREATE SCHEMA console_auth",
		"CREATE SCHEMA console_observe",
		"CREATE ROLE aggro_render_console NOLOGIN",
		"CREATE ROLE aggro_render_console_login NOLOGIN",
		"UPDATE operations.forward_upgrades SET artifact_sha256=repeat('a',64) WHERE id='console-retirement-v1'",
		"REVOKE SELECT ON operations.forward_upgrades FROM aggro_render_backup",
		"GRANT SELECT ON operations.forward_upgrades TO PUBLIC",
	} {
		t.Run(mutation, func(t *testing.T) {
			c := fixture(t)
			apply(t, c)
			exec(t, c, mutation)
			if err := baseline.VerifyForwardUpgrade(context.Background(), c); err == nil {
				t.Fatal("tampered post-retirement database admitted")
			}
		})
	}
}

func TestConsoleRetirementRestoredGroupIsTemporary(t *testing.T) {
	c := fixture(t)
	apply(t, c)
	if err := baseline.ProvisionRetiredConsoleGroup(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	// With the group present again, verification must refuse until it is dropped.
	if err := baseline.VerifyForwardUpgrade(context.Background(), c); err == nil {
		t.Fatal("recreated console group admitted")
	}
	exec(t, c, "DROP ROLE aggro_render_console")
	if err := baseline.VerifyForwardUpgrade(context.Background(), c); err != nil {
		t.Fatal(err)
	}
}

func TestConsoleRetirementNonSuperuserOwner(t *testing.T) {
	c := fixture(t)
	exec(t, c, "DROP DATABASE IF EXISTS aggro_retire_owned")
	exec(t, c, "DROP ROLE IF EXISTS aggro_retire_owner")
	const password = "non_superuser_owner_fixture_0123456789_ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	exec(t, c, "CREATE ROLE aggro_retire_owner LOGIN NOSUPERUSER CREATEDB CREATEROLE NOREPLICATION NOBYPASSRLS PASSWORD '"+password+"'")
	exec(t, c, "CREATE DATABASE aggro_retire_owned OWNER aggro_retire_owner")
	t.Cleanup(func() {
		c.Exec(context.Background(), "DROP DATABASE IF EXISTS aggro_retire_owned WITH (FORCE)")
		c.Exec(context.Background(), "DROP ROLE IF EXISTS aggro_retire_owner")
	})
	u, _ := url.Parse(os.Getenv("BASELINE_TEST_DATABASE_URL"))
	u.User = url.UserPassword("aggro_retire_owner", password)
	u.Path = "/aggro_retire_owned"
	owner, err := pgx.Connect(context.Background(), u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close(context.Background())
	if err = baseline.ProvisionGroups(context.Background(), owner); err != nil {
		t.Fatal(err)
	}
	applyPre(t, owner)
	if applied, err := retire(owner); err != nil || !applied {
		t.Fatal("non-superuser owner retirement", applied, err)
	}
	if err := baseline.VerifyConsoleRetirement(context.Background(), owner); err != nil {
		t.Fatal(err)
	}
}

// An older dump (base and recovery, console still present) restores only with the
// temporary console group, then retires to exactly the fresh catalog.
func TestConsoleRetirementRestoresOlderDump(t *testing.T) {
	bin := os.Getenv("BACKUP_TEST_CLIENT_BIN")
	if !filepath.IsAbs(bin) {
		t.Skip("PG18 client tools absent")
	}
	c := fixture(t)
	apply(t, c)
	fresh := catalogFacts(t, c)
	c = fixture(t)
	applyPre(t, c)
	raw := os.Getenv("BASELINE_TEST_DATABASE_URL")
	u, _ := url.Parse(raw)
	env := []string{"PGHOST=127.0.0.1", "PGPORT=" + u.Port(), "PGUSER=" + u.User.Username(), "PGSSLMODE=disable", "PGGSSENCMODE=disable", "PGPASSFILE=/dev/null"}
	dump := filepath.Join(t.TempDir(), "old.dump")
	run := func(name string, args ...string) {
		t.Helper()
		cmd := osexec.Command(filepath.Join(bin, name), args...)
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(name, err, string(out))
		}
	}
	run("pg_dump", "--format=custom", "--no-owner", "--file="+dump, "--dbname=aggro_baseline_ci")
	// Retire the source and its console role so the restore must bring them back.
	if applied, err := retire(c); err != nil || !applied {
		t.Fatal(applied, err)
	}
	exec(t, c, "DROP DATABASE IF EXISTS aggro_retire_restore")
	exec(t, c, "CREATE DATABASE aggro_retire_restore")
	t.Cleanup(func() { c.Exec(context.Background(), "DROP DATABASE IF EXISTS aggro_retire_restore WITH (FORCE)") })
	u.Path = "/aggro_retire_restore"
	target, err := pgx.Connect(context.Background(), u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close(context.Background())
	if cmd := osexec.Command(filepath.Join(bin, "pg_restore"), "--exit-on-error", "--no-owner", "--dbname=aggro_retire_restore", dump); true {
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err == nil {
			t.Fatal("older dump restored without the temporary console group", string(out))
		}
	}
	exec(t, c, "DROP DATABASE aggro_retire_restore WITH (FORCE)")
	exec(t, c, "CREATE DATABASE aggro_retire_restore")
	target.Close(context.Background())
	if target, err = pgx.Connect(context.Background(), u.String()); err != nil {
		t.Fatal(err)
	}
	defer target.Close(context.Background())
	if err = baseline.ProvisionRetiredConsoleGroup(context.Background(), target); err != nil {
		t.Fatal(err)
	}
	run("pg_restore", "--exit-on-error", "--no-owner", "--dbname=aggro_retire_restore", dump)
	if applied, err := retire(target); err != nil || !applied {
		t.Fatal("retire restored dump", applied, err)
	}
	if got := catalogFacts(t, target); got != fresh {
		t.Fatalf("restored catalog differs from fresh:\n%s", factsDiff(fresh, got))
	}
	if err := baseline.VerifyForwardUpgrade(context.Background(), target); err != nil {
		t.Fatal(err)
	}
}
