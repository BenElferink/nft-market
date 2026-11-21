package indexer

import (
	"context"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/store"
)

// A retained per-asset receipt that finds the latest-mint asset burned must fix
// the artwork in its own commit, never advertising a deleted latestMintUnit
// until the deferred job runs, and must not touch assets_complete.
func TestSyncHistoryAssetKeepsArtworkExactBeforeRefresh(t *testing.T) {
	e := integrationEngine(t)
	e.Provider.Config.HistorySource = "ogmios"
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	seedHistoryCursor(t, e, 5000)
	commitHistoryPull(t, e, []Block{
		{Slot: 100, Transactions: []store.Document{metadataTx(p, "01", "1", store.Document{"name": "Series 1", "image": "https://example.com/first"})}},
		{Slot: 200, Transactions: []store.Document{metadataTx(p, "02", "1", store.Document{"name": "Series 2", "image": "https://example.com/latest"})}},
	})
	drainCollectionRefresh(t, e)
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE collections SET assets_complete=true,body=body||'{"assetsComplete":true}'::jsonb WHERE policy_id=$1`, p); err != nil {
		t.Fatal(err)
	}
	var unit string
	if err := e.DB.Pool.QueryRow(ctx, `SELECT body->>'latestMintUnit' FROM collections WHERE policy_id=$1`, p).Scan(&unit); err != nil || unit != p+"02" {
		t.Fatal("fixture latest mint", unit, err)
	}
	// The ledger now shows the latest asset burned; only the receipt will notice.
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_history_assets SET quantity=0 WHERE unit=$1`, p+"02"); err != nil {
		t.Fatal(err)
	}
	if err := e.Process(ctx, claimWork(t, e, Work{Kind: "sync-asset", Policy: p, Unit: p + "02"})); err != nil {
		t.Fatal(err)
	}
	var logo, banner, latestImage, latestUnit, bodyComplete string
	var complete bool
	var deleted int
	if err := e.DB.Pool.QueryRow(ctx, `SELECT logo,banner,COALESCE(body->>'latestMintImage',''),COALESCE(body->>'latestMintUnit',''),assets_complete,body->>'assetsComplete',(SELECT count(*) FROM assets WHERE unit=$2) FROM collections WHERE policy_id=$1`, p, p+"02").Scan(&logo, &banner, &latestImage, &latestUnit, &complete, &bodyComplete, &deleted); err != nil {
		t.Fatal(err)
	}
	if deleted != 0 {
		t.Fatal("receipt did not delete the burned asset")
	}
	const first = "https://example.com/first"
	if logo != first || banner != first || latestImage != first || latestUnit != p+"01" || !complete || bodyComplete != "true" {
		t.Fatal("artwork not exact before refresh", logo, banner, latestImage, latestUnit, complete, bodyComplete)
	}
	if pending := pendingCollectionRefreshes(t, e); pending[p] != 1 {
		t.Fatal("aggregation not queued", pending)
	}
}
