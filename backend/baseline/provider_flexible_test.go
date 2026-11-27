package baseline_test

import (
	"context"
	"testing"

	"github.com/benelferink/nft-market/backend/baseline"
)

// The Flexible upgrade on a live database equals a fresh install, writes no
// receipt and leaves every routine an older image verifies untouched, so a
// previous image keeps starting after it (#365).
func TestProviderFlexibleOgmiosUpgradeEqualsFreshInstall(t *testing.T) {
	ctx := context.Background()
	c := fixture(t)
	apply(t, c)
	if err := baseline.VerifyProviderFlexibleOgmios(ctx, c); err != nil {
		t.Fatal("fresh install has no flexible routine", err)
	}
	fresh, freshReceipts := catalogFacts(t, c, false), receipts(t, c)
	c = preFacets(t)
	if _, err := baseline.ApplyCollectionTraitFacets(ctx, c); err != nil {
		t.Fatal(err)
	}
	if _, err := baseline.ApplyUTxORPCReclaim(ctx, c); err != nil {
		t.Fatal(err)
	}
	if _, err := baseline.InstallAssetsDeskNameIndex(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err := baseline.VerifyProviderFlexibleOgmios(ctx, c); err == nil {
		t.Fatal("database without the flexible routine admitted")
	}
	before := receipts(t, c)
	for _, want := range []bool{true, false} {
		if applied, err := baseline.ApplyProviderFlexibleOgmios(ctx, c); err != nil || applied != want {
			t.Fatal(applied, err)
		}
	}
	if got := receipts(t, c); got != before || got != freshReceipts {
		t.Fatal("additive upgrade changed the receipts", got)
	}
	if got := catalogFacts(t, c, false); got != fresh {
		t.Fatalf("catalogs differ:\n%s", factsDiff(fresh, got))
	}
	if err := baseline.VerifyForwardUpgrade(ctx, c); err != nil {
		t.Fatal("previous runtime admission broken", err)
	}
	exec(t, c, "SET ROLE aggro_render_broker")
	if err := baseline.VerifyProviderFlexibleOgmios(ctx, c); err != nil {
		t.Fatal("broker cannot verify", err)
	}
	exec(t, c, "RESET ROLE")
	exec(t, c, "SET ROLE aggro_render_api")
	if _, err := c.Exec(ctx, `SELECT * FROM operations.provider_ogmios_flexible_admit('take','mainnet','ogmios',repeat('a',64),5::smallint,0::smallint,repeat('b',32),0::smallint,0,1000,2000)`); err == nil {
		t.Fatal("API role can admit Ogmios sessions directly")
	}
	exec(t, c, "RESET ROLE")
}
