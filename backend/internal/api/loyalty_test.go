package api

import (
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
)

func TestLoyaltyRejectsInvalidIdentityAndAmbiguousOperationsBeforeDependencies(t *testing.T) {
	s := Server{Config: config.Config{Public: config.Public{Network: "mainnet"}}}
	cases := []struct {
		body string
		fn   operation
	}{
		{`{"wallet":{"changeAddress":"not-an-address"}}`, s.loyaltyChallenge},
		{`{"wallet":{"changeAddress":"not-an-address"}}`, s.loyaltySummary},
		{`{"challengeId":"bad","signature":"","key":""}`, s.loyaltyVerify},
		{`{"wallet":{"changeAddress":"x"}}`, s.loyaltyQuote},
		{`{"wallet":{"changeAddress":"x"},"intent":{"kind":"list","venue":"aggro","aggroService":true,"build":{"action":"list","items":[]}},"operation":{"action":"publish"}}`, s.loyaltyQuote},
		{`{"wallet":{"changeAddress":"x"},"operation":{"action":"initialize"}}`, s.loyaltyQuote},
		{`{"wallet":{"changeAddress":"x"},"intent":{"kind":"list","venue":"aggro","aggroService":true,"build":{"action":"list","items":[]}}}`, s.loyaltyQuote},
		{`{"wallet":{"changeAddress":"x"},"intent":{"kind":"list","venue":"aggro","aggroService":true,"build":{"action":"list","items":[{"unit":"` + strings.Repeat("a", 56) + `01","priceLovelace":"1"},{"unit":"` + strings.Repeat("a", 56) + `01","priceLovelace":"1"}]}}}`, s.loyaltyQuote},
	}
	for _, tc := range cases {
		r := httptest.NewRequest("POST", "/loyalty/quote", strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/json")
		_, err := tc.fn(r)
		publicStatus(t, err, 400)
	}
}

func TestLoyaltyQuoteClockUsesCurrentSlotThroughEmptyBlockGap(t *testing.T) {
	instant := time.Now().UTC().Truncate(time.Second).Add(999 * time.Millisecond)
	slot, err := provider.CurrentSlot("mainnet", instant)
	if err != nil {
		t.Fatal(err)
	}
	clock := provider.ChainContext{Network: "mainnet", Slot: strconv.FormatInt(slot, 10), BlockSlot: strconv.FormatInt(slot-20, 10), UnixTimeMS: strconv.FormatInt(instant.UnixMilli(), 10)}
	got, at, err := loyaltyQuoteClock(clock, "mainnet")
	if err != nil || got != slot || !at.Equal(instant) {
		t.Fatalf("current quote clock lost: slot=%d at=%v err=%v", got, at, err)
	}
	clock.Slot = strconv.FormatInt(slot-20, 10)
	if _, _, err = loyaltyQuoteClock(clock, "mainnet"); err == nil {
		t.Fatal("block tip substituted for current clock")
	}
	clock.Slot = strconv.FormatInt(slot, 10)
	if _, _, err = loyaltyQuoteClock(clock, "preview"); err == nil {
		t.Fatal("cross-network quote clock accepted")
	}
	clock.UnixTimeMS = "invalid"
	if _, _, err = loyaltyQuoteClock(clock, "mainnet"); err == nil {
		t.Fatal("malformed clock accepted")
	}
}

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
			publicStatus(t, err, tc.status)
		}
	}
	// The public boundary and private quote share the count of explicit new asks.
	body := `{"wallet":{"changeAddress":"x"},"intent":{"kind":"migrate","venue":"aggro","aggroService":true,"build":{"action":"migrate","items":[` + strings.TrimSuffix(strings.Repeat(`{"unit":"`+strings.Repeat("a", 56)+`01","priceLovelace":"1"},`, 11), ",") + `]}}}`
	_, err := s.loyaltyQuote(httptest.NewRequest("POST", "/loyalty/quote", strings.NewReader(body)))
	publicStatus(t, err, 400)
}
