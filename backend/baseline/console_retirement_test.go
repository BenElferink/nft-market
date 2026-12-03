package baseline_test

import (
	"context"
	"errors"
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

// catalogFacts is every catalog fact the retirement must leave identical to a
// fresh install: ACLs (relation, column, function, schema), roles and their
// settings, memberships, default ACLs, function definitions, relations,
// constraints, indexes and (optionally) the database ACL.
func catalogFacts(t *testing.T, c *pgx.Conn, withDatabaseACL bool) string {
	t.Helper()
	const user = `n.nspname NOT LIKE 'pg\_%' AND n.nspname NOT IN ('information_schema','public','console_auth','console_observe')`
	sections := []struct{ name, sql string }{
		{"membership", `SELECT r.rolname||'|'||g.rolname||'|'||m.admin_option||m.inherit_option||m.set_option FROM pg_auth_members m JOIN pg_roles r ON r.oid=m.member JOIN pg_roles g ON g.oid=m.roleid WHERE g.rolname LIKE 'aggro\_render\_%' OR r.rolname LIKE 'aggro\_render\_%'`},
		{"defaultacl", `SELECT coalesce(n.nspname,'')||'|'||d.defaclobjtype::text||'|'||d.defaclacl::text FROM pg_default_acl d LEFT JOIN pg_namespace n ON n.oid=d.defaclnamespace`},
		{"role", `SELECT rolname||'|'||rolcanlogin||rolinherit||rolsuper||rolcreatedb||rolcreaterole||rolreplication||rolbypassrls||rolconnlimit FROM pg_roles WHERE rolname LIKE 'aggro\_render\_%'`},
		{"rolesetting", `SELECT r.rolname||'|'||coalesce(d.datname,'')||'|'||array_to_string(s.setconfig,',') FROM pg_db_role_setting s JOIN pg_roles r ON r.oid=s.setrole LEFT JOIN pg_database d ON d.oid=s.setdatabase WHERE r.rolname LIKE 'aggro\_render\_%'`},
		{"function", `SELECT n.nspname||'.'||p.proname||'('||pg_get_function_identity_arguments(p.oid)||')|'||md5(pg_get_functiondef(p.oid))||'|'||pg_get_userbyid(p.proowner)||'|'||p.prosecdef FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace WHERE ` + user},
		{"relation", `SELECT n.nspname||'.'||c.relname||'|'||c.relkind::text||'|'||pg_get_userbyid(c.relowner)||'|'||c.relrowsecurity||'|'||coalesce(c.reloptions::text,'')||'|'||CASE WHEN c.relkind IN ('v','m') THEN md5(pg_get_viewdef(c.oid)) ELSE '' END FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE ` + user},
		{"constraint", `SELECT n.nspname||'.'||c.relname||'|'||x.conname||'|'||pg_get_constraintdef(x.oid) FROM pg_constraint x JOIN pg_class c ON c.oid=x.conrelid JOIN pg_namespace n ON n.oid=c.relnamespace WHERE ` + user},
		{"index", `SELECT n.nspname||'.'||pg_get_indexdef(i.indexrelid) FROM pg_index i JOIN pg_class c ON c.oid=i.indrelid JOIN pg_namespace n ON n.oid=c.relnamespace WHERE ` + user},
	}
	if withDatabaseACL {
		sections = append(sections, struct{ name, sql string }{"databaseacl", `SELECT CASE WHEN a.grantee=0 THEN 'PUBLIC' ELSE pg_get_userbyid(a.grantee) END||'|'||a.privilege_type||'|'||a.is_grantable FROM pg_database d CROSS JOIN LATERAL aclexplode(coalesce(d.datacl,acldefault('d',d.datdba))) a WHERE d.datname=current_database()`})
	}
	out := []string{aclDigest(t, c, false)}
	for _, section := range sections {
		rows, err := c.Query(context.Background(), section.sql)
		if err != nil {
			t.Fatal(section.name, err)
		}
		var lines []string
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				t.Fatal(section.name, err)
			}
			lines = append(lines, section.name+"|"+line)
		}
		if rows.Err() != nil {
			t.Fatal(section.name, rows.Err())
		}
		sort.Strings(lines)
		out = append(out, lines...)
	}
	return strings.Join(out, "\n")
}

// dumpNormalized drops parentheses from constraint and index lines: pg_dump
// re-parses expressions, so equivalent text may differ only in grouping.
func dumpNormalized(facts string) string {
	lines := strings.Split(facts, "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, "constraint|") || strings.HasPrefix(l, "index|") {
			lines[i] = strings.NewReplacer("(", "", ")", "").Replace(l)
		}
	}
	return strings.Join(lines, "\n")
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

// productionPre is the live pre-state: base and recovery, the console group's
// SELECT on the receipt table, and a console login provisioned through the
// reviewed provision_runtime_login function with a synthetic verifier.
func productionPre(t *testing.T, c *pgx.Conn) {
	t.Helper()
	applyPre(t, c)
	exec(t, c, "GRANT SELECT ON operations.forward_upgrades TO aggro_render_console")
	const verifier = "SCRAM-SHA-256$32768:AAAAAAAAAAAAAAAAAAAAAA==$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	exec(t, c, "SELECT operations.provision_runtime_login('aggro_render_console_login','aggro_render_console',4,$1)", verifier)
}

func wantRefusal(t *testing.T, err error, code string) {
	t.Helper()
	var refusal *baseline.Refusal
	if !errors.As(err, &refusal) || refusal.Code != code {
		t.Fatalf("wanted refusal %q, got %v", code, err)
	}
}

func retire(c *pgx.Conn) (bool, error) {
	return baseline.ApplyConsoleRetirement(context.Background(), c, true)
}

func TestConsoleRetirementAppliesOnceAndKeepsBase(t *testing.T) {
	c := fixture(t)
	productionPre(t, c)
	ctx := context.Background()
	var before, after string
	if err := c.QueryRow(ctx, "SELECT sha256 FROM operations.database_identity").Scan(&before); err != nil {
		t.Fatal(err)
	}
	// A pre-state runtime must still be admitted, including the live console grant.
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
	productionPre(t, c)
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
	fresh := catalogFacts(t, c, true)
	freshReceipts := strings.Count(receipts(t, c), "\n")
	c = fixture(t)
	productionPre(t, c)
	if applied, err := retire(c); err != nil || !applied {
		t.Fatal(applied, err)
	}
	if applied, err := baseline.ApplyCollectionTraitFacets(context.Background(), c); err != nil || !applied {
		t.Fatal(applied, err)
	}
	if applied, err := baseline.ApplyUTxORPCReclaim(context.Background(), c); err != nil || !applied {
		t.Fatal(applied, err)
	}
	if applied, err := baseline.InstallAssetsDeskNameIndex(context.Background(), c); err != nil || !applied {
		t.Fatal("desk index install", applied, err)
	}
	if applied, err := baseline.ApplyProviderFlexiblePlan(context.Background(), c); err != nil || !applied {
		t.Fatal("flexible plan install", applied, err)
	}
	if got := catalogFacts(t, c, true); got != fresh {
		t.Fatalf("catalogs differ:\n%s", factsDiff(fresh, got))
	}
	if strings.Count(receipts(t, c), "\n") != freshReceipts {
		t.Fatal("receipt sets differ")
	}
}

func TestConsoleRetirementConcurrentInstallsOnce(t *testing.T) {
	c := fixture(t)
	productionPre(t, c)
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
		code  string
		setup func(t *testing.T, c *pgx.Conn)
	}{
		{"extra console table", "inventory-mismatch", func(t *testing.T, c *pgx.Conn) { exec(t, c, "CREATE TABLE console_observe.extra(id int)") }},
		{"extra console function", "inventory-mismatch", func(t *testing.T, c *pgx.Conn) {
			exec(t, c, "CREATE FUNCTION console_auth.extra() RETURNS int LANGUAGE sql AS 'SELECT 1'")
		}},
		{"outside view on console data", "external-dependency", func(t *testing.T, c *pgx.Conn) {
			exec(t, c, "CREATE VIEW operations.depends_on_console AS SELECT * FROM console_observe.history")
		}},
		{"login in the api group", "membership-unexpected", func(t *testing.T, c *pgx.Conn) {
			exec(t, c, "CREATE ROLE "+login+" LOGIN; GRANT aggro_render_console TO "+login+"; GRANT aggro_render_api TO "+login)
		}},
		{"group inside the api group", "membership-unexpected", func(t *testing.T, c *pgx.Conn) { exec(t, c, "GRANT aggro_render_api TO aggro_render_console") }},
		{"connect on a second database", "external-privileges", func(t *testing.T, c *pgx.Conn) {
			exec(t, c, "DROP DATABASE IF EXISTS "+other)
			exec(t, c, "CREATE DATABASE "+other)
			t.Cleanup(func() { c.Exec(context.Background(), "DROP DATABASE IF EXISTS "+other+" WITH (FORCE)") })
			exec(t, c, "CREATE ROLE "+login+" LOGIN; GRANT aggro_render_console TO "+login+"; GRANT CONNECT ON DATABASE "+other+" TO "+login)
		}},
		{"column of a console type", "external-dependency", func(t *testing.T, c *pgx.Conn) {
			exec(t, c, "CREATE TABLE operations.dep_t(id int, c console_observe.history)")
		}},
		{"default calling a console function", "external-dependency", func(t *testing.T, c *pgx.Conn) {
			exec(t, c, "CREATE TABLE operations.dep_t(id int, d jsonb DEFAULT console_observe.runtime_archive_pending())")
		}},
		{"restrictive policy on console data", "external-dependency", func(t *testing.T, c *pgx.Conn) {
			exec(t, c, `CREATE TABLE operations.dep_t(id int); ALTER TABLE operations.dep_t ENABLE ROW LEVEL SECURITY;
 CREATE POLICY dep_p ON operations.dep_t AS RESTRICTIVE USING (EXISTS(SELECT 1 FROM console_observe.sql_observer))`)
		}},
		{"non-view rule on console data", "external-dependency", func(t *testing.T, c *pgx.Conn) {
			exec(t, c, "CREATE TABLE operations.dep_t(id int); CREATE RULE dep_r AS ON UPDATE TO operations.dep_t DO ALSO DELETE FROM console_observe.history")
		}},
		{"console default privileges", "external-privileges", func(t *testing.T, c *pgx.Conn) {
			exec(t, c, "ALTER DEFAULT PRIVILEGES FOR ROLE aggro_render_console IN SCHEMA public GRANT SELECT ON TABLES TO aggro_render_api")
		}},
		{"busy fence", "fence-busy", func(t *testing.T, c *pgx.Conn) {
			exec(t, c, "UPDATE operations.platform_change_fence SET kind='repair',owner='test',token=token+1,started_at=clock_timestamp()")
		}},
		{"event trigger fails the drop", "sqlstate-P0001", func(t *testing.T, c *pgx.Conn) {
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
			applied, err := retire(c)
			if err == nil || applied {
				t.Fatal("unsafe retirement accepted", applied, err)
			}
			wantRefusal(t, err, tc.code)
			if tc.name == "busy fence" {
				exec(t, c, "UPDATE operations.platform_change_fence SET kind='',owner='',started_at=NULL")
			}
			assertPreState(t, c)
			// Dependent objects survive untouched.
			var dep bool
			if strings.HasPrefix(tc.code, "external-dependency") && tc.name != "outside view on console data" {
				if err := c.QueryRow(context.Background(), "SELECT to_regclass('operations.dep_t') IS NOT NULL").Scan(&dep); err != nil || !dep {
					t.Fatal("dependent table lost", err)
				}
			}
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
		wantRefusal(t, err, "owner-required")
		assertPreState(t, c)
	})
	t.Run("cancelled context", func(t *testing.T) {
		c := fixture(t)
		applyPre(t, c)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if applied, err := baseline.ApplyConsoleRetirement(ctx, c, true); err == nil || applied {
			t.Fatal("cancelled retirement accepted")
		} else {
			wantRefusal(t, err, "context-ended")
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
		} else {
			wantRefusal(t, err, "receipt-mismatch")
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
		} else {
			wantRefusal(t, err, "console-sessions-present")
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
	// A recreated console group must make verification refuse until dropped.
	exec(t, c, "CREATE ROLE aggro_render_console NOLOGIN")
	if err := baseline.VerifyForwardUpgrade(context.Background(), c); err == nil {
		t.Fatal("recreated console group admitted")
	}
	exec(t, c, "DROP ROLE aggro_render_console")
	if err := baseline.VerifyForwardUpgrade(context.Background(), c); err != nil {
		t.Fatal(err)
	}
}

func TestProvisionRetiredConsoleGroupIsIdempotentAndRefusesRetired(t *testing.T) {
	c := fixture(t)
	// An empty target has neither identity nor receipt table.
	for _, created := range []bool{true, false} {
		if got, err := baseline.ProvisionRetiredConsoleGroup(context.Background(), c); err != nil || got != created {
			t.Fatal(created, got, err)
		}
	}
	exec(t, c, "ALTER ROLE aggro_render_console LOGIN")
	if _, err := baseline.ProvisionRetiredConsoleGroup(context.Background(), c); err == nil {
		t.Fatal("unsafe existing group accepted")
	}
	exec(t, c, "DROP ROLE aggro_render_console")
	apply(t, c)
	_, err := baseline.ProvisionRetiredConsoleGroup(context.Background(), c)
	wantRefusal(t, err, "already-retired")
	var exists bool
	if err := c.QueryRow(context.Background(), "SELECT EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_render_console')").Scan(&exists); err != nil || exists {
		t.Fatal("retired database regained the group", err)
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
	if applied, err := baseline.ApplyCollectionTraitFacets(context.Background(), owner); err != nil || !applied {
		t.Fatal("non-superuser owner facet upgrade", applied, err)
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
	fresh := catalogFacts(t, c, false)
	c = fixture(t)
	productionPre(t, c)
	raw := os.Getenv("BASELINE_TEST_DATABASE_URL")
	u, _ := url.Parse(raw)
	env := []string{"PGHOST=127.0.0.1", "PGPORT=" + u.Port(), "PGUSER=" + u.User.Username(), "PGSSLMODE=disable", "PGGSSENCMODE=disable", "PGPASSFILE=/dev/null"}
	// CI clusters use password auth; never fall back to a password file.
	if password, ok := u.User.Password(); ok {
		env = append(env, "PGPASSWORD="+password)
	}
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
	if _, err = baseline.ProvisionRetiredConsoleGroup(context.Background(), target); err != nil {
		t.Fatal(err)
	}
	run("pg_restore", "--exit-on-error", "--no-owner", "--dbname=aggro_retire_restore", dump)
	if applied, err := retire(target); err != nil || !applied {
		t.Fatal("retire restored dump", applied, err)
	}
	if applied, err := baseline.ApplyCollectionTraitFacets(context.Background(), target); err != nil || !applied {
		t.Fatal("facet upgrade of restored dump", applied, err)
	}
	if applied, err := baseline.ApplyUTxORPCReclaim(context.Background(), target); err != nil || !applied {
		t.Fatal("reclaim upgrade of restored dump", applied, err)
	}
	if applied, err := baseline.InstallAssetsDeskNameIndex(context.Background(), target); err != nil || !applied {
		t.Fatal("desk index install", applied, err)
	}
	if applied, err := baseline.ApplyProviderFlexiblePlan(context.Background(), target); err != nil || !applied {
		t.Fatal("flexible plan upgrade of restored dump", applied, err)
	}
	if got := dumpNormalized(catalogFacts(t, target, false)); got != dumpNormalized(fresh) {
		t.Fatalf("restored catalog differs from fresh:\n%s", factsDiff(dumpNormalized(fresh), got))
	}
	if err := baseline.VerifyForwardUpgrade(context.Background(), target); err != nil {
		t.Fatal(err)
	}
}
