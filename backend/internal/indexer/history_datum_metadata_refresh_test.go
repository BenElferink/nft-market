package indexer

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/store"
)

func TestDatumMetadataDefersCollectionRefresh(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	installMetadataIndexFixture(t, e)
	p := fmt.Sprintf("%056x", 1)
	hash := fmt.Sprintf("%064x", 2)
	datum := cborHex(t, store.Document{"name": "recovered", "image": "ipfs://recovered"})
	decoded, err := decodeHistoryTransaction(historyRawTx(hash, []any{}, []any{historyRawOutput(historyAddress(t, "1"), "2000000", p+"000643b000", "1", datum)}, nil), Block{}, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	var datumHash string
	for h := range decoded.Datums {
		datumHash = h
	}
	ref := p + "000643b0" + "0001"
	output := historyRawOutput(historyAddress(t, "1"), "2000000", ref, "1", "")
	output["datumHash"] = datumHash
	raw := historyRawTx(hash, []any{}, []any{output}, store.Document{p: store.Document{ref[56:]: "1", "000de1400001": "1"}})
	persistHistoryFixture(t, e, Block{Slot: 100, Transactions: []store.Document{raw}})
	witness := historyRawTx(fmt.Sprintf("%064x", 3), []any{}, []any{}, nil)
	witness["datums"] = store.Document{datumHash: datum}
	persistHistoryFixture(t, e, Block{Slot: 101, Transactions: []store.Document{witness}})
	// Settle whatever discovery queued so only the metadata page's request remains.
	drainCollectionRefresh(t, e)
	if pending := pendingCollectionRefreshes(t, e); len(pending) != 0 {
		t.Fatal(pending)
	}
	// Sentinel: only an aggregation overwrites it.
	if _, err = e.DB.Pool.Exec(ctx, `UPDATE collections SET on_chain_asset_count=999,assets_complete=true,body=body||'{"assetsComplete":true}'::jsonb WHERE policy_id=$1`, p); err != nil {
		t.Fatal(err)
	}
	if pages := drainMetadataDatumFixtures(t, e); pages == 0 {
		t.Fatal("no metadata page ran")
	}
	var n int
	if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM assets WHERE name='recovered'`).Scan(&n); err != nil || n == 0 {
		t.Fatal("metadata page did not project assets", n, err)
	}
	if pending := pendingCollectionRefreshes(t, e); pending[p] != 1 {
		t.Fatal("metadata repair did not queue a collection refresh", pending)
	}
	// Artwork is exact in the same commit as the page, and completeness is untouched.
	var logo, banner, latest string
	var complete bool
	var bodyComplete string
	if err = e.DB.Pool.QueryRow(ctx, `SELECT logo,banner,COALESCE(body->>'latestMintImage',''),assets_complete,body->>'assetsComplete' FROM collections WHERE policy_id=$1`, p).Scan(&logo, &banner, &latest, &complete, &bodyComplete); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(logo, "/ipfs/recovered") || banner != logo || latest != logo || !complete || bodyComplete != "true" {
		t.Fatal("artwork not exact in the metadata commit", logo, banner, latest, complete, bodyComplete)
	}
	var stale int64
	if err = e.DB.Pool.QueryRow(ctx, `SELECT on_chain_asset_count FROM collections WHERE policy_id=$1`, p).Scan(&stale); err != nil || stale != 999 {
		t.Fatal("metadata repair aggregated inside its commit", stale, n, err)
	}
	if got := drainCollectionRefresh(t, e); got != 1 {
		t.Fatal("jobs", got)
	}
	var total int64
	if err = e.DB.Pool.QueryRow(ctx, `SELECT on_chain_asset_count FROM collections WHERE policy_id=$1`, p).Scan(&total); err != nil || total == 999 {
		t.Fatal("refresh did not aggregate recovered assets", total, n, err)
	}
}
