package provider

import (
	"context"
	"errors"
	"fmt"
	"github.com/benelferink/nft-market/backend/internal/config"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestOgmiosHandshakeStatusIsUsefulAndSecretSafe(t *testing.T) {
	for _, status := range []int{400, 401, 403, 429, 503} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
				fmt.Fprint(w, "private upstream response with secret")
			}))
			defer server.Close()
			c := New(config.Config{OgmiosURL: server.URL + "/credential?key=secret", OgmiosKey: "secret"})
			session, err := c.Connect(WithPublicBudget(context.Background()))
			var got HTTPError
			if session != nil || !errors.As(err, &got) || got.Status != status {
				t.Fatal(session, err)
			}
			if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), server.URL) || c.publicBudget.active.Load() != 0 {
				t.Fatal("unsafe handshake diagnostic or leaked admission", err)
			}
		})
	}
}

func TestOgmios429CooldownIsSharedBoundedAndCancelable(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1); w.WriteHeader(429) }))
	defer server.Close()
	c := New(config.Config{OgmiosURL: server.URL})
	if _, err := c.Connect(context.Background()); err == nil {
		t.Fatal("rejected handshake accepted")
	}
	c.handshakeMu.Lock()
	remaining := time.Until(c.handshakeAfter)
	c.handshakeMu.Unlock()
	if remaining <= 0 || remaining > 30*time.Second {
		t.Fatal("cooldown not bounded", remaining)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err := c.Connect(WithPublicBudget(ctx)); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if requests.Load() != 1 || c.publicBudget.active.Load() != 0 {
		t.Fatal("cooldown dialed or leaked admission", requests.Load())
	}
	// Test expiry with a short gate, without sleeping through the production delay.
	c.handshakeMu.Lock()
	c.handshakeAfter = time.Now().Add(30 * time.Millisecond)
	c.handshakeMu.Unlock()
	if _, err := c.Connect(context.Background()); err == nil || requests.Load() != 2 {
		t.Fatal("expired cooldown did not retry", err, requests.Load())
	}
}

func TestPublicHandshakeCooldownStillReservesEightOperationLimit(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1); w.WriteHeader(429) }))
	defer server.Close()
	c := New(config.Config{OgmiosURL: server.URL})
	c.handshakeAfter = time.Now().Add(time.Minute)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 8)
	for i := 0; i < 8; i++ {
		go func() { _, err := c.Connect(WithPublicBudget(ctx)); done <- err }()
	}
	deadline := time.Now().Add(time.Second)
	for c.publicBudget.active.Load() != 8 {
		if time.Now().After(deadline) {
			t.Fatal("cooldown did not reserve eight public slots", c.publicBudget.active.Load())
		}
		time.Sleep(time.Millisecond)
	}
	ninth, stop := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer stop()
	if _, err := c.Connect(WithPublicBudget(ninth)); !errors.Is(err, ErrPublicBudget) {
		t.Fatal("ninth waiting public operation accepted", err)
	}
	cancel()
	for i := 0; i < 8; i++ {
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	}
	if c.publicBudget.active.Load() != 0 || requests.Load() != 0 {
		t.Fatal("cancel leaked admission or dialed", c.publicBudget.active.Load(), requests.Load())
	}
	c.publicBudget.mu.Lock()
	calls := c.publicBudget.calls
	c.publicBudget.mu.Unlock()
	if calls != 0 {
		t.Fatal("canceled cooldown spent upstream quota", calls)
	}
}
