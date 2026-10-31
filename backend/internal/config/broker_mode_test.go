package config

import (
	"os"
	"path/filepath"
	"testing"
)

func standbyEnvironment(t *testing.T) {
	t.Helper()
	cleanRenderEnv(t)
	t.Setenv("BROKER_MODE", BrokerStandby)
	t.Setenv("HISTORY_SOURCE", "adder")
	t.Setenv("MARKET_IS_LIVE", "false")
}

func TestRenderBrokerStandbyLoadsWithoutProviderOrQualification(t *testing.T) {
	standbyEnvironment(t)
	c, err := LoadForWorkload("broker")
	if err != nil {
		t.Fatal(err)
	}
	if c.BrokerMode != BrokerStandby || c.Runtime.Workload != "worker" || c.Activation.MarketIsLive || c.UTxORPCOriginalCBOR || c.UTxORPCMeteringVerified {
		t.Fatal("standby altered activation or source qualification")
	}
	if c.UTxORPCURL != "" || c.OgmiosURL != "" || c.KupoURL != "" {
		t.Fatal("standby invented provider endpoints")
	}
	if ValidateChainSource(&c) == nil {
		t.Fatal("direct source validation accepted unqualified standby configuration")
	}
	if _, err := Load(); err == nil {
		t.Fatal("workload-free loader accepted standby bypass")
	}
}

func TestRenderBrokerStandbyRejectsUnsafeScopeAndActivation(t *testing.T) {
	for _, command := range []string{"api", "fee-authorizer", "admin", "baseline", "backup", "operator", "console-password-hash", "worker", "unknown"} {
		t.Run(command, func(t *testing.T) {
			standbyEnvironment(t)
			if _, err := LoadForWorkload(command); err == nil {
				t.Fatal("standby admitted outside broker")
			}
			t.Setenv("BROKER_MODE", BrokerActive)
			if _, err := LoadForWorkload(command); err == nil {
				t.Fatal("explicit active mode admitted outside broker")
			}
		})
	}
	for _, tc := range []struct{ key, value string }{
		{"RUNTIME_PLATFORM", ""}, {"RUNTIME_PLATFORM", "legacy"},
		{"DATABASE_CONNECTION_MODE", ""}, {"MARKET_IS_LIVE", "true"},
		{"HISTORY_SOURCE", "ogmios"}, {"BROKER_MODE", "standby "},
		{"BROKER_MODE", "unknown"}, {"AWS_ACCESS_KEY_ID", "forbidden"},
	} {
		t.Run(tc.key+"="+tc.value, func(t *testing.T) {
			standbyEnvironment(t)
			t.Setenv(tc.key, tc.value)
			if _, err := LoadForWorkload("broker"); err == nil {
				t.Fatal("unsafe standby configuration admitted")
			}
		})
	}
}

func TestRenderBrokerActiveStillRequiresNativeQualification(t *testing.T) {
	for _, mode := range []string{"", BrokerActive} {
		t.Run("mode="+mode, func(t *testing.T) {
			standbyEnvironment(t)
			t.Setenv("BROKER_MODE", mode)
			if _, err := LoadForWorkload("broker"); err == nil {
				t.Fatal("active broker admitted unqualified source")
			}
			path := filepath.Join(t.TempDir(), "bridge")
			if err := os.WriteFile(path, []byte("synthetic executable fixture"), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("ADDER_BRIDGE_PATH", path)
			t.Setenv("UTXORPC_URL", "https://provider.invalid")
			t.Setenv("UTXORPC_ORIGINAL_CBOR_VERIFIED", "true")
			if _, err := LoadForWorkload("broker"); err == nil {
				t.Fatal("native bytes alone waived metering qualification")
			}
			t.Setenv("UTXORPC_METERING_VERIFIED", "true")
			c, err := LoadForWorkload("broker")
			if err != nil || c.BrokerMode != BrokerActive {
				t.Fatal("qualified active configuration rejected", err)
			}
		})
	}
}
