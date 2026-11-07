package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/config"
)

func TestInactiveProviderDeniesEverySubmissionBoundaryBeforeIO(t *testing.T) {
	c := New(config.Config{OgmiosURL: "https://provider.invalid"})
	ctx := context.Background()
	_, err := c.Submit(ctx, "00")
	if !errors.Is(err, config.ErrMarketInactive) {
		t.Fatal(err)
	}
	if err := c.RPC(ctx, "submitTransaction", nil, nil); !errors.Is(err, config.ErrMarketInactive) {
		t.Fatal(err)
	}
	if err := c.Request(ctx, http.MethodPost, c.Config.OgmiosURL, "", map[string]any{"method": "submitTransaction"}, nil, 100); !errors.Is(err, config.ErrMarketInactive) {
		t.Fatal(err)
	}
	for _, session := range []*Session{{client: c}, {}} {
		if err := session.CallInto(ctx, "submitTransaction", nil, nil); !errors.Is(err, config.ErrMarketInactive) {
			t.Fatal(err)
		}
		if _, _, err := session.CallSized(ctx, "submitTransaction", nil); !errors.Is(err, config.ErrMarketInactive) {
			t.Fatal(err)
		}
	}
	// Read-only RPC keeps its ordinary dependency error rather than activation denial.
	c.Config.OgmiosURL = ""
	if err := c.RPC(ctx, "queryNetwork/tip", nil, nil); err == nil || errors.Is(err, config.ErrMarketInactive) {
		t.Fatalf("passive query gated: %v", err)
	}
}

func TestExplicitActivationPreservesProviderSubmission(t *testing.T) {
	calls := 0
	hash := strings.Repeat("a", 64)
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["method"] != "submitTransaction" {
			t.Errorf("wrong RPC: %v %v", body, err)
		}
		json.NewEncoder(w).Encode(map[string]any{"result": map[string]any{"transaction": map[string]any{"id": hash}}})
	}))
	defer peer.Close()
	c := New(config.Config{Activation: config.Activation{MarketIsLive: true}, OgmiosURL: peer.URL})
	got, err := c.Submit(context.Background(), "00")
	if err != nil || got != hash || calls != 1 {
		t.Fatalf("enabled dispatch: hash=%s calls=%d err=%v", got, calls, err)
	}
}
