package main

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/baseline"
	"github.com/jackc/pgx/v5"
)

// The reclaim upgrade and revert commands against a real PG18 owner connection;
// only the Render owner-URL admission gate is bypassed.
func TestUTxORPCReclaimCommandsReportFields(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL absent; PostgreSQL18 integration not run")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	admin, err := pgx.Connect(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	cleanup := func(c context.Context) {
		admin.Exec(c, "DROP DATABASE IF EXISTS aggro_cmd_reclaim WITH (FORCE)")
		admin.Exec(c, "DROP OWNED BY aggro_render_console")
		admin.Exec(c, "DROP ROLE IF EXISTS aggro_render_console")
	}
	cleanup(ctx)
	// Runs after the deferred owner close; admin must still be open here, or a
	// leftover database keeps console grants that break the retirement test.
	t.Cleanup(func() {
		cleanup(context.Background())
		admin.Close(context.Background())
	})
	if _, err = admin.Exec(ctx, "CREATE DATABASE aggro_cmd_reclaim"); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(raw)
	u.Path = "/aggro_cmd_reclaim"
	owner, err := pgx.Connect(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close(ctx)
	if err = baseline.ProvisionGroups(ctx, owner); err != nil {
		t.Fatal(err)
	}
	if installed, err := baseline.Apply(ctx, owner); err != nil || !installed {
		t.Fatal(installed, err)
	}
	if _, err = baseline.ApplyProviderRecoveryUpgrade(ctx, owner); err != nil {
		t.Fatal(err)
	}
	run := func(name string) map[string]any {
		t.Helper()
		doc, err := runFixedUpgrade(ctx, name, owner)
		if err != nil {
			t.Fatal(name, err)
		}
		raw, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]any
		if err = json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	expect := func(got, want map[string]any) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("unexpected fields: %v", got)
		}
		for key, value := range want {
			if got[key] != value {
				t.Fatalf("%s = %v, want %v in %v", key, got[key], value, got)
			}
		}
	}
	sha := baseline.UTxORPCReclaimSHA256()
	for _, applied := range []bool{true, false} {
		expect(run("upgrade-utxorpc-reclaim-v1"), map[string]any{"upgrade": baseline.UTxORPCReclaimUpgrade, "artifactSHA256": sha, "applied": applied, "baseIdentity": baseline.Identity, "tradingEnabled": false})
	}
	for _, reverted := range []bool{true, false} {
		expect(run("revert-utxorpc-reclaim-v1"), map[string]any{"upgrade": baseline.UTxORPCReclaimUpgrade, "reverted": reverted, "baseIdentity": baseline.Identity, "tradingEnabled": false})
	}
	if err = baseline.VerifyForwardUpgrade(ctx, owner); err != nil {
		t.Fatal(err)
	}
}
