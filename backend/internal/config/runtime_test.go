package config

import (
	"testing"
	"time"
)

func cleanRuntimeEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{"PORT", "LISTEN", "K_SERVICE", "RUNTIME_PLATFORM", "DATABASE_CONNECTION_MODE", "CLOUD_SQL_INSTANCE_CONNECTION_NAME", "DATABASE_ROLE_BUDGET_JSON", "DATABASE_MAX_CONNECTIONS", "WORKER_DATABASE_MAX_CONNECTIONS", "RUNTIME_STARTUP_TIMEOUT_SECONDS", "HTTP_DRAIN_TIMEOUT_SECONDS"} {
		t.Setenv(k, "")
	}
}
func TestListenAddressPortBinding(t *testing.T) {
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

func TestRuntimeRequiresExplicitRenderMode(t *testing.T) {
	cleanRuntimeEnv(t)
	for _, platform := range []string{"", "legacy", "cloud-run"} {
		t.Setenv("RUNTIME_PLATFORM", platform)
		if (&Config{}).ConfigureRuntime("api") == nil {
			t.Fatal("retired or implicit runtime accepted")
		}
	}
}
func TestRuntimePoolOverridesAndTimeoutBounds(t *testing.T) {
	cleanRenderEnv(t)
	for _, tc := range []struct {
		command string
		pool    int32
		drain   time.Duration
	}{{"api", 2, 35 * time.Second}, {"fee-authorizer", 2, 35 * time.Second}, {"broker", 4, 35 * time.Second}, {"baseline", 1, 35 * time.Second}, {"operator", 1, 35 * time.Second}, {"backup", 1, 35 * time.Second}} {
		c := Config{HistorySource: "adder"}
		if err := c.ConfigureRuntime(tc.command); err != nil || c.DatabaseMaxConnections != tc.pool || c.Runtime.DrainTimeout != tc.drain {
			t.Fatal(tc.command, c, err)
		}
	}
	t.Setenv("DATABASE_MAX_CONNECTIONS", "3")
	c := Config{HistorySource: "adder"}
	if err := c.ConfigureRuntime("broker"); err != nil || c.DatabaseMaxConnections != 3 {
		t.Fatal(err)
	}
	t.Setenv("WORKER_DATABASE_MAX_CONNECTIONS", "4")
	if c.ConfigureRuntime("broker") == nil {
		t.Fatal("conflicting broker pool accepted")
	}
	t.Setenv("DATABASE_MAX_CONNECTIONS", "")
	t.Setenv("WORKER_DATABASE_MAX_CONNECTIONS", "")
	if err := c.ConfigureRuntime("broker", 1); err != nil || c.DatabaseMaxConnections != 1 {
		t.Fatal("bounded observer pool", err)
	}
	for _, key := range []string{"RUNTIME_STARTUP_TIMEOUT_SECONDS", "HTTP_DRAIN_TIMEOUT_SECONDS"} {
		t.Setenv(key, "121")
		if c.ConfigureRuntime("api") == nil {
			t.Fatal("unbounded timeout accepted")
		}
		t.Setenv(key, "")
	}
}

func TestRetiredConsoleWorkloadHasNoRuntime(t *testing.T) {
	for _, command := range []string{"admin", "console", "console-password-hash"} {
		if got := RuntimeWorkload(command); got != "" {
			t.Fatalf("%s maps to workload %q", command, got)
		}
	}
	if RuntimeWorkload("api") == "" {
		t.Fatal("supported workload lost")
	}
}
