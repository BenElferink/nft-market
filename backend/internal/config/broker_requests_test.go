package config

import "testing"

func requestsEnvironment(t *testing.T) {
	t.Helper()
	standbyEnvironment(t)
	t.Setenv("BROKER_MODE", BrokerRequests)
	t.Setenv("OGMIOS_URL", "wss://provider.invalid")
	t.Setenv("KUPO_URL", "https://kupo.invalid")
}

func TestRenderBrokerRequestsPreservesNativeQualification(t *testing.T) {
	requestsEnvironment(t)
	c, err := LoadForWorkload("broker")
	if err != nil {
		t.Fatal(err)
	}
	if c.BrokerMode != BrokerRequests || c.Activation.MarketIsLive || !c.ProviderAdmission.Required || c.UTxORPCOriginalCBOR || c.UTxORPCMeteringVerified {
		t.Fatal("request mode changed admission or activation")
	}
	if ValidateChainSource(&c) == nil {
		t.Fatal("request mode waived source construction qualification")
	}
	for _, mode := range []string{"", BrokerActive} {
		t.Setenv("BROKER_MODE", mode)
		if _, err := LoadForWorkload("broker"); err == nil {
			t.Fatal("active source admitted without qualification")
		}
	}
}

func TestRenderBrokerRequestsRejectsUnsafeConfiguration(t *testing.T) {
	for _, tc := range []struct{ key, value string }{
		{"RUNTIME_PLATFORM", ""}, {"DATABASE_CONNECTION_MODE", ""}, {"MARKET_IS_LIVE", "true"},
		{"HISTORY_SOURCE", "ogmios"}, {"OGMIOS_URL", ""}, {"KUPO_URL", ""},
		{"OGMIOS_URL", "https://user:secret@provider.invalid"}, {"KUPO_URL", "https://kupo.invalid?key=secret"},
		{"AWS_ACCESS_KEY_ID", "forbidden"}, {"PROVIDER_PLAN", "paid"}, {"BROKER_MODE", "requests "},
	} {
		t.Run(tc.key+tc.value, func(t *testing.T) {
			requestsEnvironment(t)
			t.Setenv(tc.key, tc.value)
			if _, err := LoadForWorkload("broker"); err == nil {
				t.Fatal("unsafe request mode admitted")
			}
		})
	}
	for _, command := range []string{"api", "fee-authorizer", "admin", "worker", "operator", "backup", "baseline"} {
		t.Run(command, func(t *testing.T) {
			requestsEnvironment(t)
			if _, err := LoadForWorkload(command); err == nil {
				t.Fatal("request mode admitted outside broker")
			}
		})
	}
}
