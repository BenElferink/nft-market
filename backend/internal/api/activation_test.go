package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/config"
)

func TestInactivePublicConfigDoesNotRequireChainAndNeverAdvertisesTrading(t *testing.T) {
	s := Server{Config: config.Config{Public: config.Public{Network: "mainnet", TradingAvailable: true, Release: &config.Release{ID: "installed"}}}}
	value, err := s.publicConfig(httptest.NewRequest("GET", "/config", nil))
	if err != nil {
		t.Fatal(err)
	}
	c := value.(config.Public)
	if c.TradingAvailable || c.Release == nil {
		t.Fatal("inactive config must retain release and deny trading")
	}
}

func TestInactiveAPIBlocksSubmissionButPreservesPassiveAndWalletOperations(t *testing.T) {
	calls := 0
	s := Server{Authorizer: feeCallerFunc(func(context.Context, string, any) (json.RawMessage, error) {
		calls++
		return json.RawMessage(`{}`), nil
	})}
	for _, fn := range []operation{s.submitTransaction, s.submitRegistry} {
		_, err := fn(httptest.NewRequest("POST", "/", strings.NewReader(`{}`)))
		publicStatus(t, err, 503)
	}
	if calls != 0 {
		t.Fatal("inactive submission reached authorizer")
	}
	for _, fn := range []operation{s.validateTransaction, s.validateRegistry, s.prepareTransaction, s.holderVerify} {
		_, err := fn(httptest.NewRequest("POST", "/", strings.NewReader(`{}`)))
		if err != nil {
			t.Fatalf("passive/wallet operation was blocked: %v", err)
		}
	}
	if calls != 4 {
		t.Fatalf("passive/wallet operations forwarded %d times", calls)
	}
	s.Config.Activation.MarketIsLive = true
	if _, err := s.submitTransaction(httptest.NewRequest("POST", "/", strings.NewReader(`{}`))); err != nil || calls != 5 {
		t.Fatalf("enabled API did not forward: %v", err)
	}
}
