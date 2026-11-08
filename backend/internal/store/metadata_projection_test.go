package store

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestMetadataDocumentScannerPreservesOnlyNestedNumbers(t *testing.T) {
	var got Document
	raw := `{"slot":7,"metadata":{"large":9007199254740993,"missing":null,"nested":[false,{"x":1.25}],"huge":1e400,"tiny":1e-400}}`
	if err := ScanDocument(&got).Scan([]byte(raw)); err != nil {
		t.Fatal(err)
	}
	if _, ok := got["slot"].(float64); !ok {
		t.Fatal("root decoding changed")
	}
	m := got["metadata"].(map[string]any)
	if m["large"] != json.Number("9007199254740993") || m["missing"] != nil || m["huge"] != json.Number("1e400") || m["tiny"] != json.Number("1e-400") {
		t.Fatal(m)
	}
	// Ordinary root decoding keeps its existing float64 behavior and failures.
	if ScanDocument(&got).Scan(`{"slot":1e400,"metadata":{"valid":7}}`) == nil {
		t.Fatal("ordinary root number behavior changed")
	}
	if err := ScanDocument(&got).Scan(`{"slot":7,"other":{"number":1.25},"metadata":null}`); err != nil || got["slot"] != float64(7) || got["other"].(map[string]any)["number"] != float64(1.25) || got["metadata"] != nil {
		t.Fatal("ordinary fields or metadata null changed", got, err)
	}
	if err := ScanDocument(&got).Scan(nil); err != nil || got != nil {
		t.Fatal("SQL null changed")
	}
	if ScanDocument(&got).Scan(`{"metadata":`) == nil {
		t.Fatal("malformed document accepted")
	}
}

func TestMetadataProjectionPreservesSemanticTreeAndIdentityPG18(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	policy := strings.Repeat("a", 56)
	metadata := Document{"name": "Publisher name", "traits": Document{"color": "green"}, "custom": []any{nil, true, json.Number("9007199254740993"), Document{"nullable": nil}}, "asset": Document{"quantity": "999", "unit": "forged"}, "seller": "forged", "priceLovelace": "999"}
	// JSONB accepts numbers outside float64's range. Use JSONB's decimal
	// representation so whole-tree equality also checks exact SQL roundtrips.
	metadata["huge"] = json.Number("1" + strings.Repeat("0", 400))
	metadata["tiny"] = json.Number("0." + strings.Repeat("0", 399) + "1")
	traits := []Document{{"trait": "color", "value": "green"}}
	for _, name := range []string{"01", "02"} {
		if err := UpsertAsset(ctx, db.Pool, Document{"unit": policy + name, "quantity": "1", "name": "Actual " + name, "image": "ipfs://safe", "metadata": metadata, "traits": traits}); err != nil {
			t.Fatal(err)
		}
	}
	listing := Document{"id": "metadata-listing", "chain": "cardano", "venue": "aggro", "asset": Document{"unit": policy + "01", "policyId": policy, "assetName": "01", "quantity": "1"}, "collectionPolicyId": policy, "priceLovelace": "42", "seller": "actual-seller", "name": "stale", "metadata": Document{"stale": true}}
	if err := UpsertListing(ctx, db.Pool, listing, "metadata"); err != nil {
		t.Fatal(err)
	}
	refresh(t, db, policy)
	check := func(label string, d Document) {
		t.Helper()
		if string(JSON(d["metadata"])) != string(JSON(metadata)) {
			t.Fatalf("%s metadata changed: %s", label, JSON(d["metadata"]))
		}
		if String(d, "seller") == "forged" || String(d, "priceLovelace") == "999" || String(d, "name") == "Publisher name" {
			t.Fatal("publisher metadata escaped namespace", label)
		}
	}
	for _, name := range []string{"01", "02"} {
		unit := policy + name
		asset, err := db.Asset(ctx, unit)
		if err != nil {
			t.Fatal(err)
		}
		check("direct", asset)
		var reread Document
		if err := db.Pool.QueryRow(ctx, `SELECT body FROM assets WHERE chain='cardano' AND unit=$1`, unit).Scan(ScanDocument(&reread)); err != nil {
			t.Fatal(err)
		}
		if err := UpsertAsset(ctx, db.Pool, reread); err != nil {
			t.Fatal(err)
		}
		page, err := db.AssetPage(ctx, unit)
		if err != nil {
			t.Fatal(err)
		}
		check("asset-page", page["resolved"].(map[string]any)["listing"].(map[string]any))
	}
	batch, err := db.ResolveAssets(ctx, []string{policy + "01", policy + "02"})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range batch["listings"].([]Document) {
		check("batch", d)
	}
	desk, err := db.Desk(ctx, policy, 20, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(desk["listings"].([]Document)) != 2 {
		t.Fatal("desk fixture missing")
	}
	for _, d := range desk["listings"].([]Document) {
		check("desk", d)
	}
	browse, err := db.BrowseDesk(ctx, policy, BrowseOptions{Limit: 20, View: "assets"})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range browse["listings"].([]Document) {
		check("browse", d)
	}
	recent, err := db.RecentListings(ctx, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(recent) != 1 {
		t.Fatal("recent fixture missing")
	}
	check("recent", recent[0])
	feed, err := db.MarketFeedPage(ctx, "listings", FeedPageOptions{Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(feed.Items) != 1 {
		t.Fatal("feed fixture missing")
	}
	check("feed", feed.Items[0])
	// JSON metadata remains separate from the derived public facet rows.
	if string(JSON(recent[0]["traits"])) != string(JSON(traits)) {
		t.Fatal("public AssetTrait rows changed")
	}
	if String(recent[0], "seller") != "actual-seller" || String(recent[0], "priceLovelace") != "42" {
		t.Fatal("market identity/economics changed")
	}
}
