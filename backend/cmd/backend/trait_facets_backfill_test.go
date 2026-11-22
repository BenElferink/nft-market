package main

import (
	"context"
	"io"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/baseline"
	"github.com/benelferink/nft-market/backend/internal/maintenance"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/internal/testdb"
	"github.com/jackc/pgx/v5"
)

func TestInstallCollectionTraitFacetsCommand(t *testing.T) {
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
	defer admin.Close(context.Background())
	drop := func(c context.Context) { admin.Exec(c, "DROP DATABASE IF EXISTS aggro_cmd_facets WITH (FORCE)") }
	drop(ctx)
	defer drop(context.Background())
	if _, err = admin.Exec(ctx, "CREATE DATABASE aggro_cmd_facets"); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(raw)
	u.Path = "/aggro_cmd_facets"
	owner, err := pgx.Connect(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close(context.Background())
	if err = baseline.ProvisionGroups(ctx, owner); err != nil {
		t.Fatal(err)
	}
	if _, err = baseline.Install(ctx, owner); err != nil {
		t.Fatal(err)
	}
	// The state of a database installed before the upgrade existed.
	if _, err = owner.Exec(ctx, "DROP TABLE catalogue.collection_trait_facets,catalogue.collection_trait_facet_sets"); err != nil {
		t.Fatal(err)
	}
	if !fixedUpgrade("install-collection-trait-facets-v1") {
		t.Fatal("install is not a fixed owner command")
	}
	for _, want := range []bool{true, false} {
		got, err := runFixedUpgrade(ctx, "install-collection-trait-facets-v1", owner)
		if err != nil || len(got) != 4 || got["applied"] != want || got["upgrade"] != baseline.CollectionTraitFacetsUpgrade || got["baseIdentity"] != baseline.Identity || got["tradingEnabled"] != false {
			t.Fatal(got, err)
		}
	}
}

func TestTraitFacetsArguments(t *testing.T) {
	for _, bad := range [][]string{{"extra"}, {"--dry-run", "--apply"}, {"--sleep", "-1s"}, {"--sleep", "2m"}, {"--batch-size", "5"}} {
		if _, err := parseTraitFacetsArguments(bad); err == nil {
			t.Fatal("accepted", bad)
		}
	}
	opt, err := parseTraitFacetsArguments(nil)
	if err != nil || opt.Apply || opt.All || opt.Sleep != traitFacetsDefaultSleep {
		t.Fatal("dry run is not the default", opt, err)
	}
}

func TestTraitFacetsBackfill(t *testing.T) {
	db := &store.DB{Pool: testdb.Open(t)}
	ctx := context.Background()
	first, empty, last := strings.Repeat("a", 56), strings.Repeat("b", 56), strings.Repeat("c", 56)
	for _, p := range []string{first, empty, last} {
		mustExec(t, db.Pool, `INSERT INTO collections(chain,policy_id,updated_at,body) VALUES('cardano',$1,7,'{}')`, p)
		if p != empty {
			mustExec(t, db.Pool, `INSERT INTO assets(chain,unit,policy_id,asset_name,quantity,body) VALUES('cardano',$1::text||'01',$1,'01','1','{"traits":[{"trait":"T","value":"v"}]}')`, p)
		}
	}
	count := func(sql string) int64 {
		t.Helper()
		var n int64
		if err := db.Pool.QueryRow(ctx, sql).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	run := func(args ...string) store.Document {
		t.Helper()
		value, err := traitFacetsOperator(ctx, db, append([]string{"--sleep", "0"}, args...), io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		fence, err := maintenance.ReadFence(ctx, db.Pool)
		if err != nil || fence.Kind != "" {
			t.Fatal("fence retained", fence, err)
		}
		return value
	}
	dry := run()
	if dry["before"].(store.Document)["pending"] != int64(3) || count(`SELECT count(*) FROM collection_trait_facet_sets`) != 0 {
		t.Fatal("dry run wrote", dry)
	}
	applied := run("--apply")
	if applied["refreshed"] != int64(3) || applied["after"].(store.Document)["pending"] != int64(0) ||
		count(`SELECT count(*) FROM collection_trait_facets`) != 2 || count(`SELECT count(*) FROM collection_trait_facet_sets`) != 3 {
		t.Fatal("backfill incomplete", applied)
	}
	// Facets only: the aggregation, updated_at (sitemap) and queue are untouched.
	if count(`SELECT count(*) FROM collections WHERE updated_at=7 AND nft_count IS NULL`) != 3 || count(`SELECT count(*) FROM indexer_jobs`) != 0 {
		t.Fatal("backfill did more than facets")
	}
	if again := run("--apply"); again["refreshed"] != int64(0) {
		t.Fatal("rerun was not a no-op", again)
	}

	// An interrupted run resumes at what is pending; --all repairs sets an older
	// broker left stale.
	mustExec(t, db.Pool, `DELETE FROM collection_trait_facet_sets WHERE policy_id=$1`, last)
	mustExec(t, db.Pool, `UPDATE assets SET body='{"traits":[{"trait":"T","value":"w"}]}'`)
	if resumed := run("--apply"); resumed["refreshed"] != int64(1) || count(`SELECT count(*) FROM collection_trait_facets WHERE value='w'`) != 1 {
		t.Fatal("resume", resumed)
	}
	if all := run("--apply", "--all"); all["refreshed"] != int64(3) || count(`SELECT count(*) FROM collection_trait_facets WHERE value='w'`) != 2 || count(`SELECT count(*) FROM collection_trait_facets`) != 2 {
		t.Fatal("--all did not repair", all)
	}

	if _, err := runTraitFacetsBackfill(ctx, db.Pool, traitFacetsOptions{Apply: true}, io.Discard); err == nil {
		t.Fatal("unfenced apply accepted")
	}
	if _, err := backfillTraitFacets(ctx, db.Pool, maintenance.Fence{Kind: "repair", Owner: "collection-trait-facets-backfill:stale", Token: 1}, first, true); err == nil {
		t.Fatal("stale owner accepted")
	}
}
