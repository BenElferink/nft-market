package baseline_test

import (
	"context"
	"testing"

	"github.com/benelferink/nft-market/backend/baseline"
)

func TestMetadataDatumIndexAdditiveOwnerInstallation(t *testing.T) {
	c := baseOnly(t)
	ctx := context.Background()
	if err := baseline.VerifyMetadataDatumIndex(ctx, c); err == nil {
		t.Fatal("missing index admitted")
	}
	var before, after string
	if err := c.QueryRow(ctx, `SELECT sha256 FROM operations.database_identity`).Scan(&before); err != nil {
		t.Fatal(err)
	}
	for _, want := range []bool{true, false} {
		if applied, err := baseline.InstallMetadataDatumIndex(ctx, c); err != nil || applied != want {
			t.Fatal(applied, err)
		}
	}
	if err := c.QueryRow(ctx, `SELECT sha256 FROM operations.database_identity`).Scan(&after); err != nil || before != after {
		t.Fatal("base receipt changed", err)
	}
	exec(t, c, "SET ROLE aggro_render_broker")
	if err := baseline.VerifyMetadataDatumIndex(ctx, c); err != nil {
		t.Fatal(err)
	}
	if applied, err := baseline.InstallMetadataDatumIndex(ctx, c); err == nil || applied {
		t.Fatal("runtime installed index", applied, err)
	}
	exec(t, c, "RESET ROLE")
	exec(t, c, "DROP INDEX catalogue.chain_history_datum_metadata_page")
	exec(t, c, "CREATE INDEX chain_history_datum_metadata_page ON catalogue.chain_history_outputs(outref)")
	if applied, err := baseline.InstallMetadataDatumIndex(ctx, c); err == nil || applied {
		t.Fatal("mismatched index silently replaced", applied, err)
	}
	if err := baseline.VerifyMetadataDatumIndex(ctx, c); err == nil {
		t.Fatal("mismatched index admitted")
	}
}
