package indexer

import (
	"context"
	"encoding/hex"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

// Normal discovery between projection pages must cover both sides of the
// retained key cursor without resurrecting burned assets.
func TestHistoryMetadataRepairIngestionBetweenPages(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	e.Provider.Config.HistorySource = "ogmios"
	seedHistoryCursor(t, e, 5000)
	seedMetadataRepair(t, e, 1, 5000, strings.Repeat("e", 64))
	p := strings.Repeat("a", 56)
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_assets(unit,policy_id,quantity,first_slot,updated_slot) SELECT $1||lpad(to_hex(n),4,'0'),$1,1,100,100 FROM generate_series(1,260) n;`, p); err != nil {
		t.Fatal(err)
	}
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO assets(chain,unit,policy_id,quantity,complete,body) SELECT 'cardano',unit,policy_id,'1',false,'{"quantity":"1","complete":false}' FROM chain_history_assets; UPDATE chain_metadata_repair SET state='projecting'`); err != nil {
		t.Fatal(err)
	}
	var pulls atomic.Int64
	server := metadataRepairServer(t, e, nil, "", &pulls)
	defer server.Close()
	if err := e.Process(ctx, claimWork(t, e, Work{Kind: "chain-metadata-repair"})); err != nil {
		t.Fatal(err)
	}
	saved, err := readMetadataRepair(ctx, e.DB.Pool, false)
	if err != nil || saved.State != "projecting" || saved.ProjectedUnit != p+"00fa" {
		t.Fatal(saved, err)
	}
	// One new row behind the cursor, one ahead, an already-projected burn, a
	// partial remint, and an unsupported verdict behind the cursor.
	bad := metadataTx(p, "0003", "1", nil)
	bad["metadata"] = store.Document{"labels": store.Document{"721": store.Document{"json": store.Document{"map": nil}}}}
	b := Block{Slot: 6000, Transactions: []store.Document{
		metadataTx(p, "0000", "1", store.Document{"name": "inserted-behind"}),
		metadataTx(p, "0105", "1", store.Document{"name": "inserted-ahead"}),
		metadataTx(p, "0001", "-1", nil),
		metadataTx(p, "0002", "1", store.Document{"name": "newer-remint"}), bad,
	}}
	if err = e.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(714903519)"); err != nil {
			return err
		}
		return e.persistHistoryBlock(ctx, tx, b)
	}); err != nil {
		t.Fatal(err)
	}
	if err = e.Process(ctx, claimWork(t, e, Work{Kind: "chain-metadata-repair"})); err != nil {
		t.Fatal(err)
	}
	saved, err = readMetadataRepair(ctx, e.DB.Pool, false)
	if err != nil || saved.State != "complete" {
		t.Fatal(saved, err)
	}
	for name, want := range map[string]string{"0000": "inserted-behind", "0105": "inserted-ahead", "0002": "newer-remint"} {
		quantity := "1"
		if name == "0002" {
			quantity = "2"
		}
		a, err := e.DB.Asset(ctx, p+name)
		if err != nil || a["name"] != want || a["complete"] != true || a["quantity"] != quantity {
			t.Fatal(name, a, err)
		}
	}
	a, err := e.DB.Asset(ctx, p+"0001")
	if err != nil || a != nil {
		t.Fatal("burned asset resurrected", a, err)
	}
	a, err = e.DB.Asset(ctx, p+"0003")
	if err != nil || a["complete"] != false || a["quantity"] != "2" {
		t.Fatal("unsupported verdict lost", a, err)
	}
	var count int
	if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM assets WHERE complete IS DISTINCT FROM true`).Scan(&count); err != nil || count != 1 {
		t.Fatal(count, err)
	}
	if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM assets`).Scan(&count); err != nil || count != 261 {
		t.Fatal("membership changed", count, err)
	}
	var source store.Document
	if err = e.DB.Pool.QueryRow(ctx, `SELECT metadata FROM chain_history_assets WHERE unit=$1`, p+"0003").Scan(&source); err != nil || source["complete"] != false {
		t.Fatal("canonical unsupported verdict changed", source, err)
	}
	if pulls.Load() != 0 {
		t.Fatal("projection fetched blocks", pulls.Load())
	}
}

// Canonical source verdicts and mint fields must survive projection unchanged,
// while the currently unspent CIP68 reference has display precedence.
func TestHistoryMetadataRepairCurrentCIP68ReferencePrecedence(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	e.Provider.Config.HistorySource = "ogmios"
	p := strings.Repeat("a", 56)
	ref, user := p+"000643b001", p+"000de14001"
	datum, err := cardano.Encode(map[string]any{"name": "current-reference", "image": "https://example.com/current"})
	if err != nil {
		t.Fatal(err)
	}
	raw := historyRawTx(strings.Repeat("b", 64), []any{}, []any{historyRawOutput(historyAddress(t, "1"), "2000000", ref, "1", hex.EncodeToString(datum))}, store.Document{p: store.Document{ref[56:]: "1", user[56:]: "1"}})
	persistHistoryFixture(t, e, Block{Slot: 100, Transactions: []store.Document{raw}})
	seedHistoryCursor(t, e, 5000)
	seedMetadataRepair(t, e, 1, 5000, strings.Repeat("e", 64))
	if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if err := e.mergeHistoryMetadata(ctx, tx, user, store.Document{"name": "old-mint", "image": "https://example.com/old", "complete": false}, 50, 0); err != nil {
			return err
		}
		return e.updateRepairedAsset(ctx, tx, user)
	}); err != nil {
		t.Fatal(err)
	}
	a, err := e.DB.Asset(ctx, user)
	if err != nil || a["name"] != "current-reference" || a["complete"] != false {
		t.Fatal(a, err)
	}
	before := metadataProtectedSnapshot(t, e)
	if _, err = e.DB.Pool.Exec(ctx, `UPDATE chain_metadata_repair SET state='projecting'`); err != nil {
		t.Fatal(err)
	}
	var pulls atomic.Int64
	server := metadataRepairServer(t, e, nil, "", &pulls)
	defer server.Close()
	if err = e.Process(ctx, claimWork(t, e, Work{Kind: "chain-metadata-repair"})); err != nil {
		t.Fatal(err)
	}
	a, err = e.DB.Asset(ctx, user)
	if err != nil || a["name"] != "current-reference" || a["image"] != "https://example.com/current" || a["complete"] != true || a["quantity"] != "1" {
		t.Fatal(a, err)
	}
	var canonical store.Document
	if err = e.DB.Pool.QueryRow(ctx, `SELECT metadata FROM chain_history_assets WHERE unit=$1`, user).Scan(&canonical); err != nil || canonical["name"] != "old-mint" || canonical["complete"] != false {
		t.Fatal("projection mutated canonical verdict", canonical, err)
	}
	if after := metadataProtectedSnapshot(t, e); after != before {
		t.Fatal("projection changed protected membership/ledger/state", before, after)
	}
}
