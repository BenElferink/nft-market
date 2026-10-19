package admin

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// Keep unrelated, completed history in the fixture: limiting reads to active
// work would make the hierarchy fast while silently hiding historical evidence.
func TestPipelineIndexedHierarchyWithLargeCompletedHistory(t *testing.T) {
	db := adminIntegrationDB(t)
	f := seedPipelineFixture(t, db)
	ctx := context.Background()
	const unrelated = 100000
	if _, err := db.Pool.Exec(ctx, `INSERT INTO work_windows(id,pipeline,entity_key,epoch,start_slot,end_slot,pending,body,completed_at)
 SELECT 'perf-window-'||g,'chain',lpad(to_hex(g+100000),56,'0'),0,0,1,0,'{}',now() FROM generate_series(1,$1::integer)g`, unrelated); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO indexer_jobs(queue,payload,finished_at)
 SELECT 'chain-indexer-asset',jsonb_build_object('kind','sync-asset','policy',lpad(to_hex(g+100000),56,'0'),'window','perf-window-'||g,'credential','SECRET'),now() FROM generate_series(1,$1::integer)g`, unrelated); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO collections(chain,policy_id,body)
 SELECT 'cardano',lpad(to_hex(g+100000),56,'0'),'{}' FROM generate_series(1,10000)g`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `ANALYZE indexer_jobs; ANALYZE work_windows; ANALYZE collections`); err != nil {
		t.Fatal(err)
	}
	// Exercise the real web role: helper views must be granted while raw tables
	// remain inaccessible, including after an ordinary grant reconciliation.
	if _, err := db.Pool.Exec(ctx, `SELECT console_observe.reconcile_grants()`); err != nil {
		t.Fatal(err)
	}
	web := diagnosticRoleDB(t, db, "aggro_console_web")

	for _, id := range []pipelineIdentity{{Kind: "policy", Key: f.Policy}, {Kind: "window", Key: "catalog-window"}, {Kind: "shard", Key: "0"}, {Kind: "stage", Key: "catalog"}, {Kind: "stage", Key: "datum"}, {Kind: "datum", Key: f.Datum}, {Kind: "stream", Key: f.Address, Aux: "created"}} {
		start := time.Now()
		page, err := ReadPipelineChildren(ctx, web, pipelineID(id), "", "", 100)
		if err != nil {
			t.Fatalf("bounded hierarchy %v: %v", id, err)
		}
		t.Logf("%s children: %s", id.Kind, time.Since(start))
		if len(page.Items) == 0 {
			t.Fatalf("missing fixture children %v", id)
		}
		raw, _ := json.Marshal(page)
		if strings.Contains(string(raw), "SECRET") {
			t.Fatal("raw payload leaked")
		}
	}
	// A completed job still links to its actual parent, with datum existence
	// determined without expanding every unrelated historical job.
	node, err := ReadPipelineDetail(ctx, web, pipelineID(pipelineIdentity{Kind: "job", Key: f.JobIDs["complete"]}))
	if err != nil || node.State != "complete" {
		t.Fatalf("completed evidence: %v %v", node, err)
	}
}
