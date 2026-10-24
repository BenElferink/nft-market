package indexer

import (
	"bytes"
	"context"
	"encoding/hex"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/archive"
	"github.com/benelferink/nft-market/backend/internal/archive/archivetest"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/evidence"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/fxamacker/cbor/v2"
	"github.com/jackc/pgx/v5"
)

func archiveSettlementFixture(t *testing.T, scenario string) (*Engine, provider.Match, []provider.Match, string) {
	t.Helper()
	e := integrationEngine(t)
	ctx := context.Background()
	if scenario == "native" {
		source, outputs, _, _ := cnftHistoryFixture(t, e, "native", nil)
		return e, source, outputs, "cnftio"
	}
	e.Provider.Config.HistorySource = "ogmios"
	_, source, outputs, inputs := jpgV3BasketSettlementFixture(t)
	e.Venues = []Venue{{Venue: "jpg-v3", Address: source.Address}}
	rawOutput := func(u cardano.UTxO) store.Document {
		r := cnftHistoryRawOutput(u)
		if u.Datum != nil {
			r["datum"] = u.Datum
		}
		return r
	}
	sourceRow := rawOutput(source)
	delete(sourceRow, "datum")
	create := historyRawTx(source.TxHash, []any{}, []any{historyRawOutput(inputs[1].Address, "2000000", "", "", ""), sourceRow}, nil)
	create["datums"] = store.Document{source.DatumHash: source.Datum}
	fund := historyRawTx(inputs[1].TxHash, []any{}, []any{rawOutput(inputs[1]), historyRawOutput(source.Address, "2000000", "", "", "")}, nil)
	persistHistoryFixture(t, e, Block{Slot: 100, Hash: strings.Repeat("d", 64), Transactions: []store.Document{create, fund}})
	produced := []any{}
	for i := 0; i < len(outputs); i++ {
		produced = append(produced, rawOutput(outputs[uint32(i)]))
	}
	spendHash := strings.Repeat("c", 64)
	spent := historyRawTx(spendHash, []any{store.Document{"transaction": store.Document{"id": source.TxHash}, "index": int64(source.Index)}, historyBatchInput(inputs[1].TxHash)}, produced, nil)
	spent["requiredExtraSignatories"] = []any{strings.Repeat("66", 28)}
	spent["redeemers"] = []any{historyBatchRedeemer(0, cborHex(t, cbor.Tag{Number: 121, Content: []any{uint64(0)}}))}
	persistHistoryFixture(t, e, Block{Slot: 200, Hash: strings.Repeat("e", 64), Transactions: []store.Document{spent}})
	var match provider.Match
	if err := e.DB.Pool.QueryRow(ctx, `SELECT body FROM chain_history_outputs WHERE outref=$1`, source.Ref.String()).Scan(&match); err != nil {
		t.Fatal(err)
	}
	retained, err := e.historyMatches(ctx, "*@"+spendHash, nil)
	if err != nil {
		t.Fatal(err)
	}
	return e, match, retained, "jpg-v3"
}
func archiveSettlementDatums(t *testing.T, e *Engine) *store.EvidenceArchive {
	t.Helper()
	ctx := context.Background()
	objects := &archivetest.Memory{}
	a := &store.EvidenceArchive{DB: e.DB, Objects: objects, Policy: archive.Policy{Bucket: "private-evidence-test", Prefix: "evidence/", Network: "mainnet"}, EvictionEnabled: true, LegacyReadsReady: true}
	e.Evidence = a
	if _, _, err := a.EnqueueHistoricalDatums(ctx, "", archive.MaxRecords); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		done, err := (archive.Worker{Repository: a, Objects: objects, Policy: a.Policy}).RunOnce(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !done {
			break
		}
		if i == 9 {
			t.Fatal("unbounded fixture archive")
		}
	}
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE evidence_archive_records SET captured_at=now()-interval '31 days'; UPDATE indexer_jobs SET finished_at=now(),locked_until=NULL`); err != nil {
		t.Fatal(err)
	}
	rows, err := e.DB.Pool.Query(ctx, `SELECT sha256 FROM evidence_archive_manifests`)
	if err != nil {
		t.Fatal(err)
	}
	hashes := []string{}
	for rows.Next() {
		var h string
		if err = rows.Scan(&h); err != nil {
			t.Fatal(err)
		}
		hashes = append(hashes, h)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err = a.RecordBackup(ctx, "local-settlement", archive.Digest([]byte("local SQL fixture backup receipt")), hashes, time.Now(), time.Now().Add(7*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err = a.ProveRestore(ctx, "local-settlement"); err != nil {
		t.Fatal(err)
	}
	plan, err := a.PlanRetention(ctx, 0, archive.MaxRecords)
	if err != nil {
		t.Fatal(err)
	}
	ids := []int64{}
	for _, c := range plan.Candidates {
		if c.Hold == "" {
			ids = append(ids, c.ID)
		}
	}
	if len(ids) == 0 {
		t.Fatal("fixture did not exercise cold evidence")
	}
	if n, err := a.Evict(ctx, ids); err != nil || n == 0 {
		t.Fatal("fixture eviction", n, err)
	}
	return a
}
func TestArchiveSettlementAndAPIReadModelsAgreeWithHotSQL(t *testing.T) {
	for _, scenario := range []string{"native", "basket"} {
		t.Run(scenario, func(t *testing.T) {
			e, source, outputs, venue := archiveSettlementFixture(t, scenario)
			ctx := context.Background()
			before, err := e.spendEvidence(ctx, source, venue, outputs)
			if err != nil || before.Action != "buy" {
				t.Fatal("hot proof", before, err)
			}
			u := source.UTxO()
			raw, err := e.storedDatum(ctx, u.DatumHash)
			if err != nil {
				t.Fatal(err)
			}
			u.Datum = raw
			listing, _, err := cardano.DecodeMarket(venue, u, "mainnet", nil)
			if err != nil {
				t.Fatal(err)
			}
			at := time.Unix(200, 0)
			event := aggregateSpendEvent(source.Spent.TxHash, at.Format(time.RFC3339), listing, before, false)
			sale := saleFromEvent(source.Spent.TxHash, at, event)
			if sale == nil {
				t.Fatal("fixture sale absent", event)
			}
			if err = e.DB.WithTx(ctx, func(tx pgx.Tx) error {
				if err := PersistEvent(ctx, tx, event); err != nil {
					return err
				}
				return store.UpsertSale(ctx, tx, sale)
			}); err != nil {
				t.Fatal(err)
			}
			unit := before.Unit
			if scenario == "basket" {
				unit = before.Members[0].Unit
			}
			pageBefore, err := e.DB.AssetPage(ctx, unit)
			if err != nil {
				t.Fatal(err)
			}
			activityBefore, err := e.DB.Activity(ctx, unit[:56], unit)
			if err != nil {
				t.Fatal(err)
			}
			a := archiveSettlementDatums(t, e)
			after, err := e.spendEvidence(ctx, source, venue, outputs)
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatal("cold proof changed native/basket accounting", before, after, err)
			}
			pageAfter, err := e.DB.AssetPage(ctx, unit)
			if err != nil {
				t.Fatal(err)
			}
			activityAfter, err := e.DB.Activity(ctx, unit[:56], unit)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(store.JSON(pageBefore), store.JSON(pageAfter)) || !bytes.Equal(store.JSON(activityBefore), store.JSON(activityAfter)) {
				t.Fatal("archive changed API read model", pageBefore, pageAfter, activityBefore, activityAfter)
			}
			// Missing normalized evidence remains SQL NULL and cannot become known-empty
			// merely because original datums are available in an archive.
			if _, err = e.DB.Pool.Exec(ctx, `UPDATE chain_history_transactions SET spending_inputs=NULL WHERE transaction_id=$1`, source.Spent.TxHash); err != nil {
				t.Fatal(err)
			}
			unknown, err := e.spendEvidence(ctx, source, venue, outputs)
			if err != nil || unknown.Action != "" {
				t.Fatal("unknown legacy refs promoted", unknown, err)
			}
			var pins int
			if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM evidence_archive_pins WHERE owner_kind='reader'`).Scan(&pins); err != nil || pins != 0 {
				t.Fatal("reader pin leaked", pins, err)
			}
			if a.EvictionEnabled != true {
				t.Fatal("fixture setup lost")
			}
		})
	}
}

func TestArchiveNewWitnessRevivesColdDatumWithoutObjects(t *testing.T) {
	e, source, _, _ := archiveSettlementFixture(t, "native")
	ctx := context.Background()
	a := archiveSettlementDatums(t, e)
	var cold bool
	if err := e.DB.Pool.QueryRow(ctx, `SELECT cbor IS NULL FROM chain_history_datums WHERE hash=$1`, source.DatumHash).Scan(&cold); err != nil || !cold {
		t.Fatal("fixture not cold", cold, err)
	}
	// The immutable archive metadata provides the exact source bytes for this
	// fixture; removing the object models an outage before new chain evidence.
	payload, err := a.ReadEvidence(ctx, evidence.Key{Network: "mainnet", Kind: evidence.Datum, Hash: source.DatumHash})
	if err != nil {
		t.Fatal(err)
	}
	s, err := a.Lookup(ctx, payload.Key)
	if err != nil {
		t.Fatal(err)
	}
	objects := a.Objects.(*archivetest.Memory)
	objects.Remove(a.Policy.Bucket, s.Locator.Object)
	datum := hex.EncodeToString(payload.CBOR)
	// Reproduce the legacy INSERT behavior: the already-cold row stays NULL.
	if _, err = e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_datums(hash,cbor) VALUES($1,$2) ON CONFLICT DO NOTHING`, source.DatumHash, datum); err != nil {
		t.Fatal(err)
	}
	if err = e.DB.Pool.QueryRow(ctx, `SELECT cbor IS NULL FROM chain_history_datums WHERE hash=$1`, source.DatumHash).Scan(&cold); err != nil || !cold {
		t.Fatal("old insertion did not reproduce", cold, err)
	}
	// Exercise the real canonical ingestion producer, rather than a copy of its
	// SQL: a later transaction witnesses the same original datum for a new output.
	// The pre-existing accepted cohort and a delayed job must wake atomically.
	if _, err = e.DB.Pool.Exec(ctx, `INSERT INTO accepted_unavailable_datums(outref,datum_hash,address,cohort,evidence) VALUES($1,$2,$3,'local-cold-cohort','local fixture')`, source.UTxO().Ref.String(), source.DatumHash, source.Address); err != nil {
		t.Fatal(err)
	}
	if _, err = e.DB.Pool.Exec(ctx, `INSERT INTO signed_write_receipts(id,created_at) VALUES('local-signed-resync',1)`); err != nil {
		t.Fatal(err)
	}
	if _, err = e.DB.Pool.Exec(ctx, `INSERT INTO indexer_jobs(queue,payload,idempotency_key,run_at,waiting_datum_hash,waiting_datum_outref) VALUES('market-indexer-item',$1,'cold-witness-wake',now()+interval '1 day',$2,$3)`, store.JSON(Work{Kind: "scan-output", Match: &source}), source.DatumHash, source.UTxO().Ref.String()); err != nil {
		t.Fatal(err)
	}
	witnessed := historyRawTx(strings.Repeat("9", 64), []any{}, []any{cnftHistoryRawOutput(source.UTxO())}, nil)
	witnessed["datums"] = store.Document{source.DatumHash: datum}
	persistHistoryFixture(t, e, Block{Height: 3, Slot: 100_000_130, Hash: strings.Repeat("8", 64), Transactions: []store.Document{witnessed}})
	var woke, revealed, receipt bool
	if err = e.DB.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM indexer_jobs WHERE idempotency_key='cold-witness-wake' AND run_at<=now() AND finished_at IS NULL),EXISTS(SELECT FROM accepted_unavailable_datums WHERE datum_hash=$1 AND revealed_at IS NOT NULL),EXISTS(SELECT FROM signed_write_receipts WHERE id='local-signed-resync')`, source.DatumHash).Scan(&woke, &revealed, &receipt); err != nil || !woke || !revealed || !receipt {
		t.Fatal("witness wake lost durable state", woke, revealed, receipt, err)
	}

	got, err := a.ReadEvidence(ctx, payload.Key)
	if err != nil || !bytes.Equal(got.CBOR, payload.CBOR) {
		t.Fatal("revived SQL bytes still require object I/O", got, err)
	}
	release, err := a.PinHistoricalDatums(ctx, []string{source.DatumHash})
	if err != nil {
		t.Fatal("revived dependency not pinnable", err)
	}
	release()
	if _, err = e.DB.Pool.Exec(ctx, `UPDATE chain_history_datums SET cbor='02' WHERE hash=$1`, source.DatumHash); err == nil {
		t.Fatal("mismatched witness changed immutable original")
	}
}
