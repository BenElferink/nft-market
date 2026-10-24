package indexer

import (
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
)

func TestNativeOrderEventsRetainRawMultiassetTermsAndRepricing(t *testing.T) {
	policy := strings.Repeat("a", 56)
	amounts := []cardano.Asset{{Unit: policy, Quantity: "500"}, {Unit: policy + "41", Quantity: "17"}}
	ask := store.Document{"id": "native", "seller": "owner", "venue": "cnftio", "collectionPolicyId": policy, "asset": store.Document{"unit": policy + "42"}, "priceLovelace": "0", "priceAssets": amounts}
	if event := listingEvent(ask, "2026-10-22T00:00:00Z"); event == nil || !hasNativeConsideration(event["amountAssets"]) || event["amountLovelace"] != "0" {
		t.Fatal("native list event lost consideration", event)
	}
	next := store.Document{}
	for k, v := range ask {
		next[k] = v
	}
	next["id"] = "native-next"
	next["priceAssets"] = []cardano.Asset{{Unit: policy, Quantity: "501"}, {Unit: policy + "41", Quantity: "17"}}
	if sameMarketPrice(ask, next) {
		t.Fatal("native quantity change was treated as the same price")
	}
	events := EventsFromSpend(strings.Repeat("b", 64), time.Unix(1, 0), []store.Document{ask}, nil, []store.Document{next}, nil, nil, nil)
	if len(events) != 1 || events[0]["kind"] != "update-price" || !hasNativeConsideration(events[0]["amountAssets"]) || events[0]["previousAmountLovelace"] != nil {
		t.Fatal("native repricing omitted or shown as previous zero ADA", events)
	}
	offer := store.Document{"id": "native-offer", "venue": "cnftio", "policyId": policy, "kind": "collection", "amountLovelace": "0", "amountAssets": amounts}
	if event := bidEvent(offer, "2026-10-22T00:00:00Z"); event == nil || !hasNativeConsideration(event["amountAssets"]) {
		t.Fatal("native-only offer event omitted", event)
	}
	ask["recoveryOnly"], offer["recoveryOnly"] = true, true
	if listingEvent(ask, "2026-10-22T00:00:00Z") != nil || bidEvent(offer, "2026-10-22T00:00:00Z") != nil {
		t.Fatal("recovery-only metadata advertised a priced order")
	}
}
