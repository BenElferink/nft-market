package baseline_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/baseline"
	"github.com/jackc/pgx/v5"
)

func TestAssetsDeskNameIndexInstallEqualsFreshInstall(t *testing.T) {
	ctx := context.Background()
	c := fixture(t)
	apply(t, c)
	if err := baseline.VerifyAssetsDeskNameIndex(ctx, c); err != nil {
		t.Fatal("fresh install has no desk index", err)
	}
	fresh, freshReceipts := catalogFacts(t, c, false), receipts(t, c)
	c = preFacets(t)
	if _, err := baseline.ApplyCollectionTraitFacets(ctx, c); err != nil {
		t.Fatal(err)
	}
	if _, err := baseline.ApplyUTxORPCReclaim(ctx, c); err != nil {
		t.Fatal(err)
	}
	exec(t, c, `INSERT INTO catalogue.assets(chain,unit,policy_id,asset_name,quantity,name,body) VALUES
 ('cardano',repeat('a',56)||'01',repeat('a',56),'01','1','One','{}'),('cardano',repeat('a',56)||'000643b001',repeat('a',56),'000643b001','1','Ref','{}')`)
	if err := baseline.VerifyAssetsDeskNameIndex(ctx, c); err == nil {
		t.Fatal("database without the desk index admitted")
	}
	for _, want := range []bool{true, false} {
		if applied, err := baseline.InstallAssetsDeskNameIndex(ctx, c); err != nil || applied != want {
			t.Fatal(applied, err)
		}
	}
	exec(t, c, `DELETE FROM catalogue.assets`)
	if _, err := baseline.ApplyProviderFlexibleOgmios(ctx, c); err != nil {
		t.Fatal(err)
	}
	if got := catalogFacts(t, c, false); got != fresh {
		t.Fatalf("catalogs differ:\n%s", factsDiff(fresh, got))
	}
	// Additive: no receipt, so a previous image still starts after the install.
	if got := receipts(t, c); got != freshReceipts {
		t.Fatal("index install changed the receipts", got)
	}
	if err := baseline.VerifyForwardUpgrade(ctx, c); err != nil {
		t.Fatal("previous runtime admission broken", err)
	}
	// The runtime roles can check it, as the API does at startup.
	exec(t, c, "SET ROLE aggro_render_api")
	if err := baseline.VerifyAssetsDeskNameIndex(ctx, c); err != nil {
		t.Fatal("api role cannot verify the desk index", err)
	}
	exec(t, c, "RESET ROLE")
}

func TestAssetsDeskNameIndexRefusesADifferentIndexOrBusyFence(t *testing.T) {
	ctx := context.Background()
	c := preFacets(t)
	// An index of that name that differs (or one left INVALID by a cancelled
	// build) is refused, never dropped or rebuilt.
	exec(t, c, `CREATE INDEX assets_desk_name ON catalogue.assets (policy_id)`)
	if applied, err := baseline.InstallAssetsDeskNameIndex(ctx, c); err == nil || applied {
		t.Fatal("differing index accepted", applied, err)
	}
	var def string
	if err := c.QueryRow(ctx, `SELECT pg_get_indexdef('catalogue.assets_desk_name'::regclass)`).Scan(&def); err != nil || !strings.HasSuffix(def, "(policy_id)") {
		t.Fatal("differing index was replaced", def, err)
	}
	exec(t, c, `DROP INDEX catalogue.assets_desk_name`)
	// Another maintenance operation holds the fence.
	other, err := pgx.Connect(ctx, os.Getenv("BASELINE_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close(ctx)
	exec(t, other, `SELECT pg_advisory_lock(1095191378)`)
	if applied, err := baseline.InstallAssetsDeskNameIndex(ctx, c); err == nil || applied {
		t.Fatal("built beside another maintenance operation", applied, err)
	}
	exec(t, other, `SELECT pg_advisory_unlock(1095191378)`)
	// A bound too short to leave the server its own timeout builds nothing.
	short, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if applied, err := baseline.InstallAssetsDeskNameIndex(short, c); err == nil || applied {
		t.Fatal("built under a bound with no server-side timeout", applied, err)
	}
	exec(t, c, `SELECT 1 WHERE to_regclass('catalogue.assets_desk_name') IS NULL`)
	exec(t, c, `RESET statement_timeout`)
	if applied, err := baseline.InstallAssetsDeskNameIndex(ctx, c); err != nil || !applied {
		t.Fatal(applied, err)
	}
}
