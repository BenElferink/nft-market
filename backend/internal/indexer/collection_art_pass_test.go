package indexer

import (
	"context"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

// The periodic pass re-derives a collection whose stored art was taken from a
// fungible token and so has no unit (#282), without any owner-run backfill.
func TestPeriodicMediaPassRederivesTokenArtWithoutUnit(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	p := strings.Repeat("c", 56)
	for _, a := range []struct {
		name, qty, image string
		slot             int64
	}{{"000de14001", "1", "ipfs://nft1", 10}, {"000de14002", "1", "ipfs://nft2", 20}, {"0014df1001", "5000", "ipfs://token", 30}} {
		if err := store.UpsertAsset(ctx, e.DB.Pool, store.Document{"unit": p + a.name, "policyId": p, "assetName": a.name, "quantity": a.qty, "name": "n", "image": a.image, "createdAtSlot": a.slot, "fetchedAt": int64(1), "complete": true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error { return store.RefreshCollection(ctx, tx, p) }); err != nil {
		t.Fatal(err)
	}
	// The row as the previous rule left it: the token's image, no unit.
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE collections SET logo='ipfs://token',banner='ipfs://token',body=(body-ARRAY['latestMintUnit','logoUnit','bannerUnit','mediaUnitsFor'])||'{"logo":"ipfs://token","banner":"ipfs://token","latestMintImage":"ipfs://token"}'::jsonb WHERE policy_id=$1`, p); err != nil {
		t.Fatal(err)
	}
	e.collectionMediaPasses(ctx)
	c, err := e.DB.Collection(ctx, p)
	want := p + "000de14002"
	if err != nil || store.String(c, "logo") != "ipfs://nft2" || store.String(c, "logoUnit") != want || store.String(c, "bannerUnit") != want || store.String(c, "latestMintUnit") != want {
		t.Fatalf("periodic pass left %v (%v)", c, err)
	}
	// Settled: a second pass has nothing to do.
	if n, err := e.DB.BackfillCollectionArt(ctx, 50); err != nil || n != 0 {
		t.Fatalf("second pass settled %d: %v", n, err)
	}
}
