package indexer

import (
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
)

func TestEmptyNameNFTOfferAcceptanceEvents(t *testing.T) {
	policy := strings.Repeat("a", 56)
	for _, venue := range []string{"aggro", "jpg-v2", "jamonbread"} {
		for _, kind := range []string{"asset", "collection"} {
			t.Run(venue+"/"+kind, func(t *testing.T) {
				offer := store.Document{"id": "empty-name", "venue": venue, "kind": kind, "policyId": policy, "offeror": "offeror", "amountLovelace": "50000000"}
				if kind == "asset" {
					offer["assetName"] = ""
				}
				outputs := []TxOutput{{Address: "offeror", Lovelace: big.NewInt(2000000), Units: []string{policy}}}
				proofs := map[string]SpendEvidence{"empty-name": {Action: "accept", Unit: policy}}
				events := EventsFromSpend(strings.Repeat("b", 64), time.Unix(100, 0), nil, []store.Document{offer}, nil, nil, outputs, nil, proofs)
				if len(events) != 1 || events[0]["kind"] != "accept" || events[0]["unit"] != policy || events[0]["amountLovelace"] != "50000000" {
					t.Fatalf("empty-name acceptance lost: %#v", events)
				}
				if kind == "asset" && offerUnit(offer) != policy {
					t.Fatal("empty-name asset offer lost its exact target")
				}
				// NFT movement alone cannot manufacture acceptance without the
				// independently authenticated script settlement evidence.
				unproven := EventsFromSpend(strings.Repeat("b", 64), time.Unix(100, 0), nil, []store.Document{offer}, nil, nil, outputs, nil)
				if len(unproven) != 1 || unproven[0]["kind"] == "accept" {
					t.Fatalf("unproven movement became acceptance: %#v", unproven)
				}
			})
		}
	}
}

func TestAssetOfferCannotFallbackToCollectionTarget(t *testing.T) {
	policy := strings.Repeat("a", 56)
	for _, name := range []any{nil, 1, "0", "zz"} {
		offer := store.Document{"id": "malformed", "venue": "jpg-v2", "kind": "asset", "policyId": policy, "assetName": name, "offeror": "offeror", "amountLovelace": "50000000"}
		outputs := []TxOutput{{Address: "offeror", Lovelace: big.NewInt(2000000), Units: []string{policy + "01"}}}
		proofs := map[string]SpendEvidence{"malformed": {Action: "accept", Unit: policy + "01"}}
		events := EventsFromSpend(strings.Repeat("b", 64), time.Unix(100, 0), nil, []store.Document{offer}, nil, nil, outputs, nil, proofs)
		if offerUnit(offer) != "" || len(events) != 1 || events[0]["kind"] == "accept" {
			t.Fatalf("malformed asset target became a collection fill: %#v", events)
		}
	}
}
