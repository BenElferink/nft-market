package admin

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

func TestPipelineIdentityAndCursorBounds(t *testing.T) {
	policy := strings.Repeat("a", 56)
	address := "addr1" + strings.Repeat("q", 60)
	ids := []pipelineIdentity{{Kind: "stage", Key: "history"}, {Kind: "policy", Key: policy}, {Kind: "shard", Key: "0"}, {Kind: "venue", Key: address}, {Kind: "stream", Key: address, Aux: "created:" + policy}, {Kind: "resync", Key: policy, Aux: address}, {Kind: "window", Key: "window:001"}, {Kind: "datum", Key: strings.Repeat("b", 64)}, {Kind: "job", Key: "00000000-0000-0000-0000-000000000001"}}
	for _, id := range ids {
		raw := pipelineID(id)
		got, err := parsePipelineID(raw)
		if err != nil || got != id {
			t.Fatal("identity roundtrip", id, got, err)
		}
	}
	for _, raw := range []string{"stage:invented", "https://provider.invalid", "p1.bad!", strings.Repeat("x", 2049), pipelineID(pipelineIdentity{Kind: "policy", Key: "notpolicy"}), pipelineID(pipelineIdentity{Kind: "stream", Key: address, Aux: "invented"})} {
		if _, err := parsePipelineID(raw); !errors.Is(err, ErrInvalidObservationRequest) {
			t.Fatal("invalid identity accepted", raw, err)
		}
	}
	c := pipelineCursor{Parent: "stage:catalog", State: "ready", After: ids[1]}
	raw, _ := json.Marshal(c)
	cursor := base64.RawURLEncoding.EncodeToString(raw)
	if got, err := pipelineAfter(c.Parent, c.State, cursor); err != nil || got != c.After {
		t.Fatal("cursor roundtrip", got, err)
	}
	if _, err := pipelineAfter("stage:market", c.State, cursor); err == nil {
		t.Fatal("cross-parent cursor accepted")
	}
	if _, err := pipelineAfter(c.Parent, "leased", cursor); err == nil {
		t.Fatal("cross-filter cursor accepted")
	}
}
func TestPipelineTopologyKeepsProgressDomainsSeparate(t *testing.T) {
	data := map[string]any{"history": []any{map[string]any{"chain": "cardano", "slot": float64(500), "covered_slot": float64(300), "height": float64(10)}}, "repair": []any{map[string]any{"chain": "cardano", "state": "projecting", "slot": float64(100), "target_slot": float64(200), "height": float64(3), "target_height": float64(6)}}, "tipStatus": "unavailable"}
	top := buildPipelineTopology(data, nil)
	if len(top.Stages) != 6 || len(top.Edges) != 6 {
		t.Fatal("incomplete fixed topology", top)
	}
	history, repair := top.Stages[0], top.Stages[1]
	if history.State != "observed" {
		t.Fatal("cursor presence claimed worker activity", history.State)
	}
	if *history.Metrics["acceptedSlot"] != 500 || *history.Metrics["coveredSlot"] != 300 || history.Metrics["lagSlots"] != nil || history.Metrics["stableTargetSlot"] != nil {
		t.Fatal("history invented coverage or live tip", history)
	}
	if repair.State != "projecting" || *repair.Metrics["slot"] != 100 || *repair.Metrics["targetSlot"] != 200 {
		t.Fatal("repair conflated with primary history", repair)
	}
	raw, _ := json.Marshal(top)
	if strings.Contains(string(raw), "workerCount") {
		t.Fatal("invented workers", string(raw))
	}
}
func TestPipelinePersistedHierarchyAndSafePagination(t *testing.T) {
	db := adminIntegrationDB(t)
	ctx := context.Background()
	fixture := seedPipelineFixture(t, db)
	policy, orphan, address, datum := fixture.Policy, fixture.Orphan, fixture.Address, fixture.Datum
	jobIDs, historyJob, repairJob, kick, marketJob, datumJob := fixture.JobIDs, fixture.HistoryJob, fixture.RepairJob, fixture.Kick, fixture.MarketJob, fixture.DatumJob
	states := []string{"ready", "leased", "delayed", "exhausted", "complete", "retryable", "parked", "resolved"}
	children := func(id pipelineIdentity, state string, limit int) PipelinePage {
		t.Helper()
		page, err := ReadPipelineChildren(ctx, db, pipelineID(id), "", state, limit)
		if err != nil {
			t.Fatal("children", id, state, err)
		}
		return page
	}
	find := func(page PipelinePage, kind, key, aux string) PipelineNode {
		t.Helper()
		id := pipelineID(pipelineIdentity{Kind: kind, Key: key, Aux: aux})
		for _, n := range page.Items {
			if n.ID == id {
				return n
			}
		}
		t.Fatalf("node %s missing in %+v", id, page)
		return PipelineNode{}
	}
	stageCatalog := children(pipelineIdentity{Kind: "stage", Key: "catalog"}, "", 100)
	find(stageCatalog, "shard", "0", "")
	find(stageCatalog, "unlinked", "catalog", "")
	p := find(children(pipelineIdentity{Kind: "shard", Key: "0"}, "", 100), "policy", policy, "")
	if p.State != "incomplete" {
		t.Fatal("catalog state", p)
	}
	window := find(children(pipelineIdentity{Kind: "policy", Key: policy}, "", 100), "window", "catalog-window", "")
	if *window.Metrics["pending"] != 8 {
		t.Fatal("pending count fabricated", window)
	}
	seen := map[string]bool{}
	cursor := ""
	parent := pipelineID(pipelineIdentity{Kind: "window", Key: "catalog-window"})
	for {
		page, err := ReadPipelineChildren(ctx, db, parent, cursor, "", 3)
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range page.Items {
			if seen[n.ID] {
				t.Fatal("duplicate page", n)
			}
			seen[n.ID] = true
		}
		if page.NextCursor == nil {
			break
		}
		cursor = *page.NextCursor
	}
	if len(seen) != 8 {
		t.Fatal("missing queue states", seen)
	}
	for _, state := range states {
		n := find(children(pipelineIdentity{Kind: "window", Key: "catalog-window"}, state, 100), "job", jobIDs[state], "")
		if n.State != state {
			t.Fatal("wrong worker state", state, n)
		}
	}
	history := find(children(pipelineIdentity{Kind: "stage", Key: "history"}, "", 100), "history", "cardano", "")
	if *history.Metrics["acceptedSlot"] != 500 || *history.Metrics["coveredSlot"] != 300 {
		t.Fatal("accepted coverage conflated", history)
	}
	find(children(pipelineIdentity{Kind: "history", Key: "cardano"}, "", 100), "job", historyJob, "")
	find(children(pipelineIdentity{Kind: "repair", Key: "cardano"}, "", 100), "job", repairJob, "")
	find(children(pipelineIdentity{Kind: "stage", Key: "market"}, "", 100), "venue", address, "")
	venueChildren := children(pipelineIdentity{Kind: "venue", Key: address}, "", 100)
	find(venueChildren, "stream", address, "created")
	find(venueChildren, "stream", address, "spent")
	find(children(pipelineIdentity{Kind: "stream", Key: address, Aux: "created"}, "", 100), "window", "market-window", "")
	find(children(pipelineIdentity{Kind: "window", Key: "market-window"}, "", 100), "job", marketJob, "")
	if _, err := ReadPipelineDetail(ctx, db, pipelineID(pipelineIdentity{Kind: "datum", Key: strings.Repeat("e", 64)})); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal("ordinary datum-bearing output fabricated a waiting gate", err)
	}

	resync := find(children(pipelineIdentity{Kind: "stage", Key: "resync"}, "", 100), "resync", policy, address)
	if resync.State != "incomplete" {
		t.Fatal("resync completion invented", resync)
	}
	find(children(pipelineIdentity{Kind: "resync", Key: policy, Aux: address}, "", 100), "stream", address, "created:"+policy)
	sup := find(children(pipelineIdentity{Kind: "stream", Key: address, Aux: "created:" + policy}, "superseded", 100), "window", "superseded-window", "")
	if sup.Details["superseded"] != true || sup.Details["currentGeneration"] != false {
		t.Fatal("superseded generation misreported", sup)
	}
	datumNode := find(children(pipelineIdentity{Kind: "stage", Key: "datum"}, "", 100), "datum", datum, "")
	if datumNode.State != "leased" {
		t.Fatal("datum lease ignored", datumNode)
	}
	datumChild := find(children(pipelineIdentity{Kind: "datum", Key: datum}, "", 100), "job", datumJob, "")
	if datumChild.Details["linkage"] != "legacyUnlinked" {
		t.Fatal("legacy datum work claimed a window", datumChild)
	}
	find(children(pipelineIdentity{Kind: "unlinked", Key: "market"}, "", 100), "job", datumJob, "")
	find(children(pipelineIdentity{Kind: "unlinked", Key: "catalog"}, "", 100), "job", kick, "")
	find(children(pipelineIdentity{Kind: "unlinked", Key: "catalog"}, "", 100), "policy", orphan, "")
	for _, target := range []pipelineIdentity{{Kind: "job", Key: datumJob}, {Kind: "policy", Key: policy}, {Kind: "window", Key: "catalog-window"}, {Kind: "datum", Key: datum}} {
		n, err := ReadPipelineDetail(ctx, db, pipelineID(target))
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(n)
		for _, secret := range []string{"SECRET", "credential", "claim_token", "last_error", "\"payload\""} {
			if strings.Contains(string(raw), secret) {
				t.Fatal("unsafe projection", secret, string(raw))
			}
		}
	}
	for _, limit := range []int{0, 101} {
		if _, err := ReadPipelineChildren(ctx, db, "stage:catalog", "", "", limit); !errors.Is(err, ErrInvalidObservationRequest) {
			t.Fatal("unbounded request", limit, err)
		}
	}
	if _, err := ReadPipelineDetail(ctx, db, pipelineID(pipelineIdentity{Kind: "job", Key: "00000000-0000-0000-0000-000000000099"})); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal("missing node", err)
	}
	// The collector and web roles can read the narrow views, never raw jobs or writes.
	for _, role := range []string{"aggro_console_web", "aggro_console_collector"} {
		conn, err := db.Pool.Acquire(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = conn.Exec(ctx, "SET ROLE "+role); err != nil {
			t.Fatal(err)
		}
		if _, err = conn.Exec(ctx, `SELECT kind,key,state FROM console_observe.pipeline_nodes LIMIT 1`); err != nil {
			t.Fatal(role, err)
		}
		if _, err = conn.Exec(ctx, `SELECT payload FROM public.indexer_jobs`); err == nil {
			t.Fatal("raw jobs exposed", role)
		}
		if _, err = conn.Exec(ctx, `DELETE FROM public.work_windows`); err == nil {
			t.Fatal("worker mutation granted", role)
		}
		conn.Exec(ctx, "RESET ROLE")
		conn.Release()
	}
	// Collection can be partial without tip while its six persisted stages are usable.
	t.Setenv("OGMIOS_URL", "")
	data, status, _, err := collectPipeline(ctx, db)
	if err != nil || status != "partial" {
		t.Fatal("pipeline collection", status, err)
	}
	top, ok := data["topology"].(PipelineTopology)
	if !ok || len(top.Stages) != 6 {
		t.Fatal("topology missing", data)
	}
	if waiting := top.Stages[4].Metrics["waitingJobs"]; waiting == nil || *waiting != 1 {
		t.Fatal("ordinary datum-bearing output counted as a durable waiter", top.Stages[4])
	}

	if err = saveObservation(ctx, db, "pipeline", "fixture", status, "Tip unavailable", data); err != nil {
		t.Fatal(err)
	}
	node, err := ReadPipelineDetail(ctx, db, "stage:history")
	if err != nil || node.Metrics["stableTargetSlot"] != nil {
		t.Fatal("stage detail invented tip", node, err)
	}
}

type pipelineFixture struct {
	Policy, Complete, Orphan, Address, Datum         string
	JobIDs                                           map[string]string
	HistoryJob, RepairJob, Kick, MarketJob, DatumJob string
}

// seedPipelineFixture writes deterministic public identities and deliberately
// secret fixture payload fields so both browser QA and API tests use real links.
func seedPipelineFixture(t *testing.T, db *store.DB) pipelineFixture {
	t.Helper()
	ctx := context.Background()
	policy := "00" + strings.Repeat("a", 54)
	complete := "01" + strings.Repeat("b", 54)
	orphan := "02" + strings.Repeat("c", 54)
	address := "addr1" + strings.Repeat("q", 60)
	datum := strings.Repeat("d", 64)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO chain_history_cursor(chain,height,slot,block_hash,watch_hash,covered_slot,updated_at)VALUES('cardano',10,500,repeat('a',64),repeat('b',64),300,1000)`)
	exec(`INSERT INTO chain_metadata_repair(chain,target_height,target_slot,target_hash,watch_hash,height,slot,state)VALUES('cardano',6,200,repeat('a',64),repeat('b',64),3,100,'projecting')`)
	exec(`INSERT INTO policy_shards(chain,shard,current_policy,lease_until)VALUES('cardano',0,$1,$2),('cardano',1,NULL,0)`, policy, time.Now().Add(time.Minute).UnixMilli())
	exec(`INSERT INTO collections(chain,policy_id,assets_complete,catalog_epoch,catalog_cursor_slot,catalog_window,body)VALUES('cardano',$1,false,2,250,'{"id":"catalog-window"}','{"credential":"SECRET"}'),('cardano',$2,true,1,300,NULL,'{}'),('cardano',$3,false,1,0,NULL,'{}')`, policy, complete, orphan)
	exec(`UPDATE collections SET asset_count=1200,nft_count=1190,on_chain_asset_count=1234 WHERE chain='cardano' AND policy_id=$1`, policy)
	exec(`INSERT INTO discover_addresses(chain,address,body)VALUES('cardano',$1,'{"createdSlot":30,"spentSlot":20,"createdWindow":"market-window","leaseUntil":0,"credential":"SECRET"}')`, address)
	exec(`INSERT INTO market_resync_windows(chain,address,policy_id,body)VALUES('cardano',$1,$2,'{"epoch":5,"targetSlot":200,"createdSlot":150,"spentSlot":200,"createdWindow":"resync-window","credential":"SECRET"}')`, address, policy)
	exec(`INSERT INTO work_windows(id,pipeline,entity_key,epoch,start_slot,end_slot,pending,body)VALUES('catalog-window','chain',$1,2,1,100,8,jsonb_build_object('kind','policy-window','policy',$1::text,'metadata','SECRET')),('market-window','market',$2,0,1,100,1,jsonb_build_object('kind','market-window','address',$2::text,'stream','created')),('resync-window','market',$2,5,1,200,1,jsonb_build_object('kind','market-window','address',$2::text,'stream','created','policy',$1::text)),('superseded-window','market',$2,4,1,100,2,jsonb_build_object('policy',$1::text,'stream','created','superseded',true,'supersededAt',1000)),('orphan-window','chain','missing-policy',0,0,1,1,'{}')`, policy, address)
	seed := func(queue string, work map[string]any, state string) string {
		t.Helper()
		work["credential"] = "SECRET"
		work["metadata"] = map[string]any{"secret": "SECRET"}
		raw, _ := json.Marshal(work)
		var id string
		err := db.Pool.QueryRow(ctx, `INSERT INTO indexer_jobs(queue,payload,attempts,max_attempts,recovery_attempt,run_at,locked_until,finished_at,last_error)VALUES($1,$2,CASE WHEN $3 IN ('leased','exhausted') THEN 6 ELSE 0 END,6,CASE WHEN $3='parked' THEN 3 ELSE 0 END,CASE WHEN $3='delayed' THEN now()+interval '1 hour' ELSE now() END,CASE WHEN $3='leased' THEN now()+interval '1 hour' END,CASE WHEN $3 IN ('complete','retryable','parked','resolved') THEN now() END,'SECRET')RETURNING id::text`, queue, raw, state).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		if state == "retryable" || state == "parked" || state == "resolved" {
			exec(`INSERT INTO queue_failures(job_id,queue,payload,parked_at,resolved_at)VALUES($1::uuid,$2,$3,CASE WHEN $4='parked' THEN now() END,CASE WHEN $4='resolved' THEN now() END)`, id, queue, raw, state)
		}
		return id
	}
	states := []string{"ready", "leased", "delayed", "exhausted", "complete", "retryable", "parked", "resolved"}
	jobIDs := map[string]string{}
	for _, state := range states {
		jobIDs[state] = seed("chain-indexer-asset", map[string]any{"kind": "sync-asset", "policy": policy, "unit": policy + "01", "window": "catalog-window", "epoch": 2}, state)
	}
	historyJob := seed("chain-indexer-discover", map[string]any{"kind": "chain-discover"}, "leased")
	repairJob := seed("chain-indexer-discover", map[string]any{"kind": "chain-metadata-repair"}, "ready")
	kick := seed("chain-indexer-discover", map[string]any{"kind": "chain-start"}, "ready")
	marketJob := seed("market-indexer-item", map[string]any{"kind": "scan-output", "window": "market-window", "address": address, "stream": "created", "match": map[string]any{"datum_hash": strings.Repeat("e", 64)}}, "ready")
	datumJob := seed("market-indexer-item", map[string]any{"kind": "scan-output", "address": address, "stream": "created", "policy": policy, "match": map[string]any{"datum_hash": datum, "body": "SECRET"}}, "delayed")
	exec(`UPDATE indexer_jobs SET waiting_datum_hash=$2 WHERE id=$1::uuid`, datumJob, datum)
	exec(`INSERT INTO datum_lookup_state(hash,misses,next_remote_at,lease_until,failure_kind)VALUES($1,2,now()+interval '1 hour',now()+interval '1 minute','missing')`, datum)

	return pipelineFixture{Policy: policy, Complete: complete, Orphan: orphan, Address: address, Datum: datum, JobIDs: jobIDs, HistoryJob: historyJob, RepairJob: repairJob, Kick: kick, MarketJob: marketJob, DatumJob: datumJob}
}

func TestPipelineHundredRowBoundaryAndUnknownLinks(t *testing.T) {
	db := adminIntegrationDB(t)
	ctx := context.Background()
	f := seedPipelineFixture(t, db)
	_, err := db.Pool.Exec(ctx, `INSERT INTO indexer_jobs(queue,payload)SELECT 'chain-indexer-asset',jsonb_build_object('kind','sync-asset','policy',$1::text,'window','catalog-window','unit',$1::text||lpad(to_hex(g),2,'0'))FROM generate_series(1,103)g`, f.Policy)
	if err != nil {
		t.Fatal(err)
	}
	parent := pipelineID(pipelineIdentity{Kind: "window", Key: "catalog-window"})
	first, err := ReadPipelineChildren(ctx, db, parent, "", "", 100)
	if err != nil || len(first.Items) != 100 || first.NextCursor == nil {
		t.Fatal("first100page", len(first.Items), err)
	}
	second, err := ReadPipelineChildren(ctx, db, parent, *first.NextCursor, "", 100)
	if err != nil || len(second.Items) != 11 || second.NextCursor != nil {
		t.Fatal("remaining11page", len(second.Items), err)
	}
	if _, err = ReadPipelineChildren(ctx, db, "stage:catalog", *first.NextCursor, "", 100); !errors.Is(err, ErrInvalidObservationRequest) {
		t.Fatal("cross-parent cursor reached SQL", err)
	}
	if _, err = ReadPipelineChildren(ctx, db, parent, *first.NextCursor, "ready", 100); !errors.Is(err, ErrInvalidObservationRequest) {
		t.Fatal("cross-state cursor reached SQL", err)
	}
	// A persisted waiter may outlive its shared lookup gate; it remains visible
	// with unknown gate state and retains its original unlinked parent.
	if _, err = db.Pool.Exec(ctx, `DELETE FROM datum_lookup_state WHERE hash=$1`, f.Datum); err != nil {
		t.Fatal(err)
	}
	node, err := ReadPipelineDetail(ctx, db, pipelineID(pipelineIdentity{Kind: "datum", Key: f.Datum}))
	if err != nil || node.State != "unknown" || node.Details["gatePresent"] != false || node.Metrics["misses"] != nil {
		t.Fatal("missing gate fabricated", node, err)
	}
	// Renaming the late-role wrapper chain must retain every prior grant family.
	if _, err = db.Pool.Exec(ctx, `REVOKE SELECT ON console_observe.pipeline_nodes FROM aggro_console_web;SELECT console_observe.reconcile_grants()`); err != nil {
		t.Fatal(err)
	}
	var allowed bool
	if err = db.Pool.QueryRow(ctx, `SELECT has_table_privilege('aggro_console_web','console_observe.pipeline_nodes','SELECT')`).Scan(&allowed); err != nil || !allowed {
		t.Fatal("late grant reconciliation omitted pipeline", allowed, err)
	}
	var expose bool
	if err = db.Pool.QueryRow(ctx, `SELECT has_function_privilege('aggro_console_web','console_observe.reconcile_pipeline_grants()','EXECUTE')`).Scan(&expose); err != nil || expose {
		t.Fatal("web can reconcile grants", expose, err)
	}
}

func TestPipelineStageStatesDescribeEvidenceRatherThanLiveness(t *testing.T) {
	number := func(n float64) *float64 { return &n }
	summary := map[string]map[string]*float64{"catalog": {"policies": number(1), "incomplete": number(1)}, "market": {"venues": number(1)}}
	top := buildPipelineTopology(map[string]any{}, summary)
	if top.Stages[0].State != "unknown" || top.Stages[2].State != "incomplete" || top.Stages[3].State != "observed" {
		t.Fatal("row presence overstated liveness", top)
	}
	summary["catalog"]["incomplete"] = number(0)
	data := map[string]any{"queues": []any{map[string]any{"queue": "market-indexer-item", "ready": float64(1)}}}
	top = buildPipelineTopology(data, summary)
	if top.Stages[2].State != "complete" || top.Stages[3].State != "pending" {
		t.Fatal("persisted counters/flags ignored", top)
	}
}

// seedPipelineScaleFixture uses set-based inserts so fixture setup itself does
// not hide an accidental per-row query pattern in the reads under test.
func seedPipelineScaleFixture(t *testing.T, db *store.DB) pipelineFixture {
	t.Helper()
	started := time.Now()
	f := seedPipelineFixture(t, db)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `INSERT INTO collections(chain,policy_id,assets_complete,catalog_epoch,catalog_cursor_slot,body) SELECT 'cardano','04'||lpad(to_hex(g),54,'0'),false,1,0,'{}'::jsonb FROM generate_series(1,2000)g`); err != nil {
		t.Fatal("seed 2000 policies", err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO work_windows(id,pipeline,entity_key,epoch,start_slot,end_slot,pending,body) SELECT 'scale-window-'||lpad(g::text,6,'0'),'chain',$1,2,g,g+1,10,jsonb_build_object('kind','policy-window','policy',$1::text) FROM generate_series(1,1000)g`, f.Policy); err != nil {
		t.Fatal("seed 1000 windows", err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO indexer_jobs(queue,payload) SELECT 'chain-indexer-asset',jsonb_build_object('kind','sync-asset','policy',$1::text,'window',CASE WHEN g<=2000 THEN 'catalog-window' ELSE 'scale-window-'||lpad((1+(g%1000))::text,6,'0') END,'unit',$1::text||lpad(to_hex(g),4,'0'),'epoch',2) FROM generate_series(1,10000)g`, f.Policy); err != nil {
		t.Fatal("seed 10000 unfinished jobs", err)
	}
	if _, err := db.Pool.Exec(ctx, `ANALYZE collections; ANALYZE work_windows; ANALYZE indexer_jobs; ANALYZE queue_failures`); err != nil {
		t.Fatal("analyze populated fixture", err)
	}
	t.Logf("seed 2000 policies, 1000 windows, 10000 unfinished jobs: %s", time.Since(started))
	return f
}

func TestPipelineLargePopulationQueryBounds(t *testing.T) {
	db := adminIntegrationDB(t)
	f := seedPipelineScaleFixture(t, db)
	ctx := context.Background()
	checkPayload := func(name string, value any, maximum int) {
		t.Helper()
		raw, err := json.Marshal(value)
		if err != nil || len(raw) > maximum {
			t.Fatalf("%s payload: %d bytes (maximum %d), error %v", name, len(raw), maximum, err)
		}
		t.Logf("%s payload: %d bytes", name, len(raw))
	}
	readPage := func(name, parent string, expectFull bool) PipelinePage {
		t.Helper()
		started := time.Now()
		page, err := ReadPipelineChildren(ctx, db, parent, "", "", 100)
		if err != nil {
			t.Fatalf("%s under 3s statement timeout: %v", name, err)
		}
		if len(page.Items) > 100 || (expectFull && (len(page.Items) != 100 || page.NextCursor == nil)) {
			t.Fatalf("%s bounded page: %d rows, cursor %v", name, len(page.Items), page.NextCursor)
		}
		checkPayload(name, page, 512*1024)
		t.Logf("%s read: %s", name, time.Since(started))
		return page
	}
	readPage("catalog root", "stage:catalog", false)
	readPage("shard policies", pipelineID(pipelineIdentity{Kind: "shard", Key: "0"}), true)
	readPage("policy windows", pipelineID(pipelineIdentity{Kind: "policy", Key: f.Policy}), true)
	page := readPage("window jobs", pipelineID(pipelineIdentity{Kind: "window", Key: "catalog-window"}), true)
	started := time.Now()
	node, err := ReadPipelineDetail(ctx, db, page.Items[0].ID)
	if err != nil || node.ID != page.Items[0].ID || node.Kind != "job" {
		t.Fatal("exact job detail under 3s statement timeout", node, err)
	}
	checkPayload("exact job detail", node, 16*1024)
	t.Logf("exact job detail read: %s", time.Since(started))
	started = time.Now()
	var summary map[string]map[string]*float64
	err = readOnly(ctx, db, func(tx pgx.Tx) error {
		var timeout string
		if err := tx.QueryRow(ctx, `SHOW statement_timeout`).Scan(&timeout); err != nil {
			return err
		}
		if timeout != "3s" {
			t.Fatalf("summary SQL deadline changed: %s", timeout)
		}
		var err error
		summary, err = readPipelineSummary(ctx, tx)
		return err
	})
	if err != nil || summary["catalog"]["policies"] == nil || *summary["catalog"]["policies"] != 2003 {
		t.Fatal("persisted pipeline summary under 3s statement timeout", summary, err)
	}
	checkPayload("stage summary", summary, 16*1024)
	t.Logf("stage summary read: %s", time.Since(started))
	t.Setenv("OGMIOS_URL", "")
	started = time.Now()
	data, status, _, err := collectPipeline(ctx, db)
	if err != nil || status != "partial" {
		t.Fatal("full pipeline collection under per-statement deadline", status, err)
	}
	if top, ok := data["topology"].(PipelineTopology); !ok || len(top.Stages) != 6 {
		t.Fatal("large-population topology missing", data["topology"])
	}
	checkPayload("pipeline snapshot", data, 2*1024*1024)
	t.Logf("pipeline collection: %s", time.Since(started))
}
