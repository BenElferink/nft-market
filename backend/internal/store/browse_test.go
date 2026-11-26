package store

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestBrowseCollectionsQueriesAndSortsBeforeBatching(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	for i := 0; i < 120; i++ {
		p := fmt.Sprintf("%056x", i+1)
		d := Document{"policyId": p, "title": fmt.Sprintf("Collection %03d", i), "description": "", "nftCount": 1, "volumeLovelace": fmt.Sprint(i), "policyLocked": i%2 == 0}
		if i == 5 {
			d["description"] = "Needle 100%_literal"
		}
		_, err := db.Pool.Exec(ctx, `INSERT INTO collections(chain,policy_id,title,description,nft_count,volume_lovelace,policy_locked,body) VALUES('cardano',$1,$2,$3,1,$4,$5,$6::jsonb)`, p, d["title"], d["description"], d["volumeLovelace"], d["policyLocked"], JSON(d))
		if err != nil {
			t.Fatal(err)
		}
	}
	o := BrowseOptions{Policy: "all", Sort: "volume", Direction: "desc", Limit: 100}
	first, err := db.BrowseCollections(ctx, "", o)
	if err != nil || len(first) != 100 || String(first[0], "title") != "Collection 119" {
		t.Fatalf("initial %v %v", first, err)
	}
	o.Query = "needle"
	found, err := db.BrowseCollections(ctx, "", o)
	if err != nil || len(found) != 1 || String(found[0], "title") != "Collection 005" {
		t.Fatalf("global search %v %v", found, err)
	}
	o.Query = "100%_"
	found, err = db.BrowseCollections(ctx, "", o)
	if err != nil || len(found) != 1 {
		t.Fatalf("literal substring %v %v", found, err)
	}
	o.Query = ""
	o.Policy = "open"
	o.Limit = 10
	o.Offset = 50
	found, err = db.BrowseCollections(ctx, "", o)
	if err != nil || len(found) != 10 || String(found[0], "title") != "Collection 019" {
		t.Fatalf("filtered batching %v %v", found, err)
	}
	o.Policy = "all"
	o.Offset = 100
	o.Limit = 100
	second, err := db.BrowseCollections(ctx, "", o)
	if err != nil || len(second) != 20 || String(second[0], "title") != "Collection 019" {
		t.Fatalf("continuation %v %v", second, err)
	}
}

func TestBrowseDeskQueriesEffectiveRowsAndWholeCollectionFacets(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	for i := 0; i < 65; i++ {
		name := fmt.Sprintf("%04x", i)
		asset := Document{"unit": p + name, "quantity": "1", "name": fmt.Sprintf("Asset %03d", i), "image": "", "traits": []Document{{"trait": "Rank", "value": "Common"}}}
		if i == 59 {
			asset["traits"] = []Document{{"trait": "Rank", "value": "Rare"}, {"trait": "__proto__", "value": "Safe"}}
		}
		if err := UpsertAsset(ctx, db.Pool, asset); err != nil {
			t.Fatal(err)
		}
		if i < 64 {
			l := Document{"id": fmt.Sprint(i), "chain": "cardano", "venue": "aggro", "asset": Document{"unit": p + name, "assetName": name, "quantity": "1", "policyId": p}, "collectionPolicyId": p, "priceLovelace": fmt.Sprint(i + 1), "seller": "seller", "name": "stale name", "traits": []Document{}}
			if i == 59 {
				l["venue"] = "jpg-v2"
			}
			if err := UpsertListing(ctx, db.Pool, l, "browse"); err != nil {
				t.Fatal(err)
			}
			if i == 59 {
				l["id"] = "second-venue"
				l["venue"] = "jpg-v3"
				if err := UpsertListing(ctx, db.Pool, l, "browse"); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	refresh(t, db, p)
	o := BrowseOptions{View: "all", Sort: "price", Direction: "asc", Limit: 50, Traits: []Document{}}
	first, err := db.BrowseDesk(ctx, p, o)
	if err != nil || len(first["listings"].([]Document)) != 50 || first["hasMoreAssets"] != true {
		t.Fatalf("initial %s %v", JSON(first), err)
	}
	facets := string(JSON(first["facets"]))
	if !strings.Contains(facets, "Rare") || !strings.Contains(facets, "__proto__") {
		t.Fatalf("page-local facets: %s", facets)
	}
	o.View = "assets"
	o.Query = "asset 059"
	o.Venue = "jpg-v3"
	o.Traits = []Document{{"trait": "Rank", "value": "Rare"}, {"trait": "__proto__", "value": "Safe"}}
	found, err := db.BrowseDesk(ctx, p, o)
	if err != nil || len(found["listings"].([]Document)) != 2 {
		t.Fatalf("global effective metadata/traits/JPG %s %v", JSON(found), err)
	}
	o.Query = ""
	o.Venue = ""
	o.Traits = []Document{}
	o.Direction = "desc"
	o.Limit = 100
	found, err = db.BrowseDesk(ctx, p, o)
	if err != nil {
		t.Fatal(err)
	}
	rows := found["listings"].([]Document)
	if len(rows) != 66 || String(rows[0], "priceLovelace") != "64" || String(rows[len(rows)-1], "seller") != "" {
		t.Fatalf("descending asks/stubs %s", JSON(rows))
	}
	for i := 0; i < 60; i++ {
		kind, venue := "collection", "aggro"
		if i < 55 {
			venue = "jpg-v3"
		}
		if i == 59 {
			kind = "asset"
		}
		err := UpsertOffer(ctx, db.Pool, Document{"id": fmt.Sprintf("offer-%02d", i), "kind": kind, "policyId": p, "chain": "cardano", "venue": venue, "amountLovelace": fmt.Sprint(100 - i), "offeror": "offeror"}, "browse")
		if err != nil {
			t.Fatal(err)
		}
	}
	o = BrowseOptions{View: "offers", Venue: "aggro", Limit: 50}
	found, err = db.BrowseDesk(ctx, p, o)
	if err != nil || len(found["offers"].([]Document)) != 4 || found["hasMoreOffers"] != false {
		t.Fatalf("offer venue/kind before batching %s %v", JSON(found), err)
	}
}

func TestBrowseDeskDoesNotRejectLargeLegitimateTraitFacets(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	traits := make([]Document, 6001)
	for i := range traits {
		traits[i] = Document{"trait": "Serial", "value": fmt.Sprintf("%05d", i)}
	}
	if err := UpsertAsset(ctx, db.Pool, Document{"unit": p + "01", "quantity": "1", "name": "Serial NFT", "traits": traits}); err != nil {
		t.Fatal(err)
	}
	refresh(t, db, p)
	page, err := db.BrowseDesk(ctx, p, BrowseOptions{View: "all", Limit: 50, Traits: []Document{}})
	if err != nil {
		t.Fatal(err)
	}
	facets := page["facets"].([]Document)
	if len(facets) != 1 || len(facets[0]["values"].([]string)) != 6001 {
		t.Fatalf("facets were truncated: %s", JSON(facets))
	}
}

func TestBrowseCollectionsRanksLargerCollectionsFirstAmongEqualVolume(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	for i, c := range []struct {
		title string
		count int
		vol   string
	}{{"SpaceBud", 3, "0"}, {"SpaceBud", 5, "0"}, {"SpaceBudz", 9998, "0"}, {"Zed", 1, "7"}} {
		p := fmt.Sprintf("%056x", i+1)
		d := Document{"policyId": p, "title": c.title, "nftCount": c.count, "volumeLovelace": c.vol}
		if _, err := db.Pool.Exec(ctx, `INSERT INTO collections(chain,policy_id,title,description,nft_count,volume_lovelace,body) VALUES('cardano',$1,$2,'',$3,$4,$5::jsonb)`, p, c.title, c.count, c.vol, JSON(d)); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := db.BrowseCollections(ctx, "", BrowseOptions{Policy: "all", Sort: "volume", Direction: "desc", Limit: 10})
	if err != nil || len(rows) != 4 {
		t.Fatalf("rows %v %v", rows, err)
	}
	want := []string{"Zed", "SpaceBudz", "SpaceBud", "SpaceBud"}
	for i, w := range want {
		if got := String(rows[i], "title"); got != w {
			t.Fatalf("row %d = %q, want %q", i, got, w)
		}
	}
	if String(rows[2], "policyId") != fmt.Sprintf("%056x", 2) {
		t.Fatalf("5-NFT copycat should precede 3-NFT one: %v", rows)
	}
}
