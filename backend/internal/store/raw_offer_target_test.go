package store

import (
	"context"
	"strings"
	"testing"
)

func rawTargetOfferFixture(unit string, wildcard bool) Document {
	ref := Document{"txHash": strings.Repeat("c", 64), "index": 0}
	profile := "jpg-v2-swap"
	id := profile + ":" + strings.Repeat("c", 64) + "#0"
	exact := Document{"lovelace": "0", "assets": []Document{{"unit": unit, "quantity": "7"}}}
	row := Document{"payoutIndex": 0, "address": "maker", "exact": exact}
	if wildcard {
		exact["assets"] = []Document{}
		row["wildcards"] = []Document{{"policyId": unit[:56], "quantity": "3"}}
	}
	manifest := Document{"version": 1, "orderId": id, "profile": profile, "network": "mainnet", "source": Document{"ref": ref, "address": "source", "datumHash": strings.Repeat("d", 64), "value": Document{"lovelace": "100000000"}}, "makerAuthority": strings.Repeat("e", 56), "refundAddress": "maker", "offered": []Document{}, "obligations": []Document{row}}
	return Document{"id": id, "chain": "cardano", "venue": "jpg-v2", "utxo": ref, "kind": "asset", "policyId": unit[:56], "assetName": unit[56:], "amountLovelace": "100000000", "offeror": "maker", "marketProfile": profile, "marketAddress": "source", "marketOrder": manifest}
}
func TestRawOfferTargetResolvesWithoutInventingGlobalSupply(t *testing.T) {
	unit := strings.Repeat("a", 56) + "41"
	for _, kind := range []string{"missing", "metadata-unknown", "wildcard", "empty-name"} {
		t.Run(kind, func(t *testing.T) {
			db, ctx := catalogDB(t), context.Background()
			target := unit
			if kind == "empty-name" {
				target = unit[:56]
			}
			offer := rawTargetOfferFixture(target, kind == "wildcard")
			if kind == "metadata-unknown" {
				if e := UpsertAsset(ctx, db.Pool, Document{"unit": target, "name": "Known metadata", "quantity": nil}); e != nil {
					t.Fatal(e)
				}
			}
			if e := UpsertOffer(ctx, db.Pool, offer, "raw-target"); e != nil {
				t.Fatal(e)
			}
			page, e := db.AssetPage(ctx, target)
			if e != nil {
				t.Fatal(e)
			}
			resolved, ok := page["resolved"].(Document)
			if !ok {
				t.Fatal("requested target lost without catalog supply", page)
			}
			stub := resolved["listing"].(Document)
			asset := stub["asset"].(Document)
			if resolved["listed"] != false || stub["seller"] != "" || stub["marketOrder"] != nil || asset["unit"] != target {
				t.Fatal("raw target manufactured a source ask", resolved)
			}
			if _, present := asset["quantity"]; present {
				t.Fatal("requested quantity became global supply", asset)
			}
			offers := page["catalog"].(Document)["offers"].([]Document)
			if len(offers) != 1 || MarketOrderDocument(offers[0]) == nil {
				t.Fatal("original offer authority was lost", offers)
			}
		})
	}
}
func TestRawOfferTargetDoesNotResolveStaleSourceOrUnrelatedUnit(t *testing.T) {
	unit := strings.Repeat("a", 56) + "41"
	offer := rawTargetOfferFixture(unit, false)
	offer["utxo"] = Document{"txHash": strings.Repeat("c", 64), "index": 1}
	if rawOfferTargetStub(unit, []Document{offer}) != nil {
		t.Fatal("stale source projection created raw target")
	}
	offer = rawTargetOfferFixture(unit, false)
	if rawOfferTargetStub(strings.Repeat("b", 56)+"41", []Document{offer}) != nil {
		t.Fatal("unrelated unit created raw target")
	}
}
