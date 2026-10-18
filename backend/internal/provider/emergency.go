package provider

import (
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

var ErrBlockfrostDisabled = errors.New("Blockfrost emergency fallback is disabled")
var ErrBlockfrostBudget = errors.New("Blockfrost emergency budget is unavailable or exhausted")

func (c *Client) BlockfrostEnabled() bool {
	return c.Config.BlockfrostKey != "" && time.Now().Before(c.Config.BlockfrostFallbackUntil)
}

type usageKey struct{ provider, operation, result string }
type usageValue struct {
	calls   int
	elapsed time.Duration
}
type usageSummary struct {
	sync.Mutex
	entries map[usageKey]usageValue
}

func (c *Client) recordUsage(u *url.URL, response *http.Response, err error, elapsed time.Duration) {
	name, op := "", "other"
	switch {
	case strings.HasSuffix(u.Hostname(), ".blockfrost.io"):
		name = "blockfrost"
	}
	// Compare origins without ever retaining private hosts or paths in metrics.
	for _, item := range []struct{ raw, name string }{{c.Config.KupoURL, "kupo"}, {c.Config.KoiosURL, "koios"}, {c.Config.OgmiosURL, "ogmios"}} {
		if item.raw == "" {
			continue
		}
		configured, e := url.Parse(HTTPURL(item.raw))
		if e == nil && configured.Host == u.Host {
			name = item.name
			break
		}
	}
	if name == "" {
		return
	}
	switch {
	case strings.Contains(u.Path, "/datums/"), strings.Contains(u.Path, "/scripts/datum/"), strings.HasSuffix(u.Path, "/datum_info"):
		op = "datum"
	case strings.Contains(u.Path, "/scripts/"):
		op = "script"
	case strings.Contains(u.Path, "/epochs/"):
		op = "protocol"
	case strings.Contains(u.Path, "/assets/"), strings.HasSuffix(u.Path, "/asset_info"):
		op = "metadata"
	case strings.Contains(u.Path, "/matches/"):
		op = "utxo"
	}
	result := "transport"
	if err == nil && response != nil {
		switch {
		case response.StatusCode < 300:
			result = "success"
		case response.StatusCode == 404:
			result = "missing"
		case response.StatusCode == 429:
			result = "rate_limited"
		case response.StatusCode == 401 || response.StatusCode == 403:
			result = "authentication"
		default:
			result = "upstream_error"
		}
	}
	c.usage.Lock()
	defer c.usage.Unlock()
	if c.usage.entries == nil {
		c.usage.entries = make(map[usageKey]usageValue)
	}
	k := usageKey{name, op, result}
	v := c.usage.entries[k]
	v.calls++
	v.elapsed += elapsed
	c.usage.entries[k] = v
}

// FlushUsage emits fixed-cardinality summaries using existing logging only.
func (c *Client) FlushUsage() {
	c.usage.Lock()
	entries := c.usage.entries
	c.usage.entries = nil
	c.usage.Unlock()
	for k, v := range entries {
		reason := "primary"
		if k.provider == "blockfrost" {
			reason = "operator_emergency"
		} else if k.provider == "koios" && k.operation == "datum" {
			reason = "kupo_unavailable"
		}
		slog.Info("provider usage", "workload", c.Workload, "provider", k.provider, "operation", k.operation, "fallback_reason", reason, "result", k.result, "attempted_requests", v.calls, "total_duration_ms", v.elapsed.Milliseconds())
	}
}
