package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
)

// Exercise the actual cooldown and complete identity proof rather than a retry
// counter alone: a successful upgrade must still authenticate the exact point.
func TestIdentityAdmissionRetriesOnlyInternal429(t *testing.T) {
	for _, scenario := range []string{"recovers", "exhausted", "wrong intersection", "public", "canceled", "unauthorized", "unavailable", "transport", "wrong network"} {
		t.Run(scenario, func(t *testing.T) {
			t.Parallel()
			hash := strings.Repeat("ab", 32)
			var upgrades, proofs atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/checkpoints" {
					fmt.Fprintf(w, `[{"slot_no":100,"header_hash":%q}]`, hash)
					return
				}
				if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
					magic := uint32(764824073)
					if scenario == "wrong network" {
						magic = 1
					}
					fmt.Fprintf(w, `{"result":{"networkMagic":%d}}`, magic)
					return
				}
				if r.Header.Get("dmtr-api-key") != "fixture-secret" {
					t.Error("identity upgrade lost authentication")
				}
				n := upgrades.Add(1)
				if scenario == "unauthorized" {
					w.WriteHeader(http.StatusForbidden)
					return
				}
				if scenario == "unavailable" {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				if scenario == "transport" {
					conn, _, err := w.(http.Hijacker).Hijack()
					if err == nil {
						conn.Close()
					}
					return
				}
				if n == 1 || (scenario == "recovers" && n == 2) || scenario == "exhausted" {
					w.WriteHeader(http.StatusTooManyRequests)
					fmt.Fprint(w, "private admission response fixture-secret")
					return
				}
				socket, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer socket.CloseNow()
				_, raw, err := socket.Read(r.Context())
				if err != nil {
					return
				}
				var request store.Document
				if err = json.Unmarshal(raw, &request); err != nil {
					t.Error(err)
					return
				}
				if request["method"] != "findIntersection" {
					t.Error("identity retry changed operation", request["method"])
					return
				}
				proofs.Add(1)
				pointHash := hash
				if scenario == "wrong intersection" {
					pointHash = strings.Repeat("cd", 32)
				}
				socket.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"id": request["id"], "result": store.Document{"intersection": store.Document{"slot": 100, "id": pointHash}}}))
			}))
			defer server.Close()
			c := New(config.Config{Public: config.Public{Network: "mainnet", NetworkMagic: 764824073}, KupoURL: server.URL, OgmiosURL: server.URL, OgmiosKey: "fixture-secret"})
			duration := 75 * time.Second
			if scenario == "canceled" {
				duration = 100 * time.Millisecond
			}
			ctx, cancel := context.WithTimeout(context.Background(), duration)
			defer cancel()
			if scenario == "public" {
				ctx = WithPublicBudget(ctx)
			}
			started := time.Now()
			err := c.Verify(ctx, nil)
			elapsed := time.Since(started)
			var status HTTPError
			switch scenario {
			case "recovers":
				if err != nil || upgrades.Load() != 3 || proofs.Load() != 1 || c.verifiedAt.IsZero() || elapsed < 59*time.Second {
					t.Fatal("admission did not recover through authenticated proof/cooldown", err, upgrades.Load(), proofs.Load(), elapsed)
				}
				if err = c.Verify(ctx, nil); err != nil || upgrades.Load() != 3 {
					t.Fatal("successful verification was not cached", err, upgrades.Load())
				}
			case "exhausted":
				if !errors.As(err, &status) || status.Status != 429 || upgrades.Load() != 3 || elapsed < 59*time.Second {
					t.Fatal("persistent rejection did not stop after bounded cooldowns", err, upgrades.Load(), elapsed)
				}
			case "wrong intersection":
				if err == nil || upgrades.Load() != 2 || proofs.Load() != 1 {
					t.Fatal("invalid identity was retried or accepted", err, upgrades.Load(), proofs.Load())
				}
			case "public":
				if !errors.As(err, &status) || status.Status != 429 || upgrades.Load() != 1 || elapsed > 5*time.Second {
					t.Fatal("public verification inherited internal retries", err, upgrades.Load(), elapsed)
				}
			case "canceled":
				if !errors.Is(err, context.DeadlineExceeded) || upgrades.Load() != 1 {
					t.Fatal("canceled cooldown redialed or lost deadline", err, upgrades.Load())
				}
			case "unauthorized":
				if !errors.As(err, &status) || status.Status != 403 || upgrades.Load() != 1 {
					t.Fatal("authorization rejection retried", err, upgrades.Load())
				}
			case "unavailable":
				if !errors.As(err, &status) || status.Status != 503 || upgrades.Load() != 1 {
					t.Fatal("non429 upgrade rejection retried", err, upgrades.Load())
				}
			case "transport":
				if err == nil || errors.As(err, &status) || upgrades.Load() != 1 {
					t.Fatal("transport error retried", err, upgrades.Load())
				}
			case "wrong network":
				if err == nil || upgrades.Load() != 0 {
					t.Fatal("wrong network reached identity upgrade", err, upgrades.Load())
				}
			}
			if scenario != "recovers" && (!c.verifiedAt.IsZero() || err == nil) {
				t.Fatal("failed identity cached or accepted", err, c.verifiedAt)
			}
			if err != nil && (strings.Contains(err.Error(), "fixture-secret") || strings.Contains(err.Error(), server.URL)) {
				t.Fatal("identity admission leaked upstream response or URL", err)
			}
			if c.publicBudget.active.Load() != 0 {
				t.Fatal("identity admission leaked public slot", c.publicBudget.active.Load())
			}
		})
	}
}
