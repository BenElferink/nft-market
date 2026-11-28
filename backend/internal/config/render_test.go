package config

import (
	"strconv"
	"testing"
)

func cleanRenderEnv(t *testing.T) {
	t.Helper()
	cleanEnv(t)
	for _, key := range []string{"RENDER", "GOOGLE_APPLICATION_CREDENTIALS", "RENDER_API_KEY", "RENDER_API_TOKEN", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_KMS_KEY_ARN", "FEE_AUTHORIZER_KMS_KEY_VERSION"} {
		t.Setenv(key, "")
	}
	t.Setenv("RUNTIME_PLATFORM", RuntimeRender)
	t.Setenv("DATABASE_CONNECTION_MODE", DatabaseRenderTLS)
	t.Setenv("PORT", "10000")
}

func TestRenderWorkloadIsolation(t *testing.T) {
	cleanRenderEnv(t)
	for _, command := range []string{"api", "broker", "fee-authorizer", "baseline", "backup"} {
		if err := (&Config{HistorySource: "adder"}).ConfigureRuntime(command); err != nil {
			t.Fatalf("%s: %v", command, err)
		}
	}
	for _, command := range []string{"worker", "capacity-controller", "chain-indexer", "market-indexer", "migrate", "admin-collector", "loyalty-activate", "admin", "console", "console-password-hash"} {
		if (&Config{}).ConfigureRuntime(command) == nil {
			t.Fatalf("legacy command %s accepted", command)
		}
	}
	for _, key := range []string{"OGMIOS_URL", "OGMIOS_API_KEY", "KUPO_URL", "KUPO_API_KEY", "BLOCKFROST_PROJECT_ID", "UTXORPC_URL", "UTXORPC_API_KEY", "AWS_KMS_KEY_ARN", "GOOGLE_APPLICATION_CREDENTIALS", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "RENDER_API_KEY", "RENDER_API_TOKEN"} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, "forbidden")
			if (&Config{}).ConfigureRuntime("api") == nil {
				t.Fatal("API accepted privileged setting")
			}
		})
	}
	t.Setenv("OGMIOS_API_KEY", "synthetic")
	if err := (&Config{HistorySource: "adder"}).ConfigureRuntime("broker"); err != nil {
		t.Fatal(err)
	}
	if (&Config{}).ConfigureRuntime("fee-authorizer") == nil {
		t.Fatal("authorizer accepted direct provider credential")
	}
}

func TestRenderRequiresExplicitRuntimeAndPort(t *testing.T) {
	cleanRenderEnv(t)
	t.Setenv("PORT", "")
	if (&Config{}).ConfigureRuntime("api") == nil {
		t.Fatal("missing HTTP port accepted")
	}
	t.Setenv("RENDER", "true")
	t.Setenv("RUNTIME_PLATFORM", "")
	if (&Config{}).ConfigureRuntime("api") == nil {
		t.Fatal("implicit Render runtime accepted")
	}
}

func TestRenderPoolCapsIncludeDeploymentOverlap(t *testing.T) {
	for command, maximum := range map[string]int32{"api": APIDatabaseMaxConnections, "broker": 4, "fee-authorizer": 2, "baseline": 1, "backup": 1} {
		t.Run(command, func(t *testing.T) {
			cleanRenderEnv(t)
			t.Setenv("DATABASE_MAX_CONNECTIONS", strconv.Itoa(int(maximum)))
			if err := (&Config{HistorySource: "adder"}).ConfigureRuntime(command); err != nil {
				t.Fatal(err)
			}
			t.Setenv("DATABASE_MAX_CONNECTIONS", strconv.Itoa(int(maximum+1)))
			if err := (&Config{HistorySource: "adder"}).ConfigureRuntime(command); err == nil {
				t.Fatal("accepted pool above overlap allocation")
			}
			t.Setenv("DATABASE_MAX_CONNECTIONS", "")
			if err := (&Config{HistorySource: "adder"}).ConfigureRuntime(command, maximum+1); err == nil {
				t.Fatal("fixed pool override bypassed overlap allocation")
			}
		})
	}
}

func TestRenderBrokerRequiresBlinkIngestion(t *testing.T) {
	cleanRenderEnv(t)
	for _, source := range []string{"", "ogmios", "kupo"} {
		if err := (&Config{HistorySource: source}).ConfigureRuntime("broker"); err == nil {
			t.Fatalf("Render broker accepted legacy ingestion %q", source)
		}
	}
	if err := (&Config{HistorySource: "adder"}).ConfigureRuntime("broker"); err != nil {
		t.Fatal(err)
	}
}
