package indexer

import (
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
)

func TestTokenRiotNativeConsiderationEvents(t *testing.T) {
	unit, payment := strings.Repeat("a", 56)+"01", strings.Repeat("b", 56)
	listing := store.Document{"id": "native", "venue": "tokenriot", "seller": "seller", "priceLovelace": "0", "nativePrice": cardano.NativePrice{PolicyID: payment, Name: "", Quantity: "9007199254740993"}, "asset": store.Document{"unit": unit}, "collectionPolicyId": unit[:56]}
	output := []TxOutput{{Address: "buyer", Lovelace: big.NewInt(2000000), Units: []string{unit}}}
	assets := []cardano.Asset{{Unit: payment, Quantity: "9007199254740993"}}
	for _, test := range []struct {
		name, price string
		assets      []cardano.Asset
		sale        bool
	}{{"native", "0", assets, true}, {"missing", "0", nil, false}, {"malformed", "0", []cardano.Asset{{Unit: payment, Quantity: "0"}}, false}, {"duplicate", "0", append(append([]cardano.Asset{}, assets...), assets...), false}, {"noncanonical", "0", []cardano.Asset{{Unit: payment, Quantity: "01"}}, false}, {"mixed", "2000000", assets, true}} {
		t.Run(test.name, func(t *testing.T) {
			events := EventsFromSpend(strings.Repeat("c", 64), time.Unix(10, 0), []store.Document{listing}, nil, nil, nil, output, nil, map[string]SpendEvidence{"native": {Action: "buy", Unit: unit, PriceLovelace: test.price, PriceAssets: test.assets}})
			var moved store.Document
			for _, event := range events {
				if event["kind"] == "sale" || event["kind"] == "unlist" {
					moved = event
				}
			}
			if moved == nil || (moved["kind"] == "sale") != test.sale {
				t.Fatal("native proof classification", events)
			}
			if test.sale {
				if moved["amountLovelace"] != test.price || moved["amountAssets"] == nil {
					t.Fatal("native price converted or lost", moved)
				}
			}
		})
	}
}

func TestTokenRiotNativePriceChangeAndPairedSaleSuppression(t *testing.T) {
	unit, payment := strings.Repeat("a", 56)+"01", strings.Repeat("b", 56)
	old := store.Document{"id": "old", "venue": "tokenriot", "seller": "seller", "priceLovelace": "0", "nativePrice": cardano.NativePrice{PolicyID: payment, Name: "", Quantity: "100"}, "asset": store.Document{"unit": unit}, "collectionPolicyId": unit[:56]}
	next := store.Document{}
	for k, v := range old {
		next[k] = v
	}
	next["id"] = "next"
	next["nativePrice"] = cardano.NativePrice{PolicyID: payment, Name: "", Quantity: "101"}
	events := EventsFromSpend(strings.Repeat("c", 64), time.Unix(10, 0), []store.Document{old}, nil, []store.Document{next}, nil, nil, nil)
	if len(events) != 1 || events[0]["kind"] != "update-price" || events[0]["nativePrice"] == nil {
		t.Fatal("zero ADA hid raw token price change", events)
	}
	offer := store.Document{"id": "offer", "venue": "tokenriot", "kind": "asset", "policyId": unit[:56], "assetName": unit[56:], "offeror": "buyer", "amountLovelace": "2000000"}
	proofs := map[string]SpendEvidence{"old": {Action: "offer-source", Unit: unit}, "offer": {Action: "accept", Unit: unit, PriceLovelace: "2000000", PriceAssets: []cardano.Asset{{Unit: payment, Quantity: "500"}}}}
	events = EventsFromSpend(strings.Repeat("c", 64), time.Unix(10, 0), []store.Document{old}, []store.Document{offer}, nil, nil, []TxOutput{{Address: "buyer", Lovelace: big.NewInt(2000000), Units: []string{unit}}}, nil, proofs)
	if len(events) != 1 || events[0]["kind"] != "accept" || events[0]["amountAssets"] == nil {
		t.Fatal("pair duplicated sale or lost offered Value", events)
	}
}
