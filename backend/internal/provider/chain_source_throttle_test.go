package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/store"
)

type throttleAdmission struct {
	AdmissionStore
	calls int
	fail  bool
}

func (a *throttleAdmission) ProviderCooldown(ctx context.Context, p store.AdmissionPort, d time.Duration) error {
	a.calls++
	deadline, ok := ctx.Deadline()
	if ctx.Err() != nil || !ok || time.Until(deadline) > 2*time.Second || time.Until(deadline) < time.Second || p.Provider != "utxorpc" || p.Network != "mainnet" || d != 30*time.Second {
		return errors.New("invalid cooldown boundary")
	}
	if a.fail {
		return errors.New("private-provider-key-canary")
	}
	return nil
}
func TestNativeQuotaFramePersistsCooldownOrFailsClosed(t *testing.T) {
	for _, kind := range []string{"quota", "storage-failure", "unknown-label", "outage"} {
		t.Run(kind, func(t *testing.T) {
			db := &throttleAdmission{fail: kind == "storage-failure"}
			c := New(config.Config{Public: config.Public{Network: "mainnet"}, UTxORPCURL: "https://example.invalid"})
			c.Admission = db
			label := "resource-exhausted"
			if kind == "unknown-label" {
				label = "private-provider-key-canary resource-exhausted"
			}
			if kind == "outage" {
				label = "unavailable"
			}
			raw, _ := json.Marshal(bridgeFrame{Error: label})
			s := &adderStream{client: c, encoder: json.NewEncoder(&bytes.Buffer{}), scanner: bufio.NewScanner(bytes.NewReader(raw))}
			_, err := s.exchange(context.Background(), bridgeCommand{Op: "next"})
			if err == nil || strings.Contains(err.Error(), "private-provider-key-canary") {
				t.Fatal("raw or missing failure", err)
			}
			if kind == "unknown-label" || kind == "outage" {
				if db.calls != 0 {
					t.Fatal("non-quota changed cooldown")
				}
				if (kind == "outage") != errors.Is(err, ErrChainSourceUnavailable) {
					t.Fatal(err)
				}
				return
			}
			if db.calls != 1 || errors.Is(err, ErrChainSourceUnavailable) || errors.Is(err, ErrChainSourceYield) {
				t.Fatal("quota became fallback/prefix", err, db.calls)
			}
			if kind == "storage-failure" {
				if !errors.Is(err, ErrAdmissionUnavailable) {
					t.Fatal("storage failure weakened", err)
				}
			} else {
				delay, ok := AdmissionRetryDelay(err)
				if !ok || delay != 30*time.Second {
					t.Fatal("missing fixed deferral", err)
				}
			}
		})
	}
}
