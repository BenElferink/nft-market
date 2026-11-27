package baseline_test

import (
	"context"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/baseline"
	"github.com/jackc/pgx/v5"
)

// preFacets is a live database before this upgrade.
func preFacets(t *testing.T) *pgx.Conn {
	t.Helper()
	c := fixture(t)
	applyPre(t, c)
	if applied, err := retire(c); err != nil || !applied {
		t.Fatal(applied, err)
	}
	return c
}

func TestCollectionTraitFacetsUpgradeEqualsFreshInstall(t *testing.T) {
	ctx := context.Background()
	c := fixture(t)
	apply(t, c)
	if err := baseline.VerifyCollectionTraitFacets(ctx, c); err != nil {
		t.Fatal("fresh install has no facet tables", err)
	}
	fresh, freshReceipts := catalogFacts(t, c, false), receipts(t, c)
	c = preFacets(t)
	if err := baseline.VerifyCollectionTraitFacets(ctx, c); err == nil {
		t.Fatal("database without facet tables admitted")
	}
	for _, want := range []bool{true, false} {
		if applied, err := baseline.ApplyCollectionTraitFacets(ctx, c); err != nil || applied != want {
			t.Fatal(applied, err)
		}
	}
	// The facet upgrade itself writes no receipt; the reclaim receipt below is
	// the fresh install's separate third forward artifact.
	before := receipts(t, c)
	if applied, err := baseline.ApplyUTxORPCReclaim(ctx, c); err != nil || !applied {
		t.Fatal(applied, err)
	}
	if strings.Count(receipts(t, c), "\n") != strings.Count(before, "\n")+1 {
		t.Fatal("facet upgrade wrote a receipt", before)
	}
	if applied, err := baseline.InstallAssetsDeskNameIndex(context.Background(), c); err != nil || !applied {
		t.Fatal("desk index install", applied, err)
	}
	if applied, err := baseline.ApplyProviderFlexibleOgmios(ctx, c); err != nil || !applied {
		t.Fatal("flexible Ogmios routine install", applied, err)
	}
	if got := catalogFacts(t, c, false); got != fresh {
		t.Fatalf("catalogs differ:\n%s", factsDiff(fresh, got))
	}
	// No receipt: released images accept only the two they know, and must keep
	// starting after this upgrade for a code rollback to work.
	if got := receipts(t, c); got != freshReceipts {
		t.Fatal("additive upgrade changed the receipts", got)
	}
	if err := baseline.VerifyForwardUpgrade(ctx, c); err != nil {
		t.Fatal("previous runtime admission broken", err)
	}
}

func TestCollectionTraitFacetsRoleCapabilities(t *testing.T) {
	c := preFacets(t)
	ctx := context.Background()
	if _, err := baseline.ApplyCollectionTraitFacets(ctx, c); err != nil {
		t.Fatal(err)
	}
	const read = "SELECT count(*) FROM catalogue.collection_trait_facets"
	const write = "INSERT INTO catalogue.collection_trait_facets VALUES('cardano','p','T','v',1)"
	const mark = "INSERT INTO catalogue.collection_trait_facet_sets VALUES('cardano','p',now())"
	exec(t, c, "SET ROLE aggro_render_broker")
	if err := baseline.VerifyCollectionTraitFacets(ctx, c); err != nil {
		t.Fatal("broker cannot verify", err)
	}
	exec(t, c, write)
	exec(t, c, mark)
	exec(t, c, read)
	exec(t, c, "DELETE FROM catalogue.collection_trait_facets")
	expectDenied(t, c, "TRUNCATE catalogue.collection_trait_facets")
	exec(t, c, "RESET ROLE")
	for _, role := range []string{"aggro_render_api", "aggro_render_backup"} {
		exec(t, c, "SET ROLE "+role)
		exec(t, c, read)
		expectDenied(t, c, write)
		expectDenied(t, c, "DELETE FROM catalogue.collection_trait_facet_sets")
		if role == "aggro_render_api" {
			if err := baseline.VerifyCollectionTraitFacets(ctx, c); err != nil {
				t.Fatal("API cannot verify", err)
			}
		}
		exec(t, c, "RESET ROLE")
	}
	exec(t, c, "SET ROLE aggro_render_authorizer")
	expectDenied(t, c, read)
	exec(t, c, "RESET ROLE")
}

func TestCollectionTraitFacetsRefusesTampering(t *testing.T) {
	for _, mutation := range []string{
		"DROP TABLE catalogue.collection_trait_facet_sets",
		"DROP TABLE catalogue.collection_trait_facets",
		"DROP INDEX catalogue.collection_trait_facets_policy",
		"CREATE INDEX extra ON catalogue.collection_trait_facets(trait)",
		"ALTER TABLE catalogue.collection_trait_facets ALTER count TYPE integer",
		"ALTER TABLE catalogue.collection_trait_facets ALTER value DROP NOT NULL",
		"ALTER TABLE catalogue.collection_trait_facets ADD extra text",
		"ALTER TABLE catalogue.collection_trait_facets ENABLE ROW LEVEL SECURITY",
		"GRANT SELECT ON catalogue.collection_trait_facets TO PUBLIC",
		"GRANT INSERT ON catalogue.collection_trait_facets TO aggro_render_api",
		"GRANT SELECT ON catalogue.collection_trait_facets TO aggro_render_authorizer",
		"GRANT SELECT ON catalogue.collection_trait_facets TO aggro_render_api WITH GRANT OPTION",
		"GRANT UPDATE(value) ON catalogue.collection_trait_facets TO aggro_render_api",
		"REVOKE SELECT ON catalogue.collection_trait_facets FROM aggro_render_backup",
		"ALTER TABLE catalogue.collection_trait_facets SET UNLOGGED",
		"ALTER TABLE catalogue.collection_trait_facets ALTER value TYPE text COLLATE \"C\"",
		"ALTER TABLE catalogue.collection_trait_facets ALTER count SET DEFAULT 1",
		"ALTER TABLE catalogue.collection_trait_facets ADD CHECK (count>0)",
		"ALTER TABLE catalogue.collection_trait_facets FORCE ROW LEVEL SECURITY",
		"CREATE RULE skip AS ON INSERT TO catalogue.collection_trait_facets DO INSTEAD NOTHING",
		"CREATE TRIGGER skip BEFORE UPDATE ON catalogue.collection_trait_facets FOR EACH ROW EXECUTE FUNCTION suppress_redundant_updates_trigger()",
		"CREATE TABLE catalogue.facets_child() INHERITS (catalogue.collection_trait_facets)",
		"ALTER TABLE catalogue.collection_trait_facets ALTER count ADD GENERATED ALWAYS AS IDENTITY",
		"REVOKE DELETE ON catalogue.collection_trait_facet_sets FROM aggro_render_broker",
		"REVOKE ALL ON catalogue.collection_trait_facets FROM aggro_render_api,aggro_render_broker,aggro_render_backup",
		"ALTER TABLE catalogue.collection_trait_facets DROP chain, DROP policy_id, DROP trait, DROP value, DROP count",
		"ALTER TABLE catalogue.collection_trait_facet_sets DROP CONSTRAINT collection_trait_facet_sets_pkey",
	} {
		t.Run(mutation, func(t *testing.T) {
			c := preFacets(t)
			ctx := context.Background()
			if _, err := baseline.ApplyCollectionTraitFacets(ctx, c); err != nil {
				t.Fatal(err)
			}
			exec(t, c, mutation)
			if err := baseline.VerifyCollectionTraitFacets(ctx, c); err == nil {
				t.Fatal("tampering admitted")
			}
			applied, err := baseline.ApplyCollectionTraitFacets(ctx, c)
			if applied {
				t.Fatal("tampering silently repaired")
			}
			wantRefusal(t, err, "post-state-mismatch")
		})
	}
}

func TestCollectionTraitFacetsRefusesRuntimeFenceAndMissingReceipt(t *testing.T) {
	ctx := context.Background()
	c := baseOnly(t)
	_, err := baseline.ApplyCollectionTraitFacets(ctx, c)
	wantRefusal(t, err, "receipt-mismatch")

	c = preFacets(t)
	exec(t, c, "SET ROLE aggro_render_broker")
	_, err = baseline.ApplyCollectionTraitFacets(ctx, c)
	wantRefusal(t, err, "owner-required")
	exec(t, c, "RESET ROLE")

	blocker, err := pgx.Connect(ctx, c.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close(ctx)
	exec(t, blocker, "SELECT pg_advisory_lock(1095191378)")
	_, err = baseline.ApplyCollectionTraitFacets(ctx, c)
	wantRefusal(t, err, "fence-busy")
	if err := baseline.VerifyCollectionTraitFacets(ctx, c); err == nil {
		t.Fatal("refusal created tables")
	}
}
