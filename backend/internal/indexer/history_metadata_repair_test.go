package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5"
)

func seedMetadataRepair(t *testing.T, e *Engine, height, slot int64, hash string) {
	t.Helper()
	if _, err := e.DB.Pool.Exec(context.Background(), `INSERT INTO chain_metadata_repair(chain,target_height,target_slot,target_hash,watch_hash) VALUES('cardano',$1,$2,$3,$4)`, height, slot, hash, e.historyWatchHash()); err != nil {
		t.Fatal(err)
	}
}

// Each constructed event represents a distinct transaction, including repeated
// mint/burn metadata. Reusing the returned document still models exact replay.
var metadataTransactionSequence atomic.Uint64

// Fixture mint names are hex ledger identities. Encode them as v2 byte keys,
// rather than conflating textual "41" with raw token bytes 0x41 ("A").
func metadataFixtureLabel(p string, names store.Document) store.Document {
	rows := []any{}
	for name, metadata := range names {
		rows = append(rows, store.Document{"k": store.Document{"bytes": name}, "v": detailedMetadataTestValue(metadata)})
	}
	return store.Document{"json": store.Document{"map": []any{
		store.Document{"k": store.Document{"bytes": p}, "v": store.Document{"map": rows}},
		store.Document{"k": store.Document{"string": "version"}, "v": store.Document{"int": json.Number("2")}},
	}}}
}

func metadataTx(p, name, quantity string, metadata store.Document) store.Document {
	raw := historyRawTx(fmt.Sprintf("f00d%060x", metadataTransactionSequence.Add(1)), []any{}, []any{}, store.Document{p: store.Document{name: quantity}})
	if metadata != nil {
		raw["metadata"] = store.Document{"labels": store.Document{"721": metadataFixtureLabel(p, store.Document{name: metadata})}}
	}
	return raw
}
func TestHistoryMetadataFieldVersionsAndProjectionGate(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	e.Provider.Config.HistorySource = "ogmios"
	p := strings.Repeat("a", 56)
	unit := p + "41"
	persistHistoryFixture(t, e, Block{Slot: 100, Transactions: []store.Document{metadataTx(p, "41", "1", nil)}})
	seedHistoryCursor(t, e, 5000)
	seedMetadataRepair(t, e, 1, 5000, strings.Repeat("e", 64))
	// Newer partial display, failed transaction and burn/remint in one block.
	failed := metadataTx(p, "41", "999", store.Document{"name": "failed"})
	failed["spends"] = "collaterals"
	failed["collaterals"] = []any{}
	persistHistoryFixture(t, e, Block{Slot: 6000, Transactions: []store.Document{
		metadataTx(p, "41", "1", store.Document{"name": "first"}), failed,
		metadataTx(p, "41", "-1", store.Document{"name": "burn"}),
		metadataTx(p, "41", "1", store.Document{"name": "newest"}),
	}})
	err := e.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if err := e.mergeHistoryMetadata(ctx, tx, unit, store.Document{"name": "old", "image": "https://example.com/old", "complete": true}, 100, 0); err != nil {
			return err
		}
		return e.updateRepairedAsset(ctx, tx, unit)
	})
	if err != nil {
		t.Fatal(err)
	}
	asset, err := e.DB.Asset(ctx, unit)
	if err != nil || asset["complete"] != false || asset["name"] != "newest" || asset["image"] != "https://example.com/old" || asset["quantity"] != "2" {
		t.Fatal(asset, err)
	}
	var metadata, positions store.Document
	if err = e.DB.Pool.QueryRow(ctx, `SELECT metadata,metadata_positions FROM chain_history_assets WHERE unit=$1`, unit).Scan(&metadata, &positions); err != nil || metadata["complete"] != true || store.Number(mapOf(positions["name"]), "ordinal") != 3 {
		t.Fatal(metadata, positions, err)
	}
	// A later unsupported verdict survives older supported replay, while absent
	// metadata and burns do not make it falsely complete.
	bad := metadataTx(p, "41", "1", nil)
	bad["metadata"] = store.Document{"labels": store.Document{"721": store.Document{"json": store.Document{"map": nil}}}}
	persistHistoryFixture(t, e, Block{Slot: 7000, Transactions: []store.Document{bad, metadataTx(p, "41", "-1", nil), metadataTx(p, "41", "1", nil)}})
	if err = e.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if err := e.mergeHistoryMetadata(ctx, tx, unit, store.Document{"name": "stale", "complete": true}, 6000, 0); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE chain_metadata_repair SET state='projecting'`)
		if err != nil {
			return err
		}
		return e.updateRepairedAsset(ctx, tx, unit)
	}); err != nil {
		t.Fatal(err)
	}
	asset, err = e.DB.Asset(ctx, unit)
	if err != nil || asset["complete"] != false || asset["name"] != "newest" || asset["image"] != "https://example.com/old" || asset["quantity"] != "3" {
		t.Fatal(asset, err)
	}
}

func TestFreshHistoryMetadataNeedsNoLegacyRepair(t *testing.T) {
	e := integrationEngine(t)
	saved, err := readMetadataRepair(context.Background(), e.DB.Pool, false)
	if err != nil || saved != nil {
		t.Fatal("fresh baseline unexpectedly requires metadata repair", saved, err)
	}
}

func metadataRepairServer(t *testing.T, e *Engine, blocks []store.Document, fault string, pulls *atomic.Int64) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		index := 0
		intersections := 0
		for {
			_, raw, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var q store.Document
			if json.Unmarshal(raw, &q) != nil {
				return
			}
			var result store.Document
			if q["method"] == "findIntersection" {
				intersections++
				point := mapOf(q["params"])["points"].([]any)[0]
				if fault == "intersection" || (fault == "resume-intersection" && intersections == 2) {
					result = store.Document{"intersection": nil}
				} else {
					result = store.Document{"intersection": point}
					index = 0
					if p := mapOf(point); p != nil {
						index = int(store.Number(p, "slot") / 100)
					}
				}
			} else {
				pulls.Add(1)
				if fault == "changed-target" && pulls.Load() == 1 {
					if _, err := e.DB.Pool.Exec(r.Context(), `UPDATE chain_metadata_repair SET target_hash=$1`, strings.Repeat("9", 64)); err != nil {
						t.Error(err)
						return
					}
				}
				if fault == "cancel" {
					_, _, _ = conn.Read(r.Context())
					return
				}
				if index >= len(blocks) {
					t.Error("read past target")
					return
				}
				b := blocks[index]
				index++
				if intersections < 2 {
					t.Error("resume happened before target authentication")
					return
				}
				if fault == "rollback" {
					result = store.Document{"direction": "backward", "point": store.Document{"slot": 50, "id": strings.Repeat("f", 64)}}
				} else {
					result = store.Document{"direction": "forward", "block": b}
				}
			}
			if conn.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": q["id"], "result": result})) != nil {
				return
			}
		}
	}))
	e.Provider.Config.OgmiosURL = server.URL
	return server
}
func TestHistoryMetadataRepairResumeFencesAndPreservesLedger(t *testing.T) {
	for _, fault := range []string{"", "intersection", "resume-intersection", "rollback", "wrong-final-hash", "changed-target", "cancel", "lost-claim", "crash"} {
		t.Run(fault, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			e.Provider.Config.HistorySource = "ogmios"
			p := strings.Repeat("a", 56)
			unit := p + "41"
			b := Block{Slot: 100, Transactions: []store.Document{metadataTx(p, "41", "9007199254740993", nil), metadataTx(p, "42", "1", nil), metadataTx(p, "43", "1", nil), metadataTx(p, "44", "1", nil), metadataTx(p, "44", "-1", nil)}}
			persistHistoryFixture(t, e, b)
			seedHistoryCursor(t, e, 5000)
			// Deleted current asset stays absent; stale burnt membership is retained by
			// repair rather than being silently deleted. Arbitrary non-display body survives.
			if _, err := e.DB.Pool.Exec(ctx, `DELETE FROM assets WHERE unit=$1;`, p+"43"); err != nil {
				t.Fatal(err)
			}
			if _, err := e.DB.Pool.Exec(ctx, `UPDATE assets SET body=body||'{"ownerSentinel":"keep"}'::jsonb WHERE unit=$1`, unit); err != nil {
				t.Fatal(err)
			}
			if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO assets(chain,unit,policy_id,asset_name,quantity,body) VALUES('cardano',$1,$2,'44','17','{"quantity":"17","sentinel":"burned"}')`, p+"44", p); err != nil {
				t.Fatal(err)
			}
			if _, err := e.DB.Pool.Exec(ctx, `UPDATE collections SET owner_address='owner-sentinel',cms_revision=7,title_owner_set=true,media_owner_set=true,body=body||'{"ownerAddress":"owner-sentinel","customCMS":"keep"}'::jsonb; INSERT INTO media(id,content_type,object_bucket,object_key,object_version_id,content_hash,size_bytes) VALUES('private-sentinel','image/png','fixture-media','private/object','opaque.S3+sentinel/7',repeat('a',64),99)`); err != nil {
				t.Fatal(err)
			}
			before := metadataProtectedSnapshot(t, e)
			targetHash := fmt.Sprintf("%064x", 2)
			if fault == "wrong-final-hash" {
				targetHash = strings.Repeat("f", 64)
			}
			seedMetadataRepair(t, e, 1, 200, targetHash)
			if _, err := e.DB.Pool.Exec(ctx, `UPDATE assets SET complete=false,body=body||'{"complete":false}'::jsonb`); err != nil {
				t.Fatal(err)
			}
			tx1 := metadataTx(p, "41", "9007199254740993", store.Document{"name": "repaired", "image": "https://example.com/a"})
			// Two ~4MB responses force a one-block durable checkpoint, even without
			// many distinct minted units. A later remint supplies only a name.
			tx1["padding"] = strings.Repeat("x", HistoryPullBytes/2)
			tx2 := metadataTx(p, "41", "1", store.Document{"name": "later"})
			tx2["padding"] = strings.Repeat("x", HistoryPullBytes/2)
			blocks := []store.Document{{"height": 0, "slot": 100, "id": fmt.Sprintf("%064x", 1), "transactions": []any{tx1}}, {"height": 1, "slot": 200, "id": fmt.Sprintf("%064x", 2), "ancestor": fmt.Sprintf("%064x", 1), "transactions": []any{tx2}}}
			var pulls atomic.Int64
			server := metadataRepairServer(t, e, blocks, fault, &pulls)
			defer server.Close()
			job := claimWork(t, e, Work{Kind: "chain-metadata-repair"})
			if fault == "lost-claim" {
				if _, err := e.DB.Pool.Exec(ctx, `UPDATE indexer_jobs SET claim_token=claim_token+1 WHERE id=$1`, job.ID); err != nil {
					t.Fatal(err)
				}
			}
			if fault == "crash" {
				if _, err := e.DB.Pool.Exec(ctx, `CREATE FUNCTION application.reject_repair() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected crash'; END $$; CREATE TRIGGER repair_crash BEFORE UPDATE ON chain_metadata_repair FOR EACH ROW EXECUTE FUNCTION application.reject_repair()`); err != nil {
					t.Fatal(err)
				}
			}
			runCtx := ctx
			cancel := func() {}
			if fault == "cancel" {
				runCtx, cancel = context.WithTimeout(ctx, 100*time.Millisecond)
			}
			err := e.Process(runCtx, job)
			cancel()
			saved, readErr := readMetadataRepair(ctx, e.DB.Pool, false)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if fault != "" {
				if err == nil || saved.Height != -1 || saved.State != "scanning" {
					t.Fatal(err, saved)
				}
				var count int
				if e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM chain_history_assets WHERE metadata<>'{}'::jsonb`).Scan(&count) != nil || count != 0 {
					t.Fatal("partial metadata survived failed commit", count)
				}
				if fault == "lost-claim" && !errors.Is(err, queue.ErrLostClaim) {
					t.Fatal(err)
				}
			} else {
				if err != nil || saved.Height != 0 || saved.State != "scanning" {
					t.Fatal(err, saved)
				}
				a, err := e.DB.Asset(ctx, unit)
				if err != nil || a["name"] != "repaired" || a["complete"] != false {
					t.Fatal(a, err)
				}
				// A new Engine/process resumes the persisted checkpoint, not local memory.
				next := &Engine{DB: e.DB, Queue: e.Queue, Provider: e.Provider}
				defer next.Close()
				if err = next.Process(ctx, claimWork(t, e, Work{Kind: "chain-metadata-repair"})); err != nil {
					t.Fatal(err)
				}
				if err = next.Process(ctx, claimWork(t, e, Work{Kind: "chain-metadata-repair"})); err != nil {
					t.Fatal(err)
				}
				saved, _ = readMetadataRepair(ctx, e.DB.Pool, false)
				a, err = e.DB.Asset(ctx, unit)
				if err != nil || saved.State != "complete" || a["name"] != "later" || a["image"] != "https://example.com/a" || a["quantity"] != "9007199254740993" || a["ownerSentinel"] != "keep" || a["complete"] != true {
					t.Fatal(saved, a, err)
				}
				noMeta, err := e.DB.Asset(ctx, p+"42")
				if err != nil || noMeta["complete"] != true {
					t.Fatal(noMeta, err)
				}
				if pulls.Load() != 3 {
					t.Fatal("unbounded or non-resuming pulls", pulls.Load())
				}
			}
			if after := metadataProtectedSnapshot(t, e); after != before {
				t.Fatal("repair changed protected ledger/state", before, after)
			}
		})
	}
}
func metadataProtectedSnapshot(t *testing.T, e *Engine) string {
	t.Helper()
	// Full rows for non-display tables; exact asset membership/quantities and
	// history positions for supply. This catches accidental shared persistence.
	tables := []string{"chain_history_cursor", "block_cursors", "chain_history_outputs", "chain_history_transactions", "chain_history_datums", "spent_market_outputs", "listings", "offers", "sales", "activity", "market_volume_totals", "work_windows", "media", "home_rollups"}
	out := store.Document{}
	for _, table := range tables {
		var data any
		if err := e.DB.Pool.QueryRow(context.Background(), `SELECT COALESCE(jsonb_agg(to_jsonb(t) ORDER BY to_jsonb(t)::text),'[]'::jsonb) FROM `+table+` t`).Scan(&data); err != nil {
			t.Fatal(err)
		}
		out[table] = data
	}
	// Collection aggregates and inferred presentation intentionally refresh; CMS,
	// owner identity, membership and all other catalogue state remain protected.
	var collections any
	if err := e.DB.Pool.QueryRow(context.Background(), `SELECT COALESCE(jsonb_agg((to_jsonb(c)-ARRAY['title','logo','banner','asset_count','nft_count','on_chain_asset_count','metadata_standard','first_mint_at','last_mint_at','floor_lovelace','best_bid_lovelace','volume_lovelace','updated_at','body'])||jsonb_build_object('ownerTitle',CASE WHEN title_owner_set THEN title END,'ownerLogo',CASE WHEN media_owner_set THEN logo END,'ownerBanner',CASE WHEN media_owner_set THEN banner END,'body',body-ARRAY['title','logo','banner','assetCount','nftCount','onChainAssetCount','metadataStandard','firstMintAt','lastMintAt','latestMintImage','latestMintUnit','logoUnit','bannerUnit','mediaUnitsFor','floorLovelace','bestBidLovelace','volumeLovelace']) ORDER BY policy_id),'[]'::jsonb) FROM collections c`).Scan(&collections); err != nil {
		t.Fatal(err)
	}
	out["collections"] = collections
	for key, sql := range map[string]string{
		"assetSupply":   `SELECT jsonb_agg(jsonb_build_array(unit,quantity) ORDER BY unit) FROM assets`,
		"historySupply": `SELECT jsonb_agg(jsonb_build_array(unit,policy_id,quantity,first_slot,updated_slot) ORDER BY unit) FROM chain_history_assets`,
	} {
		var data any
		if err := e.DB.Pool.QueryRow(context.Background(), sql).Scan(&data); err != nil {
			t.Fatal(err)
		}
		out[key] = data
	}
	return string(store.JSON(out))
}

func TestHistoryMetadataProjectionPagesAndAdmission(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	e.Provider.Config.HistorySource = "ogmios"
	seedHistoryCursor(t, e, 5000)
	seedMetadataRepair(t, e, 1, 5000, strings.Repeat("e", 64))
	p := strings.Repeat("a", 56)
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_assets(unit,policy_id,quantity,first_slot,updated_slot) SELECT $1||lpad(to_hex(n),4,'0'),$1,1,100,100 FROM generate_series(1,260) n`, p); err != nil {
		t.Fatal(err)
	}
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO assets(chain,unit,policy_id,quantity,complete,body) SELECT 'cardano',unit,policy_id,'1',false,'{"quantity":"1","complete":false}' FROM chain_history_assets; UPDATE chain_metadata_repair SET state='projecting'`); err != nil {
		t.Fatal(err)
	}
	var pulls atomic.Int64
	server := metadataRepairServer(t, e, nil, "", &pulls)
	defer server.Close()
	for _, want := range []struct {
		state    string
		complete int
	}{{"projecting", 250}, {"complete", 260}} {
		if err := e.Process(ctx, claimWork(t, e, Work{Kind: "chain-metadata-repair"})); err != nil {
			t.Fatal(err)
		}
		saved, err := readMetadataRepair(ctx, e.DB.Pool, false)
		var count int
		if err != nil || saved.State != want.state {
			t.Fatal(saved, err)
		}
		if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM assets WHERE complete`).Scan(&count); err != nil || count != want.complete {
			t.Fatal(count, err)
		}
	}
	if pulls.Load() != 0 {
		t.Fatal("projection fetched blocks", pulls.Load())
	}
	// Recurring kicks never create a second active repair chain, and completion
	// prevents further scheduling even if old jobs have finished.
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_metadata_repair SET state='scanning'; UPDATE indexer_jobs SET finished_at=now()`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 8; i++ {
		if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error { return e.enqueueMetadataRepair(ctx, tx, "") }); err != nil {
			t.Fatal(err)
		}
	}
	var active int
	if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM indexer_jobs WHERE payload->>'kind'='chain-metadata-repair' AND finished_at IS NULL`).Scan(&active); err != nil || active != 1 {
		t.Fatal(active, err)
	}
}

func TestHistoryMetadataConcurrentFieldMerge(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	unit := p + "41"
	persistHistoryFixture(t, e, Block{Slot: 100, Transactions: []store.Document{metadataTx(p, "41", "1", nil)}})
	errs := make(chan error, 2)
	for _, slot := range []int64{200, 100} {
		go func(slot int64) {
			errs <- e.DB.WithTx(ctx, func(tx pgx.Tx) error {
				data := store.Document{"name": fmt.Sprint(slot), "complete": slot == 100}
				if slot == 100 {
					data["image"] = "https://example.com/old"
				}
				return e.mergeHistoryMetadata(ctx, tx, unit, data, slot, 0)
			})
		}(slot)
	}
	for i := 0; i < 2; i++ {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	var data store.Document
	if err := e.DB.Pool.QueryRow(ctx, `SELECT metadata FROM chain_history_assets WHERE unit=$1`, unit).Scan(&data); err != nil || data["name"] != "200" || data["complete"] != false || data["image"] != "https://example.com/old" {
		t.Fatal(data, err)
	}
}

func TestHistoryMetadataRepairBlocksCatalogCompletion(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	e.Provider.Config.HistorySource = "ogmios"
	e.Provider.Config.OgmiosURL = "https://ogmios.fixture"
	p := strings.Repeat("a", 56)
	seedCollection(t, e, p, 1, 0)
	seedHistoryCursor(t, e, 5000)
	seedMetadataRepair(t, e, 1, 5000, strings.Repeat("e", 64))
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_assets(unit,policy_id,quantity,first_slot,updated_slot,metadata) VALUES($1,$2,1,100,100,'{"name":"valid"}')`, p+"41", p); err != nil {
		t.Fatal(err)
	}
	e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(*http.Request) (*http.Response, error) {
		return upstreamJSON(store.Document{"result": store.Document{"slot": 5000 + StabilitySlots}}), nil
	}), 5000)}
	for _, state := range []string{"scanning", "projecting", "complete"} {
		if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_metadata_repair SET state=$1`, state); err != nil {
			t.Fatal(err)
		}
		if err := e.Process(ctx, claimWork(t, e, Work{Kind: "policy-window", Policy: p, Epoch: 1})); err != nil {
			t.Fatal(err)
		}
		d, err := e.DB.Collection(ctx, p)
		if err != nil || d["assetsComplete"] != (state == "complete") {
			t.Fatal(state, d, err)
		}
	}
}

func TestHistoryMetadataRepairRetriesCannotBypassDurableRecovery(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	e.Provider.Config.HistorySource = "ogmios"
	seedHistoryCursor(t, e, 5000)
	seedMetadataRepair(t, e, 1, 5000, strings.Repeat("e", 64))
	schedule := func() {
		t.Helper()
		if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error { return e.enqueueMetadataRepair(ctx, tx, "") }); err != nil {
			t.Fatal(err)
		}
	}
	active := func(want int) {
		t.Helper()
		var count int
		if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM indexer_jobs WHERE queue='chain-indexer-discover' AND payload->>'kind'='chain-metadata-repair' AND finished_at IS NULL`).Scan(&count); err != nil || count != want {
			t.Fatal(count, want, err)
		}
	}
	schedule()
	active(1)
	job, err := e.Queue.Claim(ctx, "chain-indexer-discover")
	if err != nil || job == nil {
		t.Fatal(job, err)
	}
	if _, err = e.DB.Pool.Exec(ctx, `UPDATE indexer_jobs SET attempts=max_attempts WHERE id=$1`, job.ID); err != nil {
		t.Fatal(err)
	}
	if err = e.Queue.Fail(ctx, job, errors.New("synthetic exhausted repair")); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 8; i++ {
		schedule()
	}
	active(0)
	if err = e.Queue.Recover(ctx, "chain-indexer-discover"); err != nil {
		t.Fatal(err)
	}
	active(0)
	if _, err = e.DB.Pool.Exec(ctx, `UPDATE queue_failures SET failed_at=now()-interval '31 minutes' WHERE job_id=$1`, job.ID); err != nil {
		t.Fatal(err)
	}
	if err = e.Queue.Recover(ctx, "chain-indexer-discover"); err != nil {
		t.Fatal(err)
	}
	active(1)
	for i := 0; i < 8; i++ {
		schedule()
	}
	active(1)
	var generation int
	if err = e.DB.Pool.QueryRow(ctx, `SELECT recovery_attempt FROM indexer_jobs WHERE finished_at IS NULL AND payload->>'kind'='chain-metadata-repair'`).Scan(&generation); err != nil || generation != 1 {
		t.Fatal(generation, err)
	}
	retry, err := e.Queue.Claim(ctx, "chain-indexer-discover")
	if err != nil || retry == nil {
		t.Fatal(retry, err)
	}
	if _, err = e.DB.Pool.Exec(ctx, `UPDATE indexer_jobs SET attempts=max_attempts,recovery_attempt=3 WHERE id=$1`, retry.ID); err != nil {
		t.Fatal(err)
	}
	if err = e.Queue.Fail(ctx, retry, errors.New("synthetic parked repair")); err != nil {
		t.Fatal(err)
	}
	if _, err = e.DB.Pool.Exec(ctx, `UPDATE queue_failures SET failed_at=now()-interval '31 minutes' WHERE job_id=$1`, retry.ID); err != nil {
		t.Fatal(err)
	}
	if err = e.Queue.Recover(ctx, "chain-indexer-discover"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 8; i++ {
		schedule()
	}
	active(0)
	// The primary discoverer's failures are not metadata repair failures. A
	// specifically resolved repair receipt releases only its own scheduling gate.
	if _, err = e.DB.Pool.Exec(ctx, `UPDATE queue_failures SET payload='{"kind":"chain-discover"}'::jsonb WHERE job_id=$1`, retry.ID); err != nil {
		t.Fatal(err)
	}
	schedule()
	active(1)
	for _, mode := range []string{"other-queue", "resolved"} {
		if _, err = e.DB.Pool.Exec(ctx, `UPDATE indexer_jobs SET finished_at=now() WHERE finished_at IS NULL`); err != nil {
			t.Fatal(err)
		}
		if mode == "other-queue" {
			_, err = e.DB.Pool.Exec(ctx, `UPDATE queue_failures SET queue='market-indexer',payload='{"kind":"chain-metadata-repair"}'::jsonb WHERE job_id=$1`, retry.ID)
		} else {
			_, err = e.DB.Pool.Exec(ctx, `UPDATE queue_failures SET queue='chain-indexer-discover',resolved_at=now() WHERE job_id=$1`, retry.ID)
		}
		if err != nil {
			t.Fatal(err)
		}
		schedule()
		active(1)
	}
}
