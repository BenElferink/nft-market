package indexer

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
)

func TestHistoryMetadataRepairSerializesCatalogEntries(t *testing.T) {
	for _, kind := range []string{"policy-window", "sync-asset"} {
		t.Run(kind, func(t *testing.T) {
			e := integrationEngine(t)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			e.Provider.Config.HistorySource = "ogmios"
			p := strings.Repeat("a", 56)
			unit := p + "41"
			persistHistoryFixture(t, e, Block{Slot: 100, Transactions: []store.Document{metadataTx(p, "41", "1", nil)}})
			seedCollection(t, e, p, 1, 0)
			seedHistoryCursor(t, e, 5000)
			hash := fmt.Sprintf("%064x", 1)
			seedMetadataRepair(t, e, 0, 100, hash)
			supplySnapshot := func() string {
				t.Helper()
				var d store.Document
				if err := e.DB.Pool.QueryRow(ctx, `SELECT jsonb_build_object('assetSupply',(SELECT jsonb_agg(jsonb_build_array(unit,quantity) ORDER BY unit) FROM assets),'historySupply',(SELECT jsonb_agg(jsonb_build_array(unit,quantity,first_slot,updated_slot) ORDER BY unit) FROM chain_history_assets),'cursor',(SELECT jsonb_agg(to_jsonb(h)) FROM chain_history_cursor h))`).Scan(&d); err != nil {
					t.Fatal(err)
				}
				return string(store.JSON(d))
			}
			beforeSupply := supplySnapshot()
			block := store.Document{"height": 0, "slot": 100, "id": hash, "transactions": []any{metadataTx(p, "41", "1", store.Document{"name": "repaired", "image": "https://example.com/repaired"})}}
			var pulls atomic.Int64
			server := metadataRepairServer(t, e, []store.Document{block}, "", &pulls)
			defer server.Close()
			e.Provider.HTTP = &http.Client{Transport: mockUpstreams(func(r *http.Request) (*http.Response, error) {
				if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
					return http.DefaultTransport.RoundTrip(r)
				}
				return upstreamJSON(store.Document{"result": store.Document{"slot": int64(5000 + StabilitySlots)}}), nil
			})}
			blocker, err := e.DB.Pool.Acquire(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer blocker.Release()
			const key int64 = 714903527
			if _, err = blocker.Exec(ctx, `SELECT pg_advisory_lock($1)`, key); err != nil {
				t.Fatal(err)
			}
			released := false
			release := func() {
				if !released {
					_, _ = blocker.Exec(context.Background(), `SELECT pg_advisory_unlock($1)`, key)
					released = true
				}
			}
			defer release()
			if _, err = e.DB.Pool.Exec(ctx, `CREATE FUNCTION application.pause_old_catalog_projection() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.name='A' THEN PERFORM pg_advisory_xact_lock(714903527); END IF; RETURN NEW; END $$; CREATE TRIGGER pause_old_catalog_projection BEFORE INSERT ON assets FOR EACH ROW EXECUTE FUNCTION application.pause_old_catalog_projection()`); err != nil {
				t.Fatal(err)
			}
			normalDone := make(chan error, 1)
			work := Work{Kind: kind, Policy: p, Epoch: 1}
			if kind == "sync-asset" {
				work.Unit = unit
			}
			job := claimWork(t, e, work)
			go func() { normalDone <- e.Process(ctx, job) }()
			// Wait until actual production entry has read old metadata and reached its
			// upsert. The test trigger pauses before acquiring the conflicting asset row.
			for {
				var waiting bool
				if err = e.DB.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_locks WHERE locktype='advisory' AND classid=0 AND objid=$1::oid AND NOT granted)`, key).Scan(&waiting); err != nil {
					t.Fatal(err)
				}
				if waiting {
					break
				}
				select {
				case err := <-normalDone:
					t.Fatal("normal entry did not reach paused upsert", err)
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				case <-time.After(5 * time.Millisecond):
				}
			}
			repairDone := make(chan error, 1)
			// Claim synchronously: a fixture failure must never silently exit the
			// worker goroutine while leaving a receiver waiting for its result.
			repairJobs := []*queue.Job{claimWork(t, e, Work{Kind: "chain-metadata-repair"}), claimWork(t, e, Work{Kind: "chain-metadata-repair"})}
			go func() {
				for _, repairJob := range repairJobs {
					if err := e.Process(ctx, repairJob); err != nil {
						repairDone <- err
						return
					}
				}
				repairDone <- nil
			}()
			// Correct entry-level serialization blocks the repair on the common fence.
			// Baseline instead completes it while the stale asset upsert is paused.
			repairFinished := false
			for {
				select {
				case err := <-repairDone:
					if err != nil {
						t.Fatal(err)
					}
					repairFinished = true
				default:
				}
				if repairFinished {
					break
				}
				var waiting bool
				if err = e.DB.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_locks WHERE locktype='advisory' AND classid=0 AND objid=714903519::oid AND NOT granted)`).Scan(&waiting); err != nil {
					t.Fatal(err)
				}
				if waiting {
					break
				}
				select {
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				case <-time.After(5 * time.Millisecond):
				}
			}
			release()
			await := func(done <-chan error) error {
				select {
				case err := <-done:
					return err
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			if err = await(normalDone); err != nil {
				t.Fatal(err)
			}
			if !repairFinished {
				if err = await(repairDone); err != nil {
					t.Fatal(err)
				}
			}
			saved, err := readMetadataRepair(ctx, e.DB.Pool, false)
			if err != nil || saved.State != "complete" {
				t.Fatal(saved, err)
			}
			var completed bool
			if err = e.DB.Pool.QueryRow(ctx, `SELECT completed_at IS NOT NULL FROM chain_metadata_repair WHERE chain='cardano'`).Scan(&completed); err != nil || !completed {
				t.Fatal("repair completion timestamp absent", completed, err)
			}
			a, err := e.DB.Asset(ctx, unit)
			if err != nil || a["name"] != "repaired" || a["image"] != "https://example.com/repaired" || a["complete"] != true || a["quantity"] != "1" {
				t.Fatal("normal entry overwrote finished repair", a, err)
			}
			var metadata store.Document
			if err = e.DB.Pool.QueryRow(ctx, `SELECT metadata FROM chain_history_assets WHERE unit=$1`, unit).Scan(&metadata); err != nil || metadata["name"] != "repaired" {
				t.Fatal(metadata, err)
			}
			if after := supplySnapshot(); after != beforeSupply {
				t.Fatal("projection changed supply/membership or primary cursor", beforeSupply, after)
			}
		})
	}
}
