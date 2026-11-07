package store

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestCoinDiscoveryPredicatePreservesUnknownBurnedAndRawEconomics(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	for _, row := range []struct {
		quantity any
		body     Document
		name     string
		want     bool
	}{
		{nil, Document{}, "01", true}, {"0", Document{}, "01", true}, {"1", Document{}, "01", true},
		{"2", Document{}, "01", false}, {"0002", Document{}, "01", false},
		{strings.Repeat("9", 1000), Document{}, "01", false}, {"unknown", Document{}, "01", true},
		{nil, Document{"asset": Document{"quantity": "7"}}, "01", false},
		{"0", Document{"asset": Document{"quantity": "7"}}, "01", true},
		{"1", Document{}, "000643b001", false}, {nil, Document{}, "0014DF1001", false},
		{"1", Document{}, "001bc28001", false}, {"1", Document{}, "000de14001", true},
		{"100", Document{"marketOrder": Document{"orderId": "source"}}, "01", true},
		{"100", Document{"priceScope": "order", "members": []Document{{"quantity": "7"}}}, "01", true},
		{"100", Document{"offerKind": "collection"}, "01", true},
	} {
		var got bool
		sql := "SELECT " + ordinaryNFTDiscoverySQL("body", "quantity", "name") + " FROM (SELECT $1::jsonb AS body,$2::text AS quantity,$3::text AS name) input"
		if err := db.Pool.QueryRow(ctx, sql, JSON(row.body), row.quantity, row.name).Scan(&got); err != nil || got != row.want {
			t.Fatalf("quantity=%v name=%s body=%v got=%v want=%v err=%v", row.quantity, row.name, row.body, got, row.want, err)
		}
	}
}

func TestCoinDiscoverySalesAndActivityFilterBeforePaging(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	catalogAsset(t, db, p, "01", "100", "Coin", "", 1)
	catalogAsset(t, db, p, "02", "1", "NFT", "", 1)
	catalogAsset(t, db, p, "03", "1", "Burned", "", 1)
	catalogAsset(t, db, p, "03", "0", "Burned", "", 1)
	for i, row := range []struct{ id, name, quantity string }{
		{"coin", "01", "1"}, {"reference", "000643b001", "1"}, {"fungible", "0014df1001", "1"},
		{"physical", "09", "2"}, {"nft", "02", "1"}, {"unknown", "04", "1"}, {"burned", "03", "1"},
	} {
		body := Document{"id": row.id, "venue": "aggro", "asset": Document{"unit": p + row.name, "assetName": row.name, "quantity": row.quantity}, "name": row.id, "priceLovelace": "17"}
		if err := UpsertSale(ctx, db.Pool, Document{"id": row.id, "asset": body["asset"], "collectionPolicyId": p, "priceLovelace": "17", "soldAtMs": int64(1000 - i), "name": row.id, "venue": "aggro"}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Pool.Exec(ctx, `INSERT INTO activity(chain,id,policy_id,unit,at_ms,kind,body) VALUES('cardano',$1,$2,$3,$4,'sale',$5::jsonb)`, row.id, p, p+row.name, 1000-i, JSON(body)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO activity(chain,id,policy_id,unit,at_ms,kind,body) VALUES('cardano','body-label',$1,'',1500,'sale','{"asset":{"assetName":"0014df1001","quantity":"1"}}'::jsonb)`, p); err != nil {
		t.Fatal(err)
	}
	seenSales := []string{}
	o := FeedPageOptions{Limit: 1, AsOf: feedMillis(2000)}
	for page := 0; page < 10; page++ {
		value, err := db.MarketFeedPage(ctx, "sales", o)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range value.Items {
			seenSales = append(seenSales, String(row, "id"))
		}
		if value.NextCursor == nil {
			break
		}
		o.Cursor = *value.NextCursor
	}
	if fmt.Sprint(seenSales) != "[nft unknown burned]" {
		t.Fatal("sales discovery leaked/removed history", seenSales)
	}
	// Raw order and collection-bid events remain available even for a known coin.
	for _, row := range []struct {
		id    string
		extra Document
	}{
		{"raw", Document{"priceScope": "order", "members": []Document{{"unit": p + "01", "quantity": "7"}}}},
		{"collection", Document{"offerKind": "collection"}},
	} {
		body := Document{"id": row.id, "venue": "aggro", "amountLovelace": "9007199254740993"}
		for k, v := range row.extra {
			body[k] = v
		}
		if _, err := db.Pool.Exec(ctx, `INSERT INTO activity(chain,id,policy_id,unit,at_ms,kind,body) VALUES('cardano',$1,$2,$3,500,'bid',$4::jsonb)`, row.id, p, p+"01", JSON(body)); err != nil {
			t.Fatal(err)
		}
	}
	seenActivity := []string{}
	a := ActivityPageOptions{Limit: 1}
	for page := 0; page < 10; page++ {
		value, err := db.ActivityPage(ctx, a)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range value.Items {
			seenActivity = append(seenActivity, String(row, "id"))
			if String(row, "id") == "raw" && String(row, "amountLovelace") != "9007199254740993" {
				t.Fatal("raw economics changed", row)
			}
		}
		if value.NextCursor == nil {
			break
		}
		a.Cursor = *value.NextCursor
	}
	if fmt.Sprint(seenActivity) != "[nft unknown burned collection raw]" {
		t.Fatal("activity discovery leaked/removed history", seenActivity)
	}
}

func TestCoinDiscoveryListingsPreferIndexedUnknownSupply(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	catalogAsset(t, db, p, "01", "1", "Unknown supply", "", 1)
	if _, err := db.Pool.Exec(ctx, `UPDATE assets SET quantity=NULL WHERE unit=$1`, p+"01"); err != nil {
		t.Fatal(err)
	}
	catalogAsset(t, db, p, "02", "1", "NFT", "", 1)
	catalogAsset(t, db, p, "04", "100", "Coin", "", 1)
	for _, name := range []string{"01", "02", "03", "04"} {
		body := Document{"id": name, "venue": "aggro", "asset": Document{"unit": p + name, "assetName": name, "quantity": "1"}, "collectionPolicyId": p, "seller": "seller", "priceLovelace": "17", "listedAtMs": int64(1000)}
		if err := UpsertListing(ctx, db.Pool, body, "coins"); err != nil {
			t.Fatal(err)
		}
	}
	page, err := db.MarketFeedPage(ctx, "listings", FeedPageOptions{Limit: 100, AsOf: feedMillis(2000)})
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, row := range page.Items {
		ids = append(ids, String(row, "id"))
	}
	if fmt.Sprint(ids) != "[02 03]" {
		t.Fatal("listing quantity overrode indexed unknown/coin supply", ids)
	}
}
