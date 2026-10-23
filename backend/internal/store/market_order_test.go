package store

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestNativeAndRecoveryRowsRemainResolvableWithoutBecomingADAFloors(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	catalogAsset(t, db, p, "01", "1", "Native market asset", "", 4492800)
	refresh(t, db, p)
	for _, row := range []struct {
		id, price string
		fields    Document
	}{
		{"ada", "100000000", Document{}},
		{"native", "0", Document{"nativePrice": Document{"policyId": strings.Repeat("b", 56), "assetName": "", "quantity": "500", "anyToken": false}}},
		{"mixed", "1000000", Document{"priceAssets": []Document{{"unit": strings.Repeat("c", 56), "quantity": "9007199254740993"}}}},
		{"recovery", "0", Document{"recoveryOnly": true}},
	} {
		body := Document{"id": row.id, "venue": "tokenriot", "chain": "cardano", "utxo": Document{"txHash": strings.Repeat("1", 64), "index": 0}, "asset": Document{"unit": p + "01", "policyId": p, "assetName": "01", "quantity": "1"}, "name": "Native market asset", "image": "", "seller": "owner", "priceLovelace": row.price, "collectionPolicyId": p}
		for k, v := range row.fields {
			body[k] = v
		}
		if _, err := db.Pool.Exec(ctx, `INSERT INTO listings(chain,id,collection_policy_id,unit,seller,price_num,listed_at_ms,body) VALUES('cardano',$1,$2,$2||'01','owner',$3,1000,$4::jsonb)`, row.id, p, row.price, JSON(body)); err != nil {
			t.Fatal(err)
		}
	}
	// Compare single/batch resolution and both rollup paths as each price
	// domain becomes the first remaining candidate for this same NFT.
	for _, want := range []string{"ada", "native", "mixed", "recovery"} {
		page, err := db.AssetPage(ctx, p+"01")
		if err != nil {
			t.Fatal(err)
		}
		resolved := page["resolved"].(Document)
		if resolved["listed"] != true || String(resolved["listing"].(map[string]any), "id") != want {
			t.Fatalf("wrong effective row for %s: %+v", want, resolved)
		}
		batch, err := db.ResolveAssets(ctx, []string{p + "01"})
		if err != nil {
			t.Fatal(err)
		}
		if got := batch["listings"].([]Document); len(got) != 1 || String(got[0], "id") != want {
			t.Fatalf("batch diverged from single for %s: %+v", want, got)
		}
		for _, marketOnly := range []bool{false, true} {
			err = db.WithTx(ctx, func(tx pgx.Tx) error {
				if marketOnly {
					return RefreshMarketCollection(ctx, tx, p)
				}
				return RefreshCollection(ctx, tx, p)
			})
			if err != nil {
				t.Fatal(err)
			}
			collection, err := db.Collection(ctx, p)
			if err != nil {
				t.Fatal(err)
			}
			if want == "ada" {
				if String(collection, "floorLovelace") != "100000000" {
					t.Fatal("native/mixed/recovery polluted ADA floor", collection)
				}
			} else if collection["floorLovelace"] != nil {
				t.Fatal("non-ADA source fabricated a floor", collection)
			}
		}
		feed, err := db.MarketFeedPage(ctx, "listings", FeedPageOptions{Limit: 10, AsOf: feedMillis(1500)})
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range feed.Items {
			if item["recoveryOnly"] == true {
				t.Fatal("recovery surfaced as a priced public ask", item)
			}
		}
		if want == "native" && len(feed.Items) != 2 {
			t.Fatal("native and mixed asks missing from public feed", feed.Items)
		}
		if want == "recovery" && len(feed.Items) != 0 {
			t.Fatal("recovery became a public sale ask", feed.Items)
		}
		if _, err = db.Pool.Exec(ctx, `DELETE FROM listings WHERE id=$1`, want); err != nil {
			t.Fatal(err)
		}
	}
}
