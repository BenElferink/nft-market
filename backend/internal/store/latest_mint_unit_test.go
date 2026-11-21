package store

import (
	"context"
	"strings"
	"testing"
)

func TestLatestMintUnitIsExposedExcludesReferencesAndStaysAbsentWithoutMint(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	p := strings.Repeat("c", 56)
	// The CIP-68 reference token is newest but must never be the latest mint.
	catalogAsset(t, db, p, "000de14001", "1", "Clay #1", "ipfs://user", 10)
	catalogAsset(t, db, p, "000643b001", "1", "Clay #1", "ipfs://reference", 30)
	catalogAsset(t, db, p, "000de14002", "1", "Clay #2", "ipfs://latest", 20)
	refresh(t, db, p)
	want := p + "000de14002"
	stored, err := db.Collection(ctx, p)
	if err != nil || String(stored, "latestMintUnit") != want || String(stored, "latestMintImage") != "ipfs://latest" {
		t.Fatalf("stored collection body: %v %v", stored, err)
	}
	desk, err := db.Desk(ctx, p, 50, 0)
	if err != nil || desk["latestMintUnit"] != want || desk["collection"].(Document)["latestMintUnit"] != want {
		t.Fatalf("desk: %v %v", desk, err)
	}
	browse, err := db.BrowseDesk(ctx, p, BrowseOptions{View: "all", Limit: 50, Traits: []Document{}})
	if err != nil || browse["latestMintUnit"] != want || browse["collection"].(Document)["latestMintUnit"] != want {
		t.Fatalf("browse desk: %v %v", browse, err)
	}

	// No NFT with an image: the key is absent everywhere, and a stale stored unit is dropped.
	for _, name := range []string{"000de14001", "000de14002"} {
		catalogAsset(t, db, p, name, "1", "Clay", "", 10)
	}
	refresh(t, db, p)
	stored, err = db.Collection(ctx, p)
	if _, has := stored["latestMintUnit"]; err != nil || has {
		t.Fatalf("stale unit kept after mint lost its image: %v %v", stored, err)
	}
	desk, err = db.Desk(ctx, p, 50, 0)
	if _, has := desk["latestMintUnit"]; err != nil || has {
		t.Fatalf("desk top level: %v %v", desk, err)
	}
	if _, has := desk["collection"].(Document)["latestMintUnit"]; has {
		t.Fatalf("desk collection: %v", desk)
	}
}
