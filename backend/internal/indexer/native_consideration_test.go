package indexer

import (
	"math/big"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
)

func TestNativeEconomicTotalCanExceedOneOutputWord64(t *testing.T) {
	d, proof := orderEventFixture(t)
	m := d["marketOrder"].(cardano.MarketOrderManifest)
	unit := strings.Repeat("aa", 28)
	maximum := "18446744073709551615"
	m.Obligations = []cardano.MarketOrderObligation{
		{PayoutIndex: 0, Address: m.RefundAddress, Exact: cardano.MarketOrderValue{Lovelace: "0", Assets: []cardano.Asset{{Unit: unit, Quantity: maximum}}}},
		{PayoutIndex: 1, Address: m.RefundAddress, Exact: cardano.MarketOrderValue{Lovelace: "0", Assets: []cardano.Asset{{Unit: unit, Quantity: maximum}}}},
	}
	payments, err := cardano.ResolveMarketOrderPayments(m, nil)
	if err != nil || len(payments) != 2 || payments[0].Value.Assets[0].Quantity != maximum || payments[1].Value.Assets[0].Quantity != maximum {
		t.Fatal("per-output bounds changed", payments, err)
	}
	d["marketOrder"] = m
	proof.PriceLovelace = "0"
	proof.PriceAssets = []cardano.Asset{{Unit: unit, Quantity: "36893488147419103230"}}
	event := aggregateSpendEvent("tx", "stamp", d, proof, false)
	if event["kind"] != "sale" || !validNativeConsideration(proof.PriceAssets) || store.String(event, "amountLovelace") != "0" {
		t.Fatal("valid separate outputs lost aggregate economic consideration", event)
	}
	m.Source.Value.Assets[0].Quantity = "18446744073709551616"
	if cardano.ValidateMarketOrderManifest(m) == nil {
		t.Fatal("aggregate price widened actual source quantity")
	}
	m.Source.Value.Assets[0].Quantity = "3"
	m.Obligations[0].Exact.Lovelace = "18446744073709551616"
	if _, err = cardano.ResolveMarketOrderPayments(m, nil); err == nil {
		t.Fatal("aggregate price widened the first output's requested ADA")
	}
}

func TestNativeEconomicTotalsStayCanonicalDistinctAndBounded(t *testing.T) {
	unit := strings.Repeat("aa", 28)
	if !validNativeConsideration([]cardano.Asset{{Unit: unit, Quantity: maxNativeEconomicQuantity.String()}}) {
		t.Fatal("maximum bounded aggregate rejected")
	}
	tooLarge := new(big.Int).Add(new(big.Int).Set(maxNativeEconomicQuantity), big.NewInt(1)).String()
	for _, raw := range []string{"0", "-1", "+1", "01", "1.0", " 1", strings.Repeat("9", 100000), tooLarge} {
		if validNativeConsideration([]cardano.Asset{{Unit: unit, Quantity: raw}}) {
			t.Fatal("malformed or oversized aggregate accepted", raw[:min(len(raw), 24)])
		}
	}
	if validNativeConsideration([]cardano.Asset{{Unit: unit, Quantity: "1"}, {Unit: unit, Quantity: "2"}}) {
		t.Fatal("duplicate aggregate units accepted")
	}
	if validNativeConsideration([]cardano.Asset{{Unit: strings.ToUpper(unit), Quantity: "1"}}) {
		t.Fatal("noncanonical aggregate unit accepted")
	}
	assets := make([]cardano.Asset, 257)
	for i := range assets {
		assets[i] = cardano.Asset{Unit: unit + strings.Repeat("00", i%33), Quantity: "1"}
	}
	if validNativeConsideration(assets) {
		t.Fatal("aggregate asset count bound lost")
	}
}
