package store

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func feedMillis(v int64) *int64 { return &v }
func TestFeedPageRejectsMalformedOrMismatchedCursor(t *testing.T) {
	c := feedCursor{Version: 1, Kind: "listings", Chain: "cardano", Venue: "jpg-v2", Query: "clay", From: 100, To: 2000, AsOf: 2000, At: 1000, ID: "event"}
	raw, _ := json.Marshal(c)
	encoded := base64.RawURLEncoding.EncodeToString(raw)
	good := FeedPageOptions{Venue: "jpg-v3", Query: "  CLAY ", From: feedMillis(100), Cursor: encoded}
	if err := ValidateFeedPage("listings", good); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*FeedPageOptions){func(o *FeedPageOptions) { o.Chain = "midnight" }, func(o *FeedPageOptions) { o.Venue = "aggro" }, func(o *FeedPageOptions) { o.Query = "other" }, func(o *FeedPageOptions) { o.From = nil }, func(o *FeedPageOptions) { o.To = feedMillis(1999) }, func(o *FeedPageOptions) { o.AsOf = feedMillis(2001) }} {
		bad := good
		mutate(&bad)
		if ValidateFeedPage("listings", bad) == nil {
			t.Fatalf("accepted mismatched scope: %+v", bad)
		}
	}
	if ValidateFeedPage("sales", good) == nil {
		t.Fatal("cross-kind cursor accepted")
	}
	for _, cursor := range []string{"invalid", strings.Repeat("a", 4097), base64.RawURLEncoding.EncodeToString(append(raw, ' ')), base64.RawURLEncoding.EncodeToString([]byte(`{"v":1,"v":1}`))} {
		bad := good
		bad.Cursor = cursor
		if ValidateFeedPage("listings", bad) == nil {
			t.Fatalf("accepted malformed %q", cursor)
		}
	}
	for _, o := range []FeedPageOptions{{Chain: "bitcoin"}, {Venue: "unknown"}, {Query: strings.Repeat("x", 201)}, {Query: "a\x00b"}, {Query: string([]byte{0xff})}, {Limit: -1}, {Limit: 101}, {From: feedMillis(-1)}, {From: feedMillis(200), To: feedMillis(100)}, {AsOf: feedMillis(100), To: feedMillis(200)}, {AsOf: feedMillis(maxFeedTime + 1)}} {
		if ValidateFeedPage("listings", o) == nil {
			t.Fatalf("accepted invalid options %+v", o)
		}
	}
	if ValidateFeedPage("listings", FeedPageOptions{Query: strings.Repeat("א", 130)}) != nil {
		t.Fatal("Unicode query character limit differs from OpenAPI")
	}
	// Store entry points must validate before touching a pool as well as HTTP.
	if _, err := new(DB).MarketFeedPage(context.Background(), "listings", FeedPageOptions{Cursor: "bad"}); err == nil {
		t.Fatal("store did not validate")
	}
}
func TestMarketFeedPagesBeyond500KeepEqualTimestampOrderAndPrecision(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	catalogAsset(t, db, p, "01", "1", "Hydrated clay", "ipfs://hydrated", 1)
	for _, kind := range []string{"listings", "sales"} {
		var sql string
		if kind == "listings" {
			sql = `INSERT INTO listings(chain,id,collection_policy_id,unit,seller,price_num,listed_at_ms,body) SELECT 'cardano',lpad(i::text,4,'0'),$1,$1||'01','seller',9007199254740993,1000,jsonb_build_object('id',lpad(i::text,4,'0'),'venue','aggro','asset',jsonb_build_object('unit',$1||'01','policyId',$1,'assetName','01','quantity','1'),'name','Old','image','','priceLovelace','1') FROM generate_series(1,627)i`
		} else {
			sql = `INSERT INTO sales(chain,id,collection_policy_id,unit,sold_at_ms,price_lovelace,body) SELECT 'cardano',lpad(i::text,4,'0'),$1,$1||'01',1000,'9007199254740993',jsonb_build_object('id',lpad(i::text,4,'0'),'venue','aggro','asset',jsonb_build_object('unit',$1||'01','policyId',$1,'assetName','01','quantity','1'),'name','Old','image','','priceLovelace','1','soldAt','1970-01-01T00:00:01Z') FROM generate_series(1,627)i`
		}
		if _, err := db.Pool.Exec(ctx, sql, p); err != nil {
			t.Fatal(err)
		}
		o := FeedPageOptions{Limit: 100, AsOf: feedMillis(1500)}
		seen := map[string]bool{}
		last := ""
		pages := 0
		for {
			page, err := db.MarketFeedPage(ctx, kind, o)
			if err != nil {
				t.Fatal(err)
			}
			pages++
			if page.AsOf != 1500 || page.HasMore != (page.NextCursor != nil) {
				t.Fatalf("invalid page contract %+v", page)
			}
			for _, row := range page.Items {
				id := String(row, "id")
				if seen[id] || id <= last {
					t.Fatalf("unstable key order %s after %s", id, last)
				}
				seen[id] = true
				last = id
				if String(row, "priceLovelace") != "9007199254740993" || String(row, "name") != "Hydrated clay" || String(row, "image") != "ipfs://hydrated" {
					t.Fatalf("metadata/price regression %+v", row)
				}
			}
			if pages == 1 {
				table, at := "listings", "listed_at_ms"
				if kind == "sales" {
					table = "sales"
					at = "sold_at_ms"
				}
				_, err = db.Pool.Exec(ctx, "INSERT INTO "+table+"(chain,id,collection_policy_id,unit,"+at+",body) SELECT chain,'new',collection_policy_id,unit,2000,body||'{\"id\":\"new\"}'::jsonb FROM "+table+" WHERE id='0001'")
				if err != nil {
					t.Fatal(err)
				}
				if kind == "listings" {
					if _, err = db.Pool.Exec(ctx, `UPDATE listings SET seller='seller',price_num=1 WHERE id='new'`); err != nil {
						t.Fatal(err)
					}
				}
			}
			if page.NextCursor == nil {
				break
			}
			o.Cursor = *page.NextCursor
			o.AsOf = nil
			if pages > 8 {
				t.Fatal("pagination did not end")
			}
		}
		if len(seen) != 627 || seen["new"] || pages != 7 {
			t.Fatalf("%s got %d items/%d pages", kind, len(seen), pages)
		}
		fresh, err := db.MarketFeedPage(ctx, kind, FeedPageOptions{Limit: 1, AsOf: feedMillis(2500)})
		if err != nil || len(fresh.Items) != 1 || String(fresh.Items[0], "id") != "new" {
			t.Fatalf("chronological fresh %s: %+v %v", kind, fresh, err)
		}
	}
}
func TestMarketFeedFiltersEligibilityAndUndatedListings(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	p := strings.Repeat("b", 56)
	if _, err := db.Pool.Exec(ctx, `INSERT INTO collections(chain,policy_id,title,body) VALUES('cardano',$1,'Clay collection','{}')`, p); err != nil {
		t.Fatal(err)
	}
	for i, row := range []struct {
		name, quantity, venue string
		at                    int64
	}{{"01", "1", "jpg-v2", 1000}, {"02", "1", "jpg-v3", 2000}, {"03", "1", "aggro", 0}, {"000643b001", "1", "aggro", 1000}, {"0014df1001", "1", "aggro", 1000}, {"001bc28001", "1", "aggro", 1000}, {"04", "2", "aggro", 1000}} {
		body := Document{"id": fmt.Sprint(i), "venue": row.venue, "name": "Metadata pending", "image": "", "asset": Document{"unit": p + row.name, "policyId": p, "assetName": row.name, "quantity": row.quantity}, "priceLovelace": "1"}
		_, err := db.Pool.Exec(ctx, `INSERT INTO listings(chain,id,collection_policy_id,unit,seller,price_num,listed_at_ms,body) VALUES('cardano',$1,$2,$3,'seller',1,$4,$5)`, fmt.Sprint(i), p, p+row.name, row.at, JSON(body))
		if err != nil {
			t.Fatal(err)
		}
	}
	// Non-ask/auction records must not consume page slots that the UI hides.
	if _, err := db.Pool.Exec(ctx, `INSERT INTO listings(chain,id,collection_policy_id,unit,seller,price_num,listed_at_ms,body) SELECT chain,'empty-seller',collection_policy_id,unit,'',1,listed_at_ms,body FROM listings WHERE id='0'; INSERT INTO listings(chain,id,collection_policy_id,unit,seller,price_num,listed_at_ms,body) SELECT chain,'zero-ask',collection_policy_id,unit,'seller',0,listed_at_ms,body FROM listings WHERE id='0'; INSERT INTO listings(chain,id,collection_policy_id,unit,seller,price_num,listed_at_ms,body) SELECT chain,'fractional',collection_policy_id,unit,'seller',1.5,listed_at_ms,body FROM listings WHERE id='0'`); err != nil {
		t.Fatal(err)
	}
	for i, price := range []string{"NaN", "Infinity", "-Infinity"} {
		if _, err := db.Pool.Exec(ctx, `INSERT INTO listings(chain,id,collection_policy_id,unit,seller,price_num,listed_at_ms,body) SELECT chain,$1,collection_policy_id,unit,'seller',$2::numeric,listed_at_ms,body FROM listings WHERE id='0'`, fmt.Sprintf("nonfinite-%d", i), price); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		o    FeedPageOptions
		want int
	}{{FeedPageOptions{}, 3}, {FeedPageOptions{From: feedMillis(1)}, 2}, {FeedPageOptions{Venue: "jpg-v3", From: feedMillis(1000), To: feedMillis(2000), AsOf: feedMillis(2500), Query: " cLaY   Collection "}, 2}, {FeedPageOptions{Query: "metadata pending"}, 3}, {FeedPageOptions{Query: "%"}, 0}, {FeedPageOptions{Query: p}, 3}, {FeedPageOptions{Chain: "midnight"}, 0}, {FeedPageOptions{From: feedMillis(1000), To: feedMillis(1000)}, 1}} {
		page, err := db.MarketFeedPage(ctx, "listings", tc.o)
		if err != nil || len(page.Items) != tc.want {
			t.Fatalf("filter %+v got %+v %v", tc.o, page, err)
		}
		for _, row := range page.Items {
			if String(row, "id") == "2" {
				if _, ok := row["listedAt"]; ok {
					t.Fatal("undated listing gained a date")
				}
			}
		}
	}
}
