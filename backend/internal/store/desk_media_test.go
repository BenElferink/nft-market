package store

import (
	"context"
	"strings"
	"testing"
)

func TestDeskVariantsShareKnownLatestMintWithCollection(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	p := strings.Repeat("b", 56)
	catalogAsset(t, db, p, "01", "1", "Known #1", "ipfs://known/latest.png", 1)
	refresh(t, db, p)
	// Refresh deliberately leaves a stale snapshot; desks must share their newer lookup.
	for _, image := range []string{"ipfs://known/new.png", ""} {
		if _, err := db.Pool.Exec(ctx, `UPDATE assets SET body=jsonb_set(body,'{image}',to_jsonb($1::text)) WHERE policy_id=$2`, image, p); err != nil {
			t.Fatal(err)
		}
		for _, browse := range []bool{false, true} {
			var doc Document
			var err error
			if browse {
				doc, err = db.BrowseDesk(ctx, p, BrowseOptions{View: "all", Limit: 50, Traits: []Document{}})
			} else {
				doc, err = db.Desk(ctx, p, 50, 0)
			}
			if err != nil {
				t.Fatal(err)
			}
			collection := doc["collection"].(map[string]any)
			latest, known := collection["latestMintImage"]
			if !known || latest != image || doc["latestMintImage"] != image {
				t.Fatalf("browse=%v image=%q response=%s", browse, image, JSON(doc))
			}
		}
	}
}
