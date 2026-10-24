package config

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func runtimeBudget(t *testing.T) DatabaseRoleBudget {
	t.Helper()
	b := DatabaseRoleBudget{SchemaVersion: 1, InstanceConnectionName: "fixture-project:us-central1:fixture-sql", MaxConnections: 200, ReservedConnections: 4}
	for _, w := range []struct {
		name                    string
		pool, max, overlap, cap int
	}{{"api", 2, 8, 2, 32}, {"authorizer", 2, 2, 2, 8}, {"worker", 4, 2, 2, 16}, {"console", 2, 2, 2, 8}, {"collector", 1, 2, 2, 4}, {"controller", 2, 1, 2, 4}, {"migration", 1, 1, 1, 2}, {"operator", 1, 1, 1, 2}} {
		b.Roles = append(b.Roles, DatabaseRoleAllocation{Role: runtimeDatabaseRoles[w.name], ConnectionLimit: w.cap, Workloads: []DatabaseWorkloadAllocation{{Name: w.name, PoolSize: w.pool, MaxInstances: w.max, RevisionOverlap: w.overlap}}})
	}
	if err := b.Validate(); err != nil {
		t.Fatal(err)
	}
	return b
}
func budgetJSON(t *testing.T, b DatabaseRoleBudget) string {
	t.Helper()
	raw, err := json.Marshal(b)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
func cleanRuntimeEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{"PORT", "LISTEN", "K_SERVICE", "RUNTIME_PLATFORM", "DATABASE_CONNECTION_MODE", "CLOUD_SQL_INSTANCE_CONNECTION_NAME", "DATABASE_ROLE_BUDGET_JSON", "DATABASE_MAX_CONNECTIONS", "WORKER_DATABASE_MAX_CONNECTIONS", "RUNTIME_STARTUP_TIMEOUT_SECONDS", "HTTP_DRAIN_TIMEOUT_SECONDS"} {
		t.Setenv(k, "")
	}
}

func TestListenAddressPortAndLegacyCompatibility(t *testing.T) {
	for _, tc := range []struct{ port, listen, want string }{{"", "", ":8080"}, {"", "127.0.0.1:9090", "127.0.0.1:9090"}, {"", "[::1]:8081", "[::1]:8081"}, {"", "localhost:8443", "localhost:8443"}, {"9090", "", "0.0.0.0:9090"}, {"9090", ":9090", "0.0.0.0:9090"}, {"9090", "0.0.0.0:9090", "0.0.0.0:9090"}, {"08080", ":8080", "0.0.0.0:8080"}} {
		got, err := ListenAddress(tc.port, tc.listen, ":8080")
		if err != nil || got != tc.want {
			t.Fatalf("binding %+v: %q %v", tc, got, err)
		}
	}
	for _, tc := range []struct{ port, listen string }{{"0", ""}, {"65536", ""}, {" 8080", ""}, {"8e3", ""}, {"+8080", ""}, {"", "8080"}, {"", ":0"}, {"", "https://host:8080"}, {"8080", ":8081"}, {"8080", "127.0.0.1:8080"}, {"8080", "[::]:8080"}} {
		if _, err := ListenAddress(tc.port, tc.listen, ":8080"); err == nil {
			t.Fatalf("accepted conflicting/malformed binding %+v", tc)
		}
	}
}
func TestRuntimeDefaultsAndExplicitSharedPoolOverrides(t *testing.T) {
	cleanRuntimeEnv(t)
	for _, tc := range []struct {
		command string
		pool    int32
		drain   time.Duration
	}{{"api", 2, 35 * time.Second}, {"fee-authorizer", 2, 35 * time.Second}, {"worker", 4, 35 * time.Second}, {"admin", 2, 10 * time.Second}, {"migrate", 1, 35 * time.Second}, {"chain-check", 1, 35 * time.Second}} {
		c := Config{}
		if err := c.ConfigureRuntime(tc.command); err != nil || c.DatabaseMaxConnections != tc.pool || c.Runtime.DrainTimeout != tc.drain {
			t.Fatalf("defaults %s: %+v %v", tc.command, c, err)
		}
	}
	t.Setenv("DATABASE_MAX_CONNECTIONS", "3")
	c := Config{}
	if err := c.ConfigureRuntime("worker"); err != nil || c.DatabaseMaxConnections != 3 {
		t.Fatal("generic worker override", err)
	}
	t.Setenv("WORKER_DATABASE_MAX_CONNECTIONS", "4")
	if c.ConfigureRuntime("worker") == nil {
		t.Fatal("conflicting worker override accepted")
	}
}
func TestCloudRuntimeBudgetAndCollectorIsolation(t *testing.T) {
	cleanRuntimeEnv(t)
	b := runtimeBudget(t)
	t.Setenv("RUNTIME_PLATFORM", "cloud-run")
	t.Setenv("DATABASE_CONNECTION_MODE", "cloud-sql-connector")
	t.Setenv("CLOUD_SQL_INSTANCE_CONNECTION_NAME", b.InstanceConnectionName)
	t.Setenv("DATABASE_ROLE_BUDGET_JSON", budgetJSON(t, b))
	t.Setenv("PORT", "9091")
	c := Config{}
	if err := c.ConfigureRuntime("api"); err != nil || c.DatabaseMaxConnections != 2 || c.Listen != "0.0.0.0:9091" || c.Runtime.DrainTimeout != 7*time.Second {
		t.Fatalf("Cloud Run defaults: %+v %v", c, err)
	}
	t.Setenv("DATABASE_MAX_CONNECTIONS", "4")
	if err := c.ConfigureRuntime("collector", 1); err != nil || c.DatabaseMaxConnections != 1 || c.Runtime.Workload != "collector" {
		t.Fatalf("secondary collector inherited worker pool: %+v %v", c, err)
	}
	t.Setenv("DATABASE_MAX_CONNECTIONS", "")
	if c.ConfigureRuntime("controller") == nil {
		t.Fatal("controller pool was implicit")
	}
	t.Setenv("DATABASE_MAX_CONNECTIONS", "2")
	if err := c.ConfigureRuntime("controller"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HTTP_DRAIN_TIMEOUT_SECONDS", "9")
	if c.ConfigureRuntime("api") == nil {
		t.Fatal("shutdown exceeds platform signal bound")
	}
	t.Setenv("HTTP_DRAIN_TIMEOUT_SECONDS", "")
	c.DatabaseCA = "/tmp/legacy-ca"
	if c.ConfigureRuntime("api") == nil {
		t.Fatal("connector accepted legacy TLS override")
	}
}
func TestDatabaseBudgetStrictKeysCapacityAndOverlap(t *testing.T) {
	b := runtimeBudget(t)
	raw := budgetJSON(t, b)
	for _, bad := range []string{strings.Replace(raw, `"schemaVersion":1`, `"schemaVersion":1,"schemaVersion":1`, 1), strings.Replace(raw, `"schemaVersion"`, `"SchemaVersion"`, 1), strings.Replace(raw, `"roles"`, `"unknown"`, 1), raw + `{}`, strings.Repeat(" ", 32769)} {
		if _, err := ParseDatabaseRoleBudget(bad); err == nil {
			t.Fatal("ambiguous budget JSON accepted")
		}
	}
	if err := b.ValidateActualMaxConnections(300); err != nil {
		t.Fatal("safe upward capacity observation refused", err)
	}
	if b.ValidateActualMaxConnections(199) == nil {
		t.Fatal("unqualified lower SQL capacity accepted")
	}
	b.Roles[0].Workloads[0].RevisionOverlap = 1
	if b.Validate() == nil {
		t.Fatal("revision overlap omitted")
	}
	b = runtimeBudget(t)
	b.Roles[0].ConnectionLimit = 31
	if b.Validate() == nil {
		t.Fatal("role cannot cover overlap")
	}
	b = runtimeBudget(t)
	b.ReservedConnections = 150
	if b.Validate() == nil {
		t.Fatal("aggregate exceeds70percent")
	}
	b = runtimeBudget(t)
	b.Roles = b.Roles[:7]
	if b.Validate() == nil {
		t.Fatal("operator omitted from budget")
	}
}
func TestCloudRuntimeRefusesImplicitPlatformTargetAndRoleBudget(t *testing.T) {
	cleanRuntimeEnv(t)
	t.Setenv("K_SERVICE", "fixture-api")
	c := Config{}
	if c.ConfigureRuntime("api") == nil {
		t.Fatal("Cloud Run inferred a legacy fallback")
	}
	t.Setenv("RUNTIME_PLATFORM", "cloud-run")
	if c.ConfigureRuntime("api") == nil {
		t.Fatal("Cloud Run used direct TCP fallback")
	}
	t.Setenv("DATABASE_CONNECTION_MODE", "cloud-sql-connector")
	t.Setenv("CLOUD_SQL_INSTANCE_CONNECTION_NAME", "fixture-project:us-central1:fixture-sql")
	if c.ConfigureRuntime("api") == nil {
		t.Fatal("missing reviewed target budget accepted")
	}
}
