package indexer

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
)

func TestHistoryMetadataRepairDenseBatchesResumeWholeBlocks(t *testing.T) {
	for _, test := range []struct {
		name, firstState              string
		perBlock, blocks, firstBlocks int
	}{
		{"five-dense-blocks", "scanning", 50, 7, 5},
		{"whole-block-crosses-budget", "scanning", 175, 3, 2},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			e.Provider.Config.HistorySource = "ogmios"
			seedHistoryCursor(t, e, 5000)
			if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_history_cursor SET height=10`); err != nil {
				t.Fatal(err)
			}
			p := strings.Repeat("a", 56)
			total := test.perBlock * test.blocks
			if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_assets(unit,policy_id,quantity,first_slot,updated_slot) SELECT $1||lpad(to_hex(n),4,'0'),$1,1,100,100 FROM generate_series(1,$2::int) n`, p, total); err != nil {
				t.Fatal(err)
			}
			if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO assets(chain,unit,policy_id,quantity,complete,body) SELECT 'cardano',unit,policy_id,'1',false,'{"quantity":"1","complete":false}' FROM chain_history_assets`); err != nil {
				t.Fatal(err)
			}
			blocks := []store.Document{}
			for block := 0; block < test.blocks; block++ {
				mints, names := store.Document{}, store.Document{}
				for n := block*test.perBlock + 1; n <= (block+1)*test.perBlock; n++ {
					asset := fmt.Sprintf("%04x", n)
					mints[asset] = "1"
					names[asset] = store.Document{"name": fmt.Sprintf("name-%d", n)}
				}
				raw := historyRawTx(fmt.Sprintf("%064x", block+100), []any{}, []any{}, store.Document{p: mints})
				raw["metadata"] = store.Document{"labels": store.Document{"721": store.Document{"json": store.Document{p: names}}}}
				b := store.Document{"height": block, "slot": (block + 1) * 100, "id": fmt.Sprintf("%064x", block+1), "transactions": []any{raw}}
				if block > 0 {
					b["ancestor"] = fmt.Sprintf("%064x", block)
				}
				blocks = append(blocks, b)
			}
			seedMetadataRepair(t, e, int64(test.blocks-1), int64(test.blocks*100), fmt.Sprintf("%064x", test.blocks))
			before := metadataProtectedSnapshot(t, e)
			var pulls atomic.Int64
			server := metadataRepairServer(t, e, blocks, "", &pulls)
			defer server.Close()
			if _, err := queue.Enqueue(ctx, e.DB.Pool, "chain-indexer-discover", Work{Kind: "chain-metadata-repair"}, "dense-fixture", 0); err != nil {
				t.Fatal(err)
			}
			claim := func() *queue.Job {
				t.Helper()
				job, err := e.Queue.Claim(ctx, "chain-indexer-discover")
				if err != nil || job == nil {
					t.Fatal("durable continuation missing", job, err)
				}
				return job
			}
			if err := e.Process(ctx, claim()); err != nil {
				t.Fatal(err)
			}
			saved, err := readMetadataRepair(ctx, e.DB.Pool, false)
			var named int
			if err != nil || saved.Height != int64(test.firstBlocks-1) || saved.Slot != int64(test.firstBlocks*100) || saved.State != test.firstState {
				t.Fatal("dense batch stopped at wrong checkpoint", saved, err)
			}
			if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM chain_history_assets WHERE metadata ? 'name'`).Scan(&named); err != nil || named != test.firstBlocks*test.perBlock {
				t.Fatal("block was split or metadata lost", named, err)
			}
			// A new process resumes the exact durable point. An injected commit
			// crash rolls back the entire remaining batch, including field versions.
			next := &Engine{DB: e.DB, Queue: e.Queue, Provider: e.Provider}
			defer next.Close()
			job := claim()
			if _, err = e.DB.Pool.Exec(ctx, `CREATE FUNCTION application.reject_dense_repair() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected crash'; END $$; CREATE TRIGGER dense_repair_crash BEFORE UPDATE ON chain_metadata_repair FOR EACH ROW EXECUTE FUNCTION application.reject_dense_repair()`); err != nil {
				t.Fatal(err)
			}
			if err = next.Process(ctx, job); err == nil {
				t.Fatal("injected commit crash succeeded")
			}
			failed, err := readMetadataRepair(ctx, e.DB.Pool, false)
			if err != nil || *failed != *saved {
				t.Fatal("failed batch advanced durable checkpoint", failed, err)
			}
			if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM chain_history_assets WHERE metadata ? 'name'`).Scan(&named); err != nil || named != test.firstBlocks*test.perBlock {
				t.Fatal("partial crash metadata committed", named, err)
			}
			if _, err = e.DB.Pool.Exec(ctx, `DROP TRIGGER dense_repair_crash ON chain_metadata_repair; DROP FUNCTION application.reject_dense_repair()`); err != nil {
				t.Fatal(err)
			}
			if err = next.Process(ctx, job); err != nil {
				t.Fatal(err)
			}
			saved, err = readMetadataRepair(ctx, e.DB.Pool, false)
			if err != nil || saved.State != "projecting" || saved.Height != int64(test.blocks-1) || saved.Hash != fmt.Sprintf("%064x", test.blocks) {
				t.Fatal("restart did not reach exact target", saved, err)
			}
			if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM chain_history_assets WHERE metadata ? 'name'`).Scan(&named); err != nil || named != total {
				t.Fatal("restart lost metadata", named, err)
			}
			if pulls.Load() != int64(test.blocks*2-test.firstBlocks) {
				t.Fatal("unbounded pulls or wrong resume point", pulls.Load())
			}
			for page := 0; page < (total+249)/250; page++ {
				if err := next.Process(ctx, claim()); err != nil {
					t.Fatal(err)
				}
			}
			saved, err = readMetadataRepair(ctx, e.DB.Pool, false)
			var active int
			var completed bool
			if err != nil || saved.State != "complete" {
				t.Fatal("bounded projection did not finish", saved, err)
			}
			if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM indexer_jobs WHERE queue='chain-indexer-discover' AND finished_at IS NULL),(SELECT completed_at IS NOT NULL FROM chain_metadata_repair)`).Scan(&active, &completed); err != nil || active != 0 || !completed {
				t.Fatal("completion scheduled more repair or lacks timestamp", active, completed, err)
			}
			if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM assets WHERE complete AND name LIKE 'name-%'`).Scan(&named); err != nil || named != total {
				t.Fatal("final projection lost metadata or completeness", named, err)
			}
			if after := metadataProtectedSnapshot(t, e); after != before {
				t.Fatal("metadata batching changed protected state", before, after)
			}
		})
	}
}
