package config

import (
	"testing"
	"time"
)

func TestProviderAdmissionDefaultsToFreeAndCannotSilentlyUpgrade(t *testing.T) {
	cleanEnv(t)
	c, e := Load()
	if e != nil {
		t.Fatal(e)
	}
	p := c.ProviderAdmission
	if !p.Required || p.KupoRPS != 5 || p.UTxORPCRPS != 5 || p.SessionHold != 8*time.Second || p.ReconnectGrace != 2*time.Second {
		t.Fatalf("wrong Free admission defaults: %+v", p)
	}
	for _, tc := range []struct{ key, value string }{{"PROVIDER_PLAN", "flexible"}, {"KUPO_REQUESTS_PER_SECOND", "20"}, {"UTXORPC_REQUESTS_PER_SECOND", "20"}, {"PROVIDER_SESSION_HOLD_MS", "8001"}, {"PROVIDER_RECONNECT_GRACE_MS", "0"}, {"PROVIDER_ADMISSION_QUEUE_WAIT_MS", "15001"}} {
		t.Run(tc.key, func(t *testing.T) {
			cleanEnv(t)
			t.Setenv(tc.key, tc.value)
			if _, e := Load(); e == nil {
				t.Fatal("unsafe provider admission configuration accepted")
			}
		})
	}
	t.Setenv("KUPO_REQUESTS_PER_SECOND", "3")
	c, e = Load()
	if e != nil || c.ProviderAdmission.KupoRPS != 3 {
		t.Fatal("operator could not lower request budget", e)
	}
}
