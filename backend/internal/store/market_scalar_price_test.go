package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func scalarPriceAsk() Document {
	d := marketMembersFixture()
	m := d["marketOrder"].(Document)
	asset := Document{"unit": strings.Repeat("a", 56) + "01", "quantity": "1"}
	m["offered"] = []Document{asset}
	m["source"].(Document)["value"] = Document{"lovelace": "3000000", "assets": []Document{asset}}
	m["obligations"] = []Document{{"payoutIndex": 0, "address": "seller", "exact": Document{"lovelace": "11000000"}}}
	return d
}
func scalarPriceCopy(d Document) Document {
	var out Document
	_ = json.Unmarshal(JSON(d), &out)
	return out
}
func scalarPriceManifest(d Document) map[string]any { return d["marketOrder"].(map[string]any) }
func scalarPriceScope(t *testing.T, db *DB, d Document, want bool) {
	t.Helper()
	var got bool
	if err := db.Pool.QueryRow(context.Background(), `SELECT market_order_scalar_nft_price($1::jsonb)`, JSON(d)).Scan(&got); err != nil || got != want {
		t.Fatalf("scalar price=%v want=%v error=%v document=%s", got, want, err, JSON(d))
	}
}

func TestMarketOrderScalarPriceRequiresBothContractualSingletonAndCatalogSupply(t *testing.T) {
	db := catalogDB(t)
	p := strings.Repeat("a", 56)
	d := scalarPriceAsk()
	scalarPriceScope(t, db, d, false)
	catalogAsset(t, db, p, "01", "100", "Fungible", "", 1)
	scalarPriceScope(t, db, d, false)
	catalogAsset(t, db, p, "01", "1", "Singleton", "", 1)
	scalarPriceScope(t, db, d, true)
	for _, tc := range []struct {
		name   string
		change func(Document)
	}{
		{"native-consideration", func(d Document) {
			scalarPriceManifest(d)["obligations"].([]any)[0].(map[string]any)["exact"].(map[string]any)["assets"] = []Document{{"unit": p + "02", "quantity": "1"}}
		}},
		{"native-price", func(d Document) { d["nativePrice"] = Document{"policyId": p, "quantity": "1"} }},
		{"mixed-price", func(d Document) { d["priceAssets"] = []Document{{"unit": p + "02", "quantity": "1"}} }},
		{"recovery", func(d Document) { d["recoveryOnly"] = true }},
		{"two-offered", func(d Document) {
			scalarPriceManifest(d)["offered"] = []Document{{"unit": p + "01", "quantity": "1"}, {"unit": p + "02", "quantity": "1"}}
		}},
		{"raw-quantity", func(d Document) { scalarPriceManifest(d)["offered"].([]any)[0].(map[string]any)["quantity"] = "2" }},
		{"source-quantity", func(d Document) {
			scalarPriceManifest(d)["source"].(map[string]any)["value"].(map[string]any)["assets"].([]any)[0].(map[string]any)["quantity"] = "2"
		}},
		{"wrong-source", func(d Document) {
			scalarPriceManifest(d)["source"].(map[string]any)["ref"].(map[string]any)["index"] = 4
		}},
		{"missing-version", func(d Document) { delete(scalarPriceManifest(d), "version") }},
		{"malformed-offered", func(d Document) { scalarPriceManifest(d)["offered"] = "wrong" }},
		{"wrong-price", func(d Document) { d["priceLovelace"] = "1" }},
		{"two-traded", func(d Document) {
			d["members"] = []Document{{"unit": p + "01", "quantity": "1"}, {"unit": p + "02", "quantity": "1"}}
		}},
		{"wrong-traded", func(d Document) { d["members"] = []Document{{"unit": p + "02", "quantity": "1"}} }},
		{"traded-multiple", func(d Document) { d["members"] = []Document{{"unit": p + "01", "quantity": "2"}} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := scalarPriceCopy(d)
			tc.change(changed)
			scalarPriceScope(t, db, changed, false)
		})
	}
	// Incidental source assets are refunded by named-asset protocols and are not
	// part of the offered/traded NFT or its nominal economic price.
	incidental := scalarPriceCopy(d)
	value := scalarPriceManifest(incidental)["source"].(map[string]any)["value"].(map[string]any)
	value["assets"] = append(value["assets"].([]any), Document{"unit": p + "02", "quantity": "7"})
	scalarPriceScope(t, db, incidental, true)
	for _, wildcard := range []bool{false, true} {
		offer := rawTargetOfferFixture(p+"01", wildcard)
		row := offer["marketOrder"].(Document)["obligations"].([]Document)[0]
		if wildcard {
			row["wildcards"].([]Document)[0]["quantity"] = "1"
		} else {
			row["exact"].(Document)["assets"].([]Document)[0]["quantity"] = "1"
		}
		scalarPriceScope(t, db, offer, true)
		offer["members"] = []Document{{"unit": p + "01", "quantity": "1"}}
		scalarPriceScope(t, db, offer, true)
		offer["members"] = []Document{{"unit": strings.Repeat("b", 56) + "01", "quantity": "1"}}
		scalarPriceScope(t, db, offer, false)
	}
}

func TestMarketOrderSingletonPricesPreserveBooksRankingAndSingleSaleTotal(t *testing.T) {
	db, ctx := catalogDB(t), context.Background()
	p := strings.Repeat("a", 56)
	d := scalarPriceAsk()
	if err := UpsertListing(ctx, db.Pool, d, "scalar"); err != nil {
		t.Fatal(err)
	}
	// Supply may arrive after the order. Views and both collection refresh paths
	// must discover eligibility without replaying the order or guessing supply.
	catalogAsset(t, db, p, "01", "1", "Singleton", "", 1)
	offer := rawTargetOfferFixture(p+"01", false)
	offer["marketOrder"].(Document)["obligations"].([]Document)[0]["exact"].(Document)["assets"].([]Document)[0]["quantity"] = "1"
	if err := UpsertOffer(ctx, db.Pool, offer, "scalar"); err != nil {
		t.Fatal(err)
	}
	basket := marketMembersFixture()
	basket["id"] = "cheaper-basket"
	basket["priceLovelace"] = "1"
	if err := UpsertListing(ctx, db.Pool, basket, "scalar"); err != nil {
		t.Fatal(err)
	}
	for _, marketOnly := range []bool{false, true} {
		if err := db.WithTx(ctx, func(tx pgx.Tx) error {
			if marketOnly {
				return RefreshMarketCollection(ctx, tx, p)
			}
			return RefreshCollection(ctx, tx, p)
		}); err != nil {
			t.Fatal(err)
		}
		collection, err := db.Collection(ctx, p)
		if err != nil || collection["floorLovelace"] != "11000000" || collection["bestBidLovelace"] != "100000000" {
			t.Fatal("singleton lost floor/bid or aggregate polluted it", collection, err)
		}
	}
	page, err := db.AssetPage(ctx, p+"01")
	if err != nil {
		t.Fatal(err)
	}
	listing := page["resolved"].(Document)["listing"].(Document)
	if listing["id"] != d["id"] || listing["priceScope"] != "asset" {
		t.Fatal("order manifest demoted an ordinary NFT price", listing)
	}
	batch, err := db.ResolveAssets(ctx, []string{p + "01"})
	if err != nil || len(batch["listings"].([]Document)) != 1 || batch["listings"].([]Document)[0]["id"] != d["id"] {
		t.Fatal("batch ranking differs", batch, err)
	}
	// Stored full source quantity stays physical even when supply metadata changes.
	catalogAsset(t, db, p, "01", "100", "Fungible", "", 1)
	batch, err = db.ResolveAssets(ctx, []string{p + "01"})
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range batch["listings"].([]Document) {
		if l["asset"].(map[string]any)["quantity"] != "1" || l["priceScope"] != "order" {
			t.Fatal("metadata overwrote source quantity or inferred a per-NFT price", l)
		}
	}
	catalogAsset(t, db, p, "01", "1", "Singleton", "", 1)
	sale := scalarPriceCopy(d)
	sale["id"], sale["members"], sale["soldAtMs"] = "singleton-sale", []Document{{"unit": p + "01", "quantity": "1"}}, time.Now().UnixMilli()
	for range 2 {
		if err := UpsertSale(ctx, db.Pool, sale); err != nil {
			t.Fatal(err)
		}
	}
	var scope, total string
	var count int
	if err := db.Pool.QueryRow(ctx, `SELECT (SELECT body->>'priceScope' FROM sales),(SELECT sum(volume_lovelace)::text FROM market_volume_totals),(SELECT count(*) FROM sales)`).Scan(&scope, &total, &count); err != nil || scope != "asset" || total != "11000000" || count != 1 {
		t.Fatal("singleton replay changed price scope or multiplied volume", scope, total, count, err)
	}
	if err := db.WithTx(ctx, func(tx pgx.Tx) error {
		sale["priceLovelace"] = "1"
		if err := UpsertSale(ctx, tx, sale); err != nil {
			return err
		}
		return errors.New("rollback")
	}); err == nil {
		t.Fatal("forced rollback did not fail")
	}
	if err := db.RefreshHome(ctx); err != nil {
		t.Fatal(err)
	}
	home, err := db.Home(ctx)
	if err != nil {
		t.Fatal(err)
	}
	encoded := JSON(home)
	var wire struct {
		TopSold map[string][]Document `json:"topSold"`
	}
	if err := json.Unmarshal(encoded, &wire); err != nil || len(wire.TopSold["1"]) != 1 || wire.TopSold["1"][0]["priceLovelace"] != "11000000" {
		t.Fatal("ordinary NFT sale left TopSold", string(encoded), err)
	}
}
