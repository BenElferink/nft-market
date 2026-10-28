package store

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestMarketFeedVenuePagesPreserveEligibleCanonicalCards(t *testing.T) {
	db, ctx := catalogDB(t), context.Background()
	p, q := strings.Repeat("a", 56), strings.Repeat("b", 56)
	catalogAsset(t, db, p, "01", "1", "Hydrated singleton", "ipfs://singleton", 1)
	catalogAsset(t, db, q, "01", "1", "Other member needle", "ipfs://other", 1)
	insert := func(d Document) {
		t.Helper()
		if err := UpsertListing(ctx, db.Pool, d, "venue-page"); err != nil {
			t.Fatal(err)
		}
	}
	ask := func(id string, venue any) Document {
		return Document{"id": id, "chain": "cardano", "venue": venue, "seller": "owner", "priceLovelace": "9007199254740993", "listedAtMs": int64(1000),
			"collectionPolicyId": p, "asset": Document{"unit": p + "01", "policyId": p, "assetName": "01", "quantity": "1"}, "utxo": Document{"txHash": strings.Repeat("e", 64), "index": 7}}
	}
	for _, row := range []struct {
		id    string
		venue any
	}{{"20-aggro", "aggro"}, {"21-jpg2", "jpg-v2"}, {"22-jpg3", "jpg-v3"}, {"23-cnft", "cnftio"}, {"24-empty", ""}, {"25-null", nil}} {
		insert(ask(row.id, row.venue))
	}
	d := ask("26-missing", nil)
	delete(d, "venue")
	insert(d)
	d = ask("27-native", "jpg-v2")
	d["priceLovelace"], d["nativePrice"] = "0", Document{"policyId": q, "assetName": "", "quantity": "9007199254740993"}
	insert(d)
	d = ask("28-mixed", "jpg-v3")
	d["priceLovelace"], d["priceAssets"] = "0", []Document{{"unit": q + "01", "quantity": "9007199254740993"}}
	insert(d)
	d = ask("29-metadata", "jpg-v3")
	d["asset"], d["name"] = Document{"unit": p + "04", "policyId": p, "assetName": "04", "quantity": "1"}, "Metadata pending"
	insert(d)
	basket := marketMembersFixture()
	basket["id"], basket["priceLovelace"], basket["listedAtMs"] = "30-basket", "0", int64(1000)
	insert(basket)
	// These rows precede every eligible ask. Candidate pruning must not apply
	// LIMIT before eligibility or turn catalog-unknown order members into NFTs.
	for i, mutate := range []func(Document){
		func(d Document) { d["seller"] = "" },
		func(d Document) { d["priceLovelace"] = "0" },
		func(d Document) { d["priceLovelace"] = "1.5" },
		func(d Document) { d["priceLovelace"] = "NaN" },
		func(d Document) { d["priceLovelace"] = "Infinity" },
		func(d Document) { d["priceLovelace"] = "-Infinity" },
		func(d Document) { d["recoveryOnly"] = true },
		func(d Document) {
			d["asset"] = Document{"unit": p + "05", "policyId": p, "assetName": "05", "quantity": "2"}
		},
		func(d Document) {
			d["asset"] = Document{"unit": p + "06", "policyId": p, "assetName": "06", "quantity": nil}
		},
		func(d Document) {
			d["asset"] = Document{"unit": p + "000643b001", "policyId": p, "assetName": "000643b001", "quantity": "1"}
		},
	} {
		d := ask(fmt.Sprintf("00-ineligible-%02d", i), "jpg-v2")
		d["listedAtMs"] = int64(2000)
		mutate(d)
		insert(d)
	}
	unknownOrder := marketMembersFixture()
	unknownOrder["id"], unknownOrder["listedAtMs"] = "00-unknown-order", int64(2000)
	unknownOrder["marketOrder"].(Document)["offered"] = []Document{{"unit": q + "02", "quantity": "1"}}
	insert(unknownOrder)
	for _, row := range []struct {
		id string
		at int64
	}{{"future", 3000}, {"undated", 0}} {
		d := ask(row.id, "jpg-v2")
		d["listedAtMs"] = row.at
		insert(d)
	}
	read := func(t *testing.T, venue, query string) []Document {
		t.Helper()
		o := FeedPageOptions{Venue: venue, Query: query, Limit: 2, From: feedMillis(1000), To: feedMillis(2000), AsOf: feedMillis(2500)}
		items := []Document{}
		for n := 0; ; n++ {
			page, err := db.MarketFeedPage(ctx, "listings", o)
			if err != nil || page.AsOf != 2500 || page.HasMore != (page.NextCursor != nil) || n > 8 {
				t.Fatalf("venue=%q page=%+v error=%v", venue, page, err)
			}
			items = append(items, page.Items...)
			if page.NextCursor == nil {
				return items
			}
			if len(page.Items) != 2 {
				t.Fatal("nonterminal page lost eligible cards")
			}
			o.Cursor, o.AsOf = *page.NextCursor, nil
			// Alias changes preserve the exact cursor scope across pages.
			if o.Venue == "jpg-v2" {
				o.Venue = "jpg-v3"
			} else if o.Venue == "jpg-v3" {
				o.Venue = "jpg-v2"
			}
			c, _, err := feedScope("listings", o)
			if err != nil || c.At != 1000 || c.ID != String(page.Items[1], "id") {
				t.Fatal("cursor changed last eligible position", c, err)
			}
		}
	}
	wantAll := []string{"20-aggro", "21-jpg2", "22-jpg3", "23-cnft", "24-empty", "25-null", "26-missing", "27-native", "28-mixed", "29-metadata", "30-basket"}
	reference := map[string]Document{}
	var ids []string
	for _, row := range read(t, "", "") {
		id := String(row, "id")
		ids = append(ids, id)
		reference[id] = row
		price := "9007199254740993"
		if id == "27-native" || id == "28-mixed" || id == "30-basket" {
			price = "0"
		}
		seller := "owner"
		if id == "30-basket" {
			seller = "seller"
		}
		if String(row, "priceLovelace") != price || String(row, "seller") != seller || String(row, "chain") != "cardano" {
			t.Fatal("authoritative identity/economics changed", row)
		}
	}
	if !reflect.DeepEqual(ids, wantAll) {
		t.Fatal("unfiltered eligible order differs", ids)
	}
	for _, tc := range []struct {
		venue string
		want  []string
	}{
		{"aggro", []string{"20-aggro"}},
		{"jpg-v2", []string{"21-jpg2", "22-jpg3", "27-native", "28-mixed", "29-metadata", "30-basket"}},
		{"jpg-v3", []string{"21-jpg2", "22-jpg3", "27-native", "28-mixed", "29-metadata", "30-basket"}},
		{"cnftio", []string{"23-cnft"}},
		{"wayup", []string{}},
	} {
		t.Run(tc.venue, func(t *testing.T) {
			got := []string{}
			for _, row := range read(t, tc.venue, "") {
				id := String(row, "id")
				got = append(got, id)
				if !reflect.DeepEqual(row, reference[id]) {
					t.Fatal("venue changed canonical payload/hydration", id)
				}
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatal("venue eligible order differs", got, tc.want)
			}
		})
	}
	member := read(t, "jpg-v3", "Other member needle")
	if len(member) != 1 || String(member[0], "id") != "30-basket" || !reflect.DeepEqual(member[0], reference["30-basket"]) {
		t.Fatal("nonrepresentative member search changed canonical order", member)
	}
	for id, want := range map[string]string{"21-jpg2": "Hydrated singleton", "29-metadata": "Metadata pending", "30-basket": "Hydrated singleton"} {
		if String(reference[id], "name") != want {
			t.Fatal("metadata/quantity fallback changed", id)
		}
	}
	var source, card struct {
		MarketOrder json.RawMessage `json:"marketOrder"`
		UTxO        json.RawMessage `json:"utxo"`
	}
	if json.Unmarshal(JSON(basket), &source) != nil || json.Unmarshal(JSON(reference["30-basket"]), &card) != nil || !reflect.DeepEqual(source, card) {
		t.Fatal("order/source bytes changed")
	}
	if String(reference["30-basket"], "priceScope") != "order" || String(reference["30-basket"]["asset"].(map[string]any), "unit") != p+"01" {
		t.Fatal("basket duplicated or lost its canonical NFT card")
	}
}
