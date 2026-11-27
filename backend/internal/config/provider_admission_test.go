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
	if !p.Required || p.Plan != "free" || p.OgmiosConnections() != 1 || p.KupoRPS != 5 || p.UTxORPCRPS != 5 || p.SessionHold != 8*time.Second || p.ReconnectGrace != 2*time.Second {
		t.Fatalf("wrong Free admission defaults: %+v", p)
	}
	for _, tc := range []struct{ key, value string }{{"PROVIDER_PLAN", "growth"}, {"PROVIDER_PLAN", "Flexible"}, {"KUPO_REQUESTS_PER_SECOND", "20"}, {"UTXORPC_REQUESTS_PER_SECOND", "20"}, {"PROVIDER_SESSION_HOLD_MS", "8001"}, {"PROVIDER_RECONNECT_GRACE_MS", "0"}, {"PROVIDER_ADMISSION_QUEUE_WAIT_MS", "15001"}} {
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

// Demeter Flexible (#365) is an explicit operator choice: five concurrent
// Ogmios connections, every other limit unchanged.
func TestProviderAdmissionAcceptsFlexibleOgmiosConnections(t *testing.T) {
	cleanEnv(t)
	t.Setenv("PROVIDER_PLAN", "flexible")
	c, e := Load()
	if e != nil {
		t.Fatal(e)
	}
	p := c.ProviderAdmission
	if p.Plan != "flexible" || p.OgmiosConnections() != 5 || p.KupoRPS != 5 || p.UTxORPCRPS != 5 || p.SessionHold != 8*time.Second {
		t.Fatalf("wrong Flexible admission: %+v", p)
	}
}

// Flexible raises the Kupo and UTxO RPC ceiling to twenty requests per second;
// Free keeps five, and the default stays five on both.
func TestProviderAdmissionFlexibleRequestRates(t *testing.T) {
	for _, tc := range []struct {
		plan, rps string
		ok        bool
	}{{"flexible", "15", true}, {"flexible", "20", true}, {"flexible", "21", false}, {"free", "6", false}, {"", "6", false}, {"free", "5", true}} {
		t.Run(tc.plan+"/"+tc.rps, func(t *testing.T) {
			cleanEnv(t)
			if tc.plan != "" {
				t.Setenv("PROVIDER_PLAN", tc.plan)
			}
			t.Setenv("KUPO_REQUESTS_PER_SECOND", tc.rps)
			t.Setenv("UTXORPC_REQUESTS_PER_SECOND", tc.rps)
			c, e := Load()
			if (e == nil) != tc.ok {
				t.Fatal("request rate acceptance", e)
			}
			if tc.ok && (c.ProviderAdmission.KupoRPS == 0 || c.ProviderAdmission.KupoRPS != c.ProviderAdmission.UTxORPCRPS) {
				t.Fatal("rate not applied", c.ProviderAdmission)
			}
		})
	}
	cleanEnv(t)
	t.Setenv("PROVIDER_PLAN", "flexible")
	if c, e := Load(); e != nil || c.ProviderAdmission.KupoRPS != 5 || c.ProviderAdmission.UTxORPCRPS != 5 {
		t.Fatal("Flexible changed the default rate", e)
	}
}
