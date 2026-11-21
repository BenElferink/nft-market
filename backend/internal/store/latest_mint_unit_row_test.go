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
	// The desk's latestMintImage (LatestMint) must name the same row on ties,
	// so the storefront classifies the unit's own image.
	if latest, err := db.LatestMint(ctx, p); err != nil || latest != String(stored, "latestMintImage") {
		t.Fatalf("LatestMint %q differs from stored latestMintImage %q: %v", latest, String(stored, "latestMintImage"), err)
	}
	for _, browse := range []bool{false, true} {
		doc := deskFor(t, db, p, browse)
		if doc["latestMintUnit"] != unit || doc["collection"].(Document)["latestMintUnit"] != unit {
			t.Fatalf("browse=%v desk unit differs from stored %q: %v", browse, unit, doc)
		}
	}
}

func TestLatestMintUnitOmittedWhenNewestRowIsNotAnOrdinaryNFT(t *testing.T) {
	db := catalogDB(t)
	type row struct {
		name, qty, image string
		slot             int64
	}
	cases := map[string][]row{
		"e": {{"000de14001", "1", "ipfs://nft", 10}, {"0014df1001", "7", "ipfs://ft", 20}},  // newest is a 333 fungible token
		"f": {{"01", "5", "ipfs://ed1", 10}, {"02", "9", "ipfs://ed2", 20}},                 // editions only
		"9": {{"000de14001", "1", "ipfs://nft", 10}, {"001bc28001", "1", "ipfs://rft", 20}}, // newest is a 444 RFT
	}
	for ch, rows := range cases {
		p := strings.Repeat(ch, 56)
		for _, r := range rows {
			catalogAsset(t, db, p, r.name, r.qty, "Name", r.image, r.slot)
		}
		refresh(t, db, p)
		stored, err := db.Collection(context.Background(), p)
		if _, has := stored["latestMintUnit"]; err != nil || has {
			t.Fatalf("%s stored: %v %v", ch, stored, err)
		}
		if String(stored, "latestMintImage") == "" {
			t.Fatalf("%s: legacy stored image lost: %v", ch, stored)
		}
		for _, browse := range []bool{false, true} {
			doc := deskFor(t, db, p, browse)
			if _, has := doc["latestMintUnit"]; has {
				t.Fatalf("%s browse=%v top-level unit sent: %v", ch, browse, doc)
			}
			if _, has := doc["collection"].(Document)["latestMintUnit"]; has {
				t.Fatalf("%s browse=%v collection unit sent: %v", ch, browse, doc)
			}
		}
	}
}
