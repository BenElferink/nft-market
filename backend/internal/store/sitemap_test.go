package store

import (
	"context"
	"strings"
	"testing"
)

func TestSitemapKeyRangesCoverWholeCatalogWithoutOffsetsOrDuplicates(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	if _, err := db.Pool.Exec(ctx, `INSERT INTO assets(chain,unit,policy_id,asset_name,quantity,body)
 SELECT 'cardano',$1||lpad(to_hex(i),8,'0'),$1,lpad(to_hex(i),8,'0'),'1','{}' FROM generate_series(1,10001) i`, p); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"000643b001", "0014df1001", "001bc28001"} {
		catalogAsset(t, db, p, name, "1", "excluded", "", 1)
	}
	catalogAsset(t, db, p, "ffff", "0", "burned", "", 1)
	if _, err := db.Pool.Exec(ctx, `INSERT INTO collections(chain,policy_id,nft_count,body)
 SELECT 'cardano',lpad(to_hex(i),56,'0'),1,'{}' FROM generate_series(1,501) i`); err != nil {
		t.Fatal(err)
	}
	ranges, err := db.SitemapRanges(ctx)
	if err != nil || len(ranges) != 4 {
		t.Fatalf("ranges: %v %v", ranges, err)
	}
	seen := map[string]bool{}
	for _, r := range ranges {
		page, err := db.SitemapPage(ctx, String(r, "after"), String(r, "through"))
		if err != nil || len(page) > 5000 {
			t.Fatalf("page: %d %v", len(page), err)
		}
		for _, e := range page {
			key := String(e, "key")
			if seen[key] {
				t.Fatal("duplicate", key)
			}
			seen[key] = true
		}
	}
	if len(seen) != 10502 {
		t.Fatalf("truncated catalog: %d", len(seen))
	}
	// Delete a boundary row after the index is read. Key ranges still cover all
	// remaining rows; an offset page would skip one at its next boundary.
	boundary := String(ranges[0], "through")
	if _, err = db.Pool.Exec(ctx, `DELETE FROM assets WHERE unit=$1`, strings.TrimPrefix(boundary, "asset:")); err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, r := range ranges {
		page, err := db.SitemapPage(ctx, String(r, "after"), String(r, "through"))
		if err != nil {
			t.Fatal(err)
		}
		count += len(page)
	}
	if count != 10501 {
		t.Fatalf("boundary deletion skipped entries: %d", count)
	}
	// Listings whose metadata has not arrived must remain discoverable, while
	// catalog supply takes precedence over a stale listing's quantity.
	catalogAsset(t, db, p, "ffff", "2", "fungible", "", 1)
	for _, unit := range []string{p + "abcd", p + "ffff"} {
		if _, err = db.Pool.Exec(ctx, `INSERT INTO listings(chain,id,collection_policy_id,unit,body) VALUES('cardano',$1,$2,$1,'{"asset":{"quantity":"1"}}')`, unit, p); err != nil {
			t.Fatal(err)
		}
	}
	page, err := db.SitemapPage(ctx, "asset:"+p+"aaaa", "asset:"+p+"ffff")
	if err != nil || len(page) != 1 || String(page[0], "key") != "asset:"+p+"abcd" {
		t.Fatalf("uncataloged/fungible listing mismatch: %v %v", page, err)
	}
}

func TestSitemapRangeGrowthFailsRatherThanTruncating(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	if _, err := db.Pool.Exec(ctx, `INSERT INTO assets(chain,unit,policy_id,asset_name,quantity,body) SELECT 'cardano',$1||lpad(to_hex(i),8,'0'),$1,lpad(to_hex(i),8,'0'),'1','{}' FROM generate_series(1,50001) i`, p); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SitemapPage(ctx, "", "asset:"+p+"ffffffff"); err == nil {
		t.Fatal("silently truncated oversized sitemap")
	}
}

func TestSitemapRangesCloseAtTheLargestUncatalogedListing(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	catalogAsset(t, db, p, "0001", "1", "first", "", 1)
	last := p + "ffff"
	if _, err := db.Pool.Exec(ctx, `INSERT INTO listings(chain,id,collection_policy_id,unit,body) VALUES('cardano',$1,$2,$1,'{"asset":{"quantity":"1"}}')`, last, p); err != nil {
		t.Fatal(err)
	}
	ranges, err := db.SitemapRanges(ctx)
	if err != nil || len(ranges) != 1 || String(ranges[0], "after") != "" || String(ranges[0], "through") != "asset:"+last {
		t.Fatalf("ranges: %v %v", ranges, err)
	}
	page, err := db.SitemapPage(ctx, "", "asset:"+last)
	if err != nil || len(page) != 2 {
		t.Fatalf("page: %v %v", page, err)
	}
}
