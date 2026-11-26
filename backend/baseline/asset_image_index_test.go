package baseline_test

import (
	"context"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/baseline"
)

func TestAssetLatestImageIndexAdditiveOwnerInstallation(t *testing.T) {
	ctx := context.Background()
	c := preFacets(t)
	if err := baseline.VerifyAssetLatestImageIndex(ctx, c); err == nil {
		t.Fatal("missing index admitted")
	}
	before := receipts(t, c)
	exec(t, c, `INSERT INTO catalogue.assets(chain,unit,policy_id,asset_name,quantity,image,created_at_slot,body) VALUES
 ('cardano',repeat('a',56)||'01',repeat('a',56),'01','1','ipfs://one',1,'{}'),('cardano',repeat('a',56)||'000643b001',repeat('a',56),'000643b001','1','ipfs://ref',2,'{}')`)
	for _, want := range []bool{true, false} {
		if applied, err := baseline.InstallAssetLatestImageIndex(ctx, c); err != nil || applied != want {
			t.Fatal(applied, err)
		}
	}
	// Exactly the approved definition (#257).
	var def string
	if err := c.QueryRow(ctx, `SELECT pg_get_indexdef('catalogue.assets_policy_latest_image'::regclass)`).Scan(&def); err != nil ||
		def != `CREATE INDEX assets_policy_latest_image ON catalogue.assets USING btree (chain, policy_id, created_at_slot DESC NULLS LAST, fetched_at DESC, asset_name DESC) WHERE (("left"(lower(asset_name), 8) <> '000643b0'::text) AND (image <> ''::text))` {
		t.Fatal("index definition differs", def, err)
	}
	// Additive: no receipt, so a previous image still starts after the install.
	if got := receipts(t, c); got != before {
		t.Fatal("index install changed the receipts", got)
	}
	if err := baseline.VerifyForwardUpgrade(ctx, c); err != nil {
		t.Fatal("previous runtime admission broken", err)
	}
	exec(t, c, "SET ROLE aggro_render_broker")
	if err := baseline.VerifyAssetLatestImageIndex(ctx, c); err != nil {
		t.Fatal("broker role cannot verify the index", err)
	}
	if applied, err := baseline.InstallAssetLatestImageIndex(ctx, c); err == nil || applied {
		t.Fatal("runtime role installed the index", applied, err)
	}
	exec(t, c, "RESET ROLE")
	// Dropping it is the rollback; the command then builds it again.
	exec(t, c, "DROP INDEX catalogue.assets_policy_latest_image")
	if applied, err := baseline.InstallAssetLatestImageIndex(ctx, c); err != nil || !applied {
		t.Fatal("dropped index not rebuilt", applied, err)
	}
	// An index of that name that differs is refused, never dropped or rebuilt.
	exec(t, c, "DROP INDEX catalogue.assets_policy_latest_image")
	exec(t, c, "CREATE INDEX assets_policy_latest_image ON catalogue.assets (policy_id)")
	if applied, err := baseline.InstallAssetLatestImageIndex(ctx, c); err == nil || applied {
		t.Fatal("differing index accepted", applied, err)
	}
	if err := c.QueryRow(ctx, `SELECT pg_get_indexdef('catalogue.assets_policy_latest_image'::regclass)`).Scan(&def); err != nil || !strings.HasSuffix(def, "(policy_id)") {
		t.Fatal("differing index was replaced", def, err)
	}
	if err := baseline.VerifyAssetLatestImageIndex(ctx, c); err == nil {
		t.Fatal("differing index admitted")
	}
}
