package provider

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
)

func TestBlockfrostRequiresWindowAndSharedReservationForEveryPath(t *testing.T) {
	for _, path := range []string{"/scripts/datum/" + strings.Repeat("a", 64) + "/cbor", "/scripts/test", "/epochs/latest/parameters", "/assets/test"} {
		t.Run(path, func(t *testing.T) {
			c := New(config.Config{Public: config.Public{Network: "mainnet"}, BlockfrostKey: "private"})
			var sent, reservations atomic.Int32
			c.HTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) { sent.Add(1); return fixtureHTTP(200, `{}`), nil })
			c.BlockfrostBudget = func(context.Context) (bool, error) { reservations.Add(1); return true, nil }
			var out any
			if err := c.Blockfrost(context.Background(), path, &out); !errors.Is(err, ErrBlockfrostDisabled) {
				t.Fatal(err)
			}
			// Direct Request must not bypass the gate either.
			if err := c.Request(context.Background(), "GET", "https://cardano-mainnet.blockfrost.io/api/v0"+path, "private", nil, &out, 1000); !errors.Is(err, ErrBlockfrostDisabled) {
				t.Fatal(err)
			}
			if sent.Load() != 0 || reservations.Load() != 0 {
				t.Fatal("disabled fallback performed work")
			}
			c.Config.BlockfrostFallbackUntil = time.Now().Add(time.Minute)
			if err := c.Blockfrost(context.Background(), path, &out); err != nil {
				t.Fatal(err)
			}
			if sent.Load() != 1 || reservations.Load() != 1 {
				t.Fatal("request was not charged")
			}
			c.Config.BlockfrostFallbackUntil = time.Now().Add(-time.Second)
			if err := c.Blockfrost(context.Background(), path, &out); !errors.Is(err, ErrBlockfrostDisabled) {
				t.Fatal(err)
			}
			c.Config.BlockfrostFallbackUntil = time.Now().Add(time.Minute)
			c.BlockfrostBudget = func(context.Context) (bool, error) { return false, nil }
			if err := c.Blockfrost(context.Background(), path, &out); !errors.Is(err, ErrBlockfrostBudget) {
				t.Fatal(err)
			}
			c.BlockfrostBudget = func(context.Context) (bool, error) { return true, errors.New("secret database failure") }
			if err := c.Blockfrost(context.Background(), path, &out); !errors.Is(err, ErrBlockfrostBudget) {
				t.Fatal(err)
			}
			c.BlockfrostBudget = nil
			if err := c.Blockfrost(context.Background(), path, &out); !errors.Is(err, ErrBlockfrostBudget) {
				t.Fatal(err)
			}
			if sent.Load() != 1 {
				t.Fatal("failed gate sent network traffic")
			}
		})
	}
}
func TestBlockfrostRateLimitIsNotRetriedAndReservationCanExpire(t *testing.T) {
	c := New(config.Config{Public: config.Public{Network: "mainnet"}, BlockfrostKey: "private", BlockfrostFallbackUntil: time.Now().Add(time.Minute)})
	calls := 0
	charged := 0
	c.BlockfrostBudget = func(context.Context) (bool, error) { charged++; return true, nil }
	c.HTTP.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) { calls++; return fixtureHTTP(429, `{}`), nil })
	var out any
	if err := c.Blockfrost(context.Background(), "/assets/test", &out); err == nil {
		t.Fatal("accepted429")
	}
	if calls != 1 || charged != 1 {
		t.Fatalf("429 amplified: %d/%d", calls, charged)
	}
	c.BlockfrostBudget = func(context.Context) (bool, error) {
		c.Config.BlockfrostFallbackUntil = time.Now().Add(-time.Second)
		return true, nil
	}
	if err := c.Blockfrost(context.Background(), "/assets/test", &out); !errors.Is(err, ErrBlockfrostDisabled) {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatal("expiry after reservation ignored")
	}
}

func TestUsageSummariesHaveBoundedLabelsAndNoSecrets(t *testing.T) {
	c := New(config.Config{KupoURL: "https://private-provider.fixture.invalid", KupoKey: "private-key"})
	c.Workload = "market-indexer"
	var output bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
	defer slog.SetDefault(old)
	for i := 0; i < 100; i++ {
		u, _ := url.Parse(c.Config.KupoURL + "/datums/" + strings.Repeat("a", 64))
		c.recordUsage(u, &http.Response{StatusCode: 403}, nil, time.Millisecond)
	}
	if len(c.usage.entries) != 1 {
		t.Fatal("labels not bounded")
	}
	c.FlushUsage()
	log := output.String()
	for _, secret := range []string{c.Config.KupoURL, c.Config.KupoKey, strings.Repeat("a", 64)} {
		if strings.Contains(log, secret) {
			t.Fatal("private data in log")
		}
	}
	if !strings.Contains(log, `"attempted_requests":100`) || !strings.Contains(log, `"result":"authentication"`) {
		t.Fatal(log)
	}
	if len(c.usage.entries) != 0 {
		t.Fatal("summary did not drain")
	}
}

func TestDirectBlockfrostHostsCannotBypassDisabledGate(t *testing.T) {
	c := New(config.Config{Public: config.Public{Network: "mainnet"}, BlockfrostKey: "private"})
	c.HTTP.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) { t.Fatal("disabled gate bypassed"); return nil, nil })
	for _, host := range []string{"CARDANO-MAINNET.BLOCKFROST.IO", "blockfrost.io", "cardano-preview.blockfrost.io"} {
		var out any
		if err := c.Request(context.Background(), "GET", "https://"+host+"/api/v0/epochs/latest/parameters", "private", nil, &out, 1000); !errors.Is(err, ErrBlockfrostDisabled) {
			t.Fatal(host, err)
		}
	}
}
