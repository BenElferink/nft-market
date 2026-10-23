package feeauthorizer

import (
	"errors"
	"github.com/benelferink/nft-market/backend/internal/config"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestLoyaltyQuoteCountsSourceOrdersInsteadOfFocusedUnits(t *testing.T) {
	s := Server{Config: config.Config{Public: config.Public{Network: "mainnet"}}}
	first := `{"asset":{"unit":"` + strings.Repeat("a", 56) + `01"},"utxo":{"txHash":"` + strings.Repeat("b", 64) + `","index":0}}`
	second := strings.Replace(first, strings.Repeat("b", 64), strings.Repeat("c", 64), 1)
	for _, action := range []string{"buy", "unlist"} {
		for _, tc := range []struct {
			rows   string
			status int
		}{{first + "," + second, 503}, {first + "," + first, 400}} {
			body := `{"wallet":{"changeAddress":"x"},"intent":{"kind":"` + action + `","venue":"aggro","aggroService":true,"build":{"action":"` + action + `","listings":[` + tc.rows + `]}}}`
			_, err := s.loyaltyQuote(httptest.NewRequest("POST", "/loyalty/quote", strings.NewReader(body)))
			var public publicError
			if !errors.As(err, &public) || public.Status != tc.status {
				t.Fatalf("%s: got %v, want status %d", action, err, tc.status)
			}
		}
	}
	// The public boundary and private quote share the count of explicit new asks.
	body := `{"wallet":{"changeAddress":"x"},"intent":{"kind":"migrate","venue":"aggro","aggroService":true,"build":{"action":"migrate","items":[` + strings.TrimSuffix(strings.Repeat(`{"unit":"`+strings.Repeat("a", 56)+`01","priceLovelace":"1"},`, 11), ",") + `]}}}`
	_, err := s.loyaltyQuote(httptest.NewRequest("POST", "/loyalty/quote", strings.NewReader(body)))
	var public publicError
	if !errors.As(err, &public) || public.Status != 400 {
		t.Fatalf("migration exceeded creation cap: %v", err)
	}
}
