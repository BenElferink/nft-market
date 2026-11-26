package store

import (
	"context"
	"strings"
	"testing"
)

// liveLatestMint is the reference: the whole-policy scan the desk used to run
// on every request. Image and unit come from the same row.
func liveLatestMint(t *testing.T, db *DB, p string) (string, string) {
	t.Helper()
	image, unit, err := db.LatestMint(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	return image, unit
}

func requireDeskLatestMint(t *testing.T, db *DB, p, image, unit string) {
	t.Helper()
	for _, browse := range []bool{false, true} {
		doc := deskFor(t, db, p, browse)
		collection := doc["collection"].(map[string]any)
		gotUnit, hasUnit := doc["latestMintUnit"].(string)
		if doc["latestMintImage"] != image || collection["latestMintImage"] != image || gotUnit != unit || (collection["latestMintUnit"] == nil) != (unit == "") || hasUnit != (unit != "") {
			t.Fatalf("browse=%v want image=%q unit=%q, got %s", browse, image, unit, JSON(doc))
		}
	}
	out, outUnit, err := db.StoredLatestMint(context.Background(), p)
	if err != nil || out != image || outUnit != unit {
		t.Fatalf("StoredLatestMint %q %q %v want %q %q", out, outUnit, err, image, unit)
	}
}

// The desk output equals the whole-policy scan after every refresh, including a
// newer imaged row that is not an ordinary NFT: it never supplies the art, so the
// image and the unit stay the newest NFT's (#282).
func TestDeskLatestMintMatchesLiveScansAfterRefresh(t *testing.T) {
	db := catalogDB(t)
	p := strings.Repeat("b", 56)
	catalogAsset(t, db, p, "01", "1", "Known #1", "ipfs://known/latest.png", 1)
	catalogAsset(t, db, p, "02", "1", "Known #2", "ipfs://known/second.png", 2)
	refresh(t, db, p)
	image, unit := liveLatestMint(t, db, p)
	if image != "ipfs://known/second.png" || unit != p+"02" {
		t.Fatalf("fixture: live scans gave %q %q", image, unit)
	}
	requireDeskLatestMint(t, db, p, image, unit)

	catalogAsset(t, db, p, "03", "7", "Fungible newest", "ipfs://known/fungible.png", 3)
	refresh(t, db, p)
	image, unit = liveLatestMint(t, db, p)
	// The newer imaged row is a fungible token: the art stays the newest NFT's,
	// image and unit together.
	if image != "ipfs://known/second.png" || unit != p+"02" {
		t.Fatalf("fixture: live scans gave %q %q", image, unit)
	}
	requireDeskLatestMint(t, db, p, image, unit)
}

// Editions only: with no imaged NFT the newest imaged edition supplies the art,
// without a unit, and the desk answers the same image the stored row holds.
func TestDeskLatestMintMatchesScansForEditionsOnlyCollection(t *testing.T) {
	db := catalogDB(t)
	p := strings.Repeat("a", 56)
	catalogAsset(t, db, p, "01", "5", "Edition", "ipfs://edition.png", 1)
	refresh(t, db, p)
	image, unit := liveLatestMint(t, db, p)
	if image != "ipfs://edition.png" || unit != "" {
		t.Fatalf("fixture: live scans gave %q %q", image, unit)
	}
	requireDeskLatestMint(t, db, p, image, unit)
}

// A collection row refreshed before latestMintImage was stored carries no such
// key; the desk then falls back to the scans and still matches them.
func TestDeskLatestMintFallsBackToScansWithoutStoredValue(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	p := strings.Repeat("c", 56)
	catalogAsset(t, db, p, "01", "1", "Old #1", "ipfs://old.png", 1)
	catalogAsset(t, db, p, "02", "1", "Old #2", "ipfs://new.png", 2)
	refresh(t, db, p)
	if _, err := db.Pool.Exec(ctx, `UPDATE collections SET body=body-'latestMintImage'-'latestMintUnit' WHERE policy_id=$1`, p); err != nil {
		t.Fatal(err)
	}
	image, unit := liveLatestMint(t, db, p)
	if image != "ipfs://new.png" || unit != p+"02" {
		t.Fatalf("fixture: live scans gave %q %q", image, unit)
	}
	requireDeskLatestMint(t, db, p, image, unit)
}

// The desk reads the stored value rather than scanning: an asset change that has
// not been refreshed yet does not show until the refresh stores it.
func TestDeskLatestMintReadsStoredValueNotAssets(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	p := strings.Repeat("e", 56)
	catalogAsset(t, db, p, "01", "1", "Known #1", "ipfs://known/latest.png", 1)
	refresh(t, db, p)
	if _, err := db.Pool.Exec(ctx, `UPDATE assets SET image='ipfs://other.png',body=jsonb_set(body,'{image}','"ipfs://other.png"') WHERE policy_id=$1`, p); err != nil {
		t.Fatal(err)
	}
	requireDeskLatestMint(t, db, p, "ipfs://known/latest.png", p+"01")
	refresh(t, db, p)
	requireDeskLatestMint(t, db, p, "ipfs://other.png", p+"01")
}
