package config

import (
	"errors"
	"testing"
)

func TestActivationDefaultsOffAndRejectsMalformedValues(t *testing.T) {
	for _, raw := range []string{"", "false", "true", "TRUE", "1", "yes", " false", "true\n"} {
		t.Run(raw, func(t *testing.T) {
			cleanEnv(t)
			t.Setenv("MARKET_IS_LIVE", raw)
			c, err := Load()
			valid := raw == "" || raw == "false" || raw == "true"
			if (err == nil) != valid {
				t.Fatalf("value %q error=%v", raw, err)
			}
			if !valid {
				return
			}
			if c.Activation.MarketIsLive != (raw == "true") || c.Public.TradingAvailable {
				t.Fatal("activation or public readiness was inferred")
			}
			if errors.Is(c.Activation.RequireLive(), ErrMarketInactive) != (raw != "true") {
				t.Fatal("incorrect activation gate")
			}
		})
	}
	if !errors.Is((Activation{}).RequireLive(), ErrMarketInactive) {
		t.Fatal("zero value allows mutation")
	}
}
