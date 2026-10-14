package store

import (
	"context"
	"github.com/jackc/pgx/v5"
	"strings"
	"testing"
)

func TestActivitySparseUnitsUseIndexAndCombinedFiltersIntersect(t *testing.T) {
	db, _ := integrationDB(t)
	ctx := context.Background()
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	_, err := db.Pool.Exec(ctx, `INSERT INTO activity(chain,id,policy_id,unit,at_ms,kind,body) SELECT 'cardano',i::text,repeat('a',56),repeat('a',56)||lpad(to_hex(i),8,'0'),i,'list',jsonb_build_object('id',i::text,'kind','list','atMs',i,'unit',repeat('a',56)||lpad(to_hex(i),8,'0')) FROM generate_series(1,20000) i`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Pool.Exec(ctx, `ANALYZE activity`); err != nil {
		t.Fatal(err)
	}
	var plan string
	err = db.Pool.QueryRow(ctx, `EXPLAIN (FORMAT JSON) SELECT a.body||jsonb_build_object('collectionLogo',COALESCE(c.logo,''),'collectionTitle',COALESCE(c.title,'')) FROM activity a LEFT JOIN collections c ON c.chain=a.chain AND c.policy_id=a.policy_id WHERE a.chain='cardano' AND a.unit=$1 ORDER BY a.at_ms DESC,a.id LIMIT 200`, strings.Repeat("f", 56)+"41").Scan(&plan)
	if err != nil || !strings.Contains(plan, "activity_unit_at") {
		t.Fatalf("sparse activity scanned history: %s %v", plan, err)
	}
	u := strings.Repeat("a", 56) + "00000001"
	for _, tc := range []struct {
		policy, unit string
		want         int
	}{{"", u, 1}, {strings.Repeat("a", 56), u, 1}, {strings.Repeat("b", 56), u, 0}, {"", strings.Repeat("f", 56) + "41", 0}, {"", "", 200}} {
		rows, err := db.Activity(ctx, tc.policy, tc.unit)
		if err != nil || len(rows) != tc.want {
			t.Fatalf("filters=%+v rows=%d err=%v", tc, len(rows), err)
		}
	}
}

func TestMarketRollupPreservesCatalogSnapshot(t *testing.T) {
	db, _ := integrationDB(t)
	ctx := context.Background()
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	p := strings.Repeat("a", 56)
	if err := EnsureCollection(ctx, db.Pool, p); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE collections SET title='Owner title',nft_count=7,body=body||'{"title":"Owner title","nftCount":7,"metadataStandard":"cip-68"}'::jsonb WHERE policy_id=$1`, p); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO listings(chain,id,collection_policy_id,unit,price_num,body) VALUES('cardano','fixture',$1,$1||'41',100,'{}')`, p); err != nil {
		t.Fatal(err)
	}
	if err := db.WithTx(ctx, func(tx pgx.Tx) error { return RefreshMarketCollection(ctx, tx, p) }); err != nil {
		t.Fatal(err)
	}
	row, err := db.Collection(ctx, p)
	if err != nil || Number(row, "nftCount") != 7 || row["title"] != "Owner title" || row["metadataStandard"] != "cip-68" || row["floorLovelace"] != "100" || row["volumeLovelace"] != "0" {
		t.Fatalf("market write recomputed catalog or lost book rollup: %v %v", row, err)
	}
}
