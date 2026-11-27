package store

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestCatalogueNFTRequiresKnownSingletonAndUserAsset(t *testing.T) {
	p := strings.Repeat("a", 56)
	for _, row := range []struct {
		name, quantity string
		want           bool
	}{{"01", "1", true}, {"", "1", true}, {"000de14001", "1", true}, {"01", "2", false}, {"01", "9007199254740993", false}, {"01", "", false}, {"01", "0", false}, {"000643b001", "1", false}, {"0014DF1001", "1", false}, {"001bc28001", "1", false}} {
		if got := catalogueNFT(p+row.name, Document{"quantity": row.quantity}); got != row.want {
			t.Fatalf("unit=%s quantity=%s: got %v, want %v", row.name, row.quantity, got, row.want)
		}
	}
}

func TestCatalogueNFTExcludesCoinsAcrossOrdinaryAssetReads(t *testing.T) {
	db, ctx := catalogDB(t), context.Background()
	p, q := strings.Repeat("a", 56), strings.Repeat("b", 56)
	for _, row := range []struct{ name, quantity string }{{"01", "1"}, {"02", "2"}, {"03", "9007199254740993"}, {"000643b004", "1"}, {"0014df1005", "1"}, {"001bc28006", "1"}} {
		catalogAsset(t, db, p, row.name, row.quantity, "Quality "+row.name, "", 1)
	}
	if err := UpsertAsset(ctx, db.Pool, Document{"unit": p + "07", "name": "Unknown supply", "quantity": nil}); err != nil {
		t.Fatal(err)
	}
	catalogAsset(t, db, q, "01", "2", "Coin-only policy", "", 1)
	refresh(t, db, p)
	refresh(t, db, q)
	units := []string{p + "01", p + "02", p + "03", p + "000643b004", p + "0014df1005", p + "001bc28006", p + "07"}
	for _, unit := range units {
		// Every ask holds one token. Only indexed total supply determines
		// whether that ask belongs to the NFT catalogue.
		body := Document{"id": unit, "chain": "cardano", "venue": "aggro", "utxo": Document{"txHash": zeroHash, "index": 0}, "asset": Document{"unit": unit, "policyId": p, "assetName": unit[56:], "quantity": "1"}, "name": "Legacy", "priceLovelace": "10", "seller": "seller", "collectionPolicyId": p}
		if err := UpsertListing(ctx, db.Pool, body, "coin-filter"); err != nil {
			t.Fatal(err)
		}
		if err := UpsertSale(ctx, db.Pool, body); err != nil {
			t.Fatal(err)
		}
		page, err := db.AssetPage(ctx, unit)
		if err != nil {
			t.Fatal(err)
		}
		if (page["resolved"] != nil) != (unit == p+"01") {
			t.Fatalf("asset resolution promoted a non-NFT: unit=%s page=%v", unit, page)
		}
		if unit != p+"01" {
			catalog := page["catalog"].(Document)
			wantSales := 0
			if unit == p+"07" {
				wantSales = 1 // Unknown current supply does not erase history.
			}
			if len(catalog["listings"].([]Document)) != 0 || len(catalog["sales"].([]Document)) != wantSales {
				t.Fatalf("non-NFT legacy cards escaped filtering: %v", catalog)
			}
		}
	}
	checkRows := func(name string, rows []Document, err error) {
		t.Helper()
		if err != nil || len(rows) != 1 || String(rows[0]["asset"].(Document), "unit") != p+"01" {
			t.Fatalf("%s: %v %v", name, rows, err)
		}
	}
	batch, err := db.ResolveAssets(ctx, units)
	if err != nil {
		t.Fatal(err)
	}
	checkRows("batch", batch["listings"].([]Document), nil)
	desk, err := db.Desk(ctx, p, 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	checkRows("desk", desk["listings"].([]Document), nil)
	browse, err := db.BrowseDesk(ctx, p, BrowseOptions{View: "assets", Limit: 100, Traits: []Document{}})
	if err != nil {
		t.Fatal(err)
	}
	checkRows("browse", browse["listings"].([]Document), nil)
	recent, err := db.RecentListings(ctx, 100)
	checkRows("recent", recent, err)
	feed, err := db.MarketFeedPage(ctx, "listings", FeedPageOptions{Limit: 100})
	checkRows("feed", feed.Items, err)
	collections, err := db.CollectionBatch(ctx, []string{p, q})
	if err != nil || len(collections) != 1 || String(collections[0], "policyId") != p {
		t.Fatalf("coin-only collection escaped batch filter: %v %v", collections, err)
	}
	search, err := db.Search(ctx, "Quality")
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range search {
		if String(item, "kind") == "asset" && !strings.HasSuffix(String(item, "href"), p+"01") {
			t.Fatalf("search returned a non-NFT: %v", item)
		}
	}
	coin, err := db.Asset(ctx, p+"02")
	if err != nil || String(coin, "quantity") != "2" {
		t.Fatalf("catalogue filter changed ledger metadata: %v %v", coin, err)
	}
}

func TestCoinFilterKeepsHistoricalReadsAndOfferScopesConsistent(t *testing.T) {
	db, ctx := catalogDB(t), context.Background()
	p := strings.Repeat("a", 56)
	catalogAsset(t, db, p, "01", "1", "NFT", "", 1)
	catalogAsset(t, db, p, "02", "2", "Coin", "", 1)
	refresh(t, db, p)
	for _, name := range []string{"01", "02"} {
		body := Document{"id": name, "chain": "cardano", "venue": "aggro", "asset": Document{"unit": p + name, "assetName": name, "quantity": "1"}, "name": name, "collectionPolicyId": p, "priceLovelace": "10", "soldAtMs": time.Now().UnixMilli()}
		if err := UpsertSale(ctx, db.Pool, body); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Pool.Exec(ctx, `INSERT INTO activity(chain,id,policy_id,unit,at_ms,kind,body) VALUES('cardano',$1,$2,$3,1000,'sale',$4::jsonb)`, name, p, p+name, JSON(body)); err != nil {
			t.Fatal(err)
		}
		if err := UpsertOffer(ctx, db.Pool, Document{"id": name, "kind": "asset", "policyId": p, "assetName": name, "amountLovelace": "10"}, "coins"); err != nil {
			t.Fatal(err)
		}
	}
	if err := UpsertOffer(ctx, db.Pool, Document{"id": "collection", "kind": "collection", "policyId": p, "amountLovelace": "10"}, "coins"); err != nil {
		t.Fatal(err)
	}
	activity, err := db.Activity(ctx, p, "")
	if err != nil || len(activity) != 1 || String(activity[0], "id") != "01" {
		t.Fatalf("ordinary history differs from NFT feed: %v %v", activity, err)
	}
	offers, err := db.RecentOffers(ctx, 100)
	if err != nil || len(offers) != 2 {
		t.Fatalf("coin-target or collection-offer scope: %v %v", offers, err)
	}
	for _, offer := range offers {
		if String(offer, "id") == "02" {
			t.Fatal("known coin exact offer escaped filter", offer)
		}
	}
	if err := db.RefreshHome(ctx); err != nil {
		t.Fatal(err)
	}
	home, err := db.Home(ctx)
	if err != nil {
		t.Fatal(err)
	}
	top := home["topSold"].(Document)["1"].([]any)
	if len(top) != 1 || String(top[0].(Document), "id") != "01" {
		t.Fatal("coin sale escaped homepage filter", top)
	}
}

func TestSearchRanksGenuineCollectionFirstAndSurvivesSlowAssetScan(t *testing.T) {
	db, ctx := catalogDB(t), context.Background()
	real, fake := strings.Repeat("d", 56), strings.Repeat("e", 56)
	for _, c := range []struct {
		policy, title string
		nfts          int
	}{{fake, "SpaceBudz Fake Club", 5}, {real, "SpaceBudz", 10000}, {strings.Repeat("f", 56), "SpaceBudz", 3}} {
		if _, err := db.Pool.Exec(ctx, `INSERT INTO collections(chain,policy_id,title,nft_count,body) VALUES('cardano',$1,$2,$3,$4::jsonb)`, c.policy, c.title, c.nfts, JSON(Document{"policyId": c.policy, "title": c.title})); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := db.Search(ctx, "spacebudz")
	if err != nil || len(rows) < 3 || String(rows[0], "href") != "/collections/cardano/"+real {
		t.Fatalf("genuine collection not first: %v %v", rows, err)
	}
	// A deadline that expires inside the asset query keeps the collection hits.
	old := assetSearchBudget
	assetSearchBudget = time.Nanosecond
	defer func() { assetSearchBudget = old }()
	rows, err = db.Search(ctx, "spacebudz")
	if err != nil || len(rows) < 3 || String(rows[0], "href") != "/collections/cardano/"+real {
		t.Fatalf("asset timeout dropped collections: %v %v", rows, err)
	}
}

func TestSearchPageCarriesImageUnitsAndPagesWithinDeadline(t *testing.T) {
	db, ctx := catalogDB(t), context.Background()
	policy := strings.Repeat("a", 56)
	logoUnit := strings.Repeat("b", 56) + "01"
	if _, err := db.Pool.Exec(ctx, `INSERT INTO collections(chain,policy_id,title,nft_count,body) VALUES('cardano',$1,'Paged Club',9,$2::jsonb)`, policy, JSON(Document{"policyId": policy, "title": "Paged Club", "logoUnit": logoUnit})); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		unit := policy + fmt.Sprintf("%02x", i)
		if err := UpsertAsset(ctx, db.Pool, Document{"unit": unit, "name": fmt.Sprintf("Paged Club #%d", i), "quantity": "1", "complete": true, "image": "ipfs://x", "createdAtSlot": 1}); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now()
	rows, _, err := db.SearchPage(ctx, "paged club", "", 30, 0)
	if err != nil || time.Since(start) > 750*time.Millisecond+250*time.Millisecond {
		t.Fatalf("mixed search: %v %v", err, time.Since(start))
	}
	if len(rows) == 0 || String(rows[0], "kind") != "collection" || String(rows[0], "unit") != logoUnit {
		t.Fatalf("collection hit lacks logo unit: %v", rows)
	}
	for _, r := range rows[1:] {
		if String(r, "kind") != "asset" || !strings.HasPrefix(String(r, "unit"), policy) {
			t.Fatalf("asset hit lacks unit: %v", r)
		}
	}
	// Pages are unsorted but must tile the match set: no repeats, none missing.
	seen := map[string]bool{}
	for off := 0; off < 6; off += 2 {
		page, _, err := db.SearchPage(ctx, "paged club", "asset", 2, off)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range page {
			if seen[String(r, "unit")] {
				t.Fatalf("asset repeated across pages: %v", r)
			}
			seen[String(r, "unit")] = true
		}
	}
	if len(seen) != 5 {
		t.Fatalf("asset pages cover %d of 5 matches", len(seen))
	}
	if only, _, err := db.SearchPage(ctx, "paged club", "collection", 5, 0); err != nil || len(only) != 1 {
		t.Fatalf("collection filter: %v %v", only, err)
	}
	// An expired asset budget still answers with the collection hit.
	old := assetSearchBudget
	assetSearchBudget = time.Nanosecond
	defer func() { assetSearchBudget = old }()
	if rows, _, err := db.SearchPage(ctx, "paged club", "", 30, 0); err != nil || len(rows) < 1 {
		t.Fatalf("asset timeout dropped collection: %v %v", rows, err)
	}
}
