package store

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestBatchResolutionMatchesAssetPageForListedCatalogSoldAndMissing(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	for _, name := range []string{"01", "02"} {
		catalogAsset(t, db, p, name, "1", "Catalog "+name, "ipfs://metadata", 4492800)
	}
	refresh(t, db, p)
	for _, row := range []struct{ id, unit, price string }{{"expensive", "01", "20"}, {"cheapest", "01", "10"}, {"uncataloged", "03", "5"}} {
		body := Document{"id": row.id, "chain": "cardano", "venue": "aggro", "utxo": Document{"txHash": zeroHash, "index": 0}, "asset": Document{"unit": p + row.unit, "policyId": p, "assetName": row.unit, "quantity": "1"}, "name": "Old", "image": "", "priceLovelace": row.price, "seller": "", "collectionPolicyId": p}
		if _, err := db.Pool.Exec(ctx, `INSERT INTO listings(chain,id,collection_policy_id,unit,price_num,body) VALUES('cardano',$1,$2,$3,$4,$5::jsonb)`, row.id, p, p+row.unit, row.price, JSON(body)); err != nil {
			t.Fatal(err)
		}
	}
	sale := Document{"id": "sold", "asset": Document{"unit": p + "04", "policyId": p, "assetName": "04", "quantity": "1"}, "name": "Sold", "image": "ipfs://sale"}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO sales(chain,id,collection_policy_id,unit,price_lovelace,sold_at_ms,body) VALUES('cardano','sold',$1,$1||'04','5',1,$2::jsonb)`, p, JSON(sale)); err != nil {
		t.Fatal(err)
	}
	units := []string{p + "03", p + "02", p + "01", p + "04", p + "05"}
	batch, err := db.ResolveAssets(ctx, units)
	if err != nil {
		t.Fatal(err)
	}
	got := batch["listings"].([]Document)
	want := []Document{}
	for _, unit := range units {
		page, err := db.AssetPage(ctx, unit)
		if err != nil {
			t.Fatal(err)
		}
		if resolved, ok := page["resolved"].(map[string]any); ok {
			want = append(want, resolved["listing"].(map[string]any))
		}
	}
	a, _ := json.Marshal(got)
	b, _ := json.Marshal(want)
	if string(a) != string(b) {
		t.Fatalf("batch differs from single resolution:\ngot %s\nwant %s", a, b)
	}
	empty, err := db.ResolveAssets(ctx, []string{})
	if err != nil || len(empty["listings"].([]Document)) != 0 {
		t.Fatalf("empty: %v %v", empty, err)
	}
}

func TestSearchBoundsUnicodeAndUsesTrigramIndexes(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	catalogAsset(t, db, p, "01", "1", "\u732b\u732b\u732b #1", "", 4492800)
	refresh(t, db, p)
	for _, query := range []string{"", "x", "\u732b\u732b"} {
		rows, err := db.Search(ctx, query)
		if err != nil || len(rows) != 0 {
			t.Fatalf("short search %q: %v %v", query, rows, err)
		}
	}
	for _, query := range []string{"\u732b\u732b\u732b", strings.Repeat("\u732b", 201), strings.Repeat("a", 199) + "\u732b\u732b", "%_\\"} {
		if _, err := db.Search(ctx, query); err != nil {
			t.Fatalf("Unicode/escaped query %q failed: %v", query, err)
		}
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO assets(chain,unit,policy_id,asset_name,quantity,complete,name,body) SELECT 'cardano',$1||lpad(to_hex(i),8,'0'),$1,lpad(to_hex(i),8,'0'),'1',true,'ordinary asset '||i,'{}' FROM generate_series(2,20000) i`, p); err != nil {
		t.Fatal(err)
	}
	// Include the normal maintenance step after the synthetic bulk load: GIN's
	// pending insert list otherwise dominates a tiny test table's planner cost.
	if _, err := db.Pool.Exec(ctx, `VACUUM ANALYZE assets`); err != nil {
		t.Fatal(err)
	}
	for _, column := range []string{"name", "unit"} {
		var plan string
		query := fmt.Sprintf(`EXPLAIN (FORMAT JSON) SELECT body FROM assets WHERE chain='cardano' AND %s AND %s ILIKE '%%needle%%' LIMIT 8`, nftSQL, column)
		if err := db.Pool.QueryRow(ctx, query).Scan(&plan); err != nil || !strings.Contains(plan, "assets_search_"+column) {
			t.Fatalf("unindexed %s search: %s %v", column, plan, err)
		}
	}
}
