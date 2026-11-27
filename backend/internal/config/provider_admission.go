package config

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"time"
)

// ProviderAdmission can lower the selected plan's limits. A paid tier is an
// explicit operator decision (PROVIDER_PLAN) and is never selected by
// autoscaling or retries.
type ProviderAdmission struct {
	Required bool
	// Plan is "free" (the default: one Ogmios connection) or "flexible"
	// (Demeter Flexible: five concurrent Ogmios connections, #365).
	Plan           string
	KupoRPS        int
	UTxORPCRPS     int
	QueueWait      time.Duration
	SessionHold    time.Duration
	ReconnectGrace time.Duration
}

// FlexibleOgmiosConnections is Demeter Flexible's concurrent Ogmios
// connection limit per key.
const FlexibleOgmiosConnections = 5

// FlexibleRequestsPerSecond is Demeter Flexible's Kupo and UTxO RPC request
// rate per key.
const FlexibleRequestsPerSecond = 20

// OgmiosConnections is the plan's concurrent Ogmios connection limit.
func (p ProviderAdmission) OgmiosConnections() int {
	if p.Plan == "flexible" {
		return FlexibleOgmiosConnections
	}
	return 1
}

func (p ProviderAdmission) Defaults() ProviderAdmission {
	if p.Plan == "" {
		p.Plan = "free"
	}
	if p.KupoRPS == 0 {
		p.KupoRPS = 5
	}
	if p.UTxORPCRPS == 0 {
		p.UTxORPCRPS = 5
	}
	if p.QueueWait == 0 {
		p.QueueWait = 12 * time.Second
	}
	if p.SessionHold == 0 {
		p.SessionHold = 8 * time.Second
	}
	if p.ReconnectGrace == 0 {
		p.ReconnectGrace = 2 * time.Second
	}
	return p
}
func (c *Config) loadProviderAdmission() error {
	plan := strings.TrimSpace(os.Getenv("PROVIDER_PLAN"))
	if plan != "" && plan != "free" && plan != "flexible" {
		return errors.New("PROVIDER_PLAN must be free or flexible")
	}
	p := c.ProviderAdmission
	if plan != "" {
		p.Plan = plan
	}
	p = p.Defaults()
	p.Required = true
	// Demeter Flexible allows twenty Kupo and UTxO RPC requests per second
	// (#365); Free allows five. The default stays five on both plans.
	maxRPS := 5
	if p.Plan == "flexible" {
		maxRPS = FlexibleRequestsPerSecond
	}
	for _, item := range []struct {
		name   string
		target *int
		max    int
	}{
		{"KUPO_REQUESTS_PER_SECOND", &p.KupoRPS, maxRPS}, {"UTXORPC_REQUESTS_PER_SECOND", &p.UTxORPCRPS, maxRPS},
	} {
		if raw := os.Getenv(item.name); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 1 || n > item.max {
				return errors.New(item.name + " must be 1 through " + strconv.Itoa(item.max) + " on the " + p.Plan + " plan")
			}
			*item.target = n
		}
	}
	for _, item := range []struct {
		name     string
		target   *time.Duration
		min, max int
	}{
		{"PROVIDER_ADMISSION_QUEUE_WAIT_MS", &p.QueueWait, 50, 15000},
		{"PROVIDER_SESSION_HOLD_MS", &p.SessionHold, 100, 8000},
		{"PROVIDER_RECONNECT_GRACE_MS", &p.ReconnectGrace, 2000, 5000},
	} {
		if raw := os.Getenv(item.name); raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < item.min || n > item.max {
				return errors.New("invalid " + item.name)
			}
			*item.target = time.Duration(n) * time.Millisecond
		}
	}
	c.ProviderAdmission = p
	c.UTxORPCURL, c.UTxORPCKey = os.Getenv("UTXORPC_URL"), os.Getenv("UTXORPC_API_KEY")
	c.AdderBridgePath = os.Getenv("ADDER_BRIDGE_PATH")
	c.UTxORPCKeyHeader = env("UTXORPC_KEY_HEADER", "dmtr-api-key")
	c.UTxORPCOriginalCBOR = os.Getenv("UTXORPC_ORIGINAL_CBOR_VERIFIED") == "true"
	c.UTxORPCMeteringVerified = os.Getenv("UTXORPC_METERING_VERIFIED") == "true"
	return nil
}
