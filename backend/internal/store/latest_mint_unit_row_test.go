package store

import (
	"context"
	"strings"
	"testing"
)

func deskFor(t *testing.T, db *DB, p string, browse bool) Document {
	t.Helper()
	var doc Document
	var err error
	if browse {
		doc, err = db.BrowseDesk(context.Background(), p, BrowseOptions{View: "all", Limit: 50, Traits: []Document{}})
	} else {
		doc, err = db.Desk(context.Background(), p, 50, 0)
	}
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestLatestMintUnitSameRowForDeskAndStoredBodyOnTies(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	p := strings.Repeat("d", 56)
	// Same slot and fetched_at: one shared order breaks the tie for both paths.
	catalogAsset(t, db, p, "01", "1", "Tie #1", "ipfs://one", 50)
	catalogAsset(t, db, p, "02", "1", "Tie #2", "ipfs://two", 50)
	refresh(t, db, p)
	stored, err := db.Collection(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	unit := String(stored, "latestMintUnit")
	var image string
	if err = db.Pool.QueryRow(ctx, `SELECT image FROM assets WHERE unit=$1`, unit).Scan(&image); err != nil || unit == "" || image != String(stored, "logo") {
		t.Fatalf("stored unit %q and logo come from different rows: %v image=%q %v", unit, stored, image, err)
	}
	// The desk's latestMintImage and unit (LatestMint) must name the same row on
	// ties, so the storefront classifies the unit's own image.
	if latest, latestUnit, err := db.LatestMint(ctx, p); err != nil || latest != String(stored, "latestMintImage") || latestUnit != unit {
		t.Fatalf("LatestMint %q %q differs from stored %q %q: %v", latest, latestUnit, String(stored, "latestMintImage"), unit, err)
	}
	for _, browse := range []bool{false, true} {
		doc := deskFor(t, db, p, browse)
		if doc["latestMintUnit"] != unit || doc["collection"].(Document)["latestMintUnit"] != unit {
			t.Fatalf("browse=%v desk unit differs from stored %q: %v", browse, unit, doc)
		}
	}
}

// A newer imaged token, RFT or edition never supplies a collection's art while
// an imaged NFT exists: logo, banner, latestMintImage and the unit are all the
// newest NFT's. Only a policy with no imaged NFT keeps art without a unit (#282).
func TestLatestMintIsNewestNFTWhateverNewerTokensExist(t *testing.T) {
	db := catalogDB(t)
	type row struct {
		name, qty, image string
		slot             int64
	}
	cases := map[string]struct {
		rows            []row
		image, wantUnit string
	}{
		"e": {[]row{{"000de14001", "1", "ipfs://nft", 10}, {"0014df1001", "7", "ipfs://ft", 20}}, "ipfs://nft", "000de14001"},  // newer 333 fungible token
		"9": {[]row{{"000de14001", "1", "ipfs://nft", 10}, {"001bc28001", "1", "ipfs://rft", 20}}, "ipfs://nft", "000de14001"}, // newer 444 RFT
		"8": {[]row{{"01", "1", "ipfs://nft", 10}, {"02", "9", "ipfs://ed", 20}}, "ipfs://nft", "01"},                          // newer edition (quantity above 1)
		"f": {[]row{{"01", "5", "ipfs://ed1", 10}, {"02", "9", "ipfs://ed2", 20}}, "ipfs://ed2", ""},                           // editions only: art, no unit
	}
	for ch, c := range cases {
		p := strings.Repeat(ch, 56)
		for _, r := range c.rows {
			catalogAsset(t, db, p, r.name, r.qty, "Name", r.image, r.slot)
		}
		refresh(t, db, p)
		wantUnit := ""
		if c.wantUnit != "" {
			wantUnit = p + c.wantUnit
		}
		stored, err := db.Collection(context.Background(), p)
		if err != nil || String(stored, "latestMintUnit") != wantUnit || String(stored, "latestMintImage") != c.image || String(stored, "logo") != c.image || String(stored, "banner") != c.image {
			t.Fatalf("%s stored: %v %v", ch, stored, err)
		}
		if String(stored, "logoUnit") != wantUnit || String(stored, "bannerUnit") != wantUnit {
			t.Fatalf("%s art units: %v", ch, stored)
		}
		for _, browse := range []bool{false, true} {
			doc := deskFor(t, db, p, browse)
			if String(doc, "latestMintUnit") != wantUnit || String(doc["collection"].(Document), "latestMintUnit") != wantUnit || doc["latestMintImage"] != c.image {
				t.Fatalf("%s browse=%v desk: %v", ch, browse, doc)
			}
		}
		// mint-image: the image is the unit's own image.
		image, unit, err := db.StoredLatestMint(context.Background(), p)
		if err != nil || image != c.image || unit != wantUnit {
			t.Fatalf("%s mint-image: %q %q %v", ch, image, unit, err)
		}
		if unit != "" {
			var own string
			if err = db.Pool.QueryRow(context.Background(), `SELECT image FROM assets WHERE unit=$1`, unit).Scan(&own); err != nil || own != image {
				t.Fatalf("%s: mint-image image %q is not the image of unit %q (%q): %v", ch, image, unit, own, err)
			}
		}
	}
}
