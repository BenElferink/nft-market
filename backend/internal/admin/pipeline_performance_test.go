package admin

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

// Keep unrelated, completed history in the fixture, including 10,000
// market-window jobs at the selected venue whose parent remains their window: limiting reads to active
// work would make the hierarchy fast while silently hiding historical evidence.
func TestPipelineIndexedHierarchyWithLargeCompletedHistory(t *testing.T) {
	db := adminIntegrationDB(t)
	f := seedPipelineFixture(t, db)
	ctx := context.Background()
	const unrelated = 100000
	if _, err := db.Pool.Exec(ctx, `INSERT INTO work_windows(id,pipeline,entity_key,epoch,start_slot,end_slot,pending,body,completed_at)
 SELECT 'perf-window-'||g,CASE WHEN g%10<>1 THEN 'chain' ELSE 'market' END,CASE WHEN g%10<>1 THEN lpad(to_hex(g+100000),56,'0') ELSE $2::text END,0,0,1,0,jsonb_build_object('stream','created'),now() FROM generate_series(1,$1::integer)g`, unrelated, f.Address); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO indexer_jobs(queue,payload,finished_at)
 SELECT CASE WHEN g%10<>1 THEN 'chain-indexer-asset' ELSE 'market-indexer-item' END,
 jsonb_build_object('kind',CASE WHEN g%10<>1 THEN 'sync-asset' ELSE 'market-window' END,
 'policy',CASE WHEN g%10<>1 THEN lpad(to_hex(g+100000),56,'0') END,
 'address',CASE WHEN g%10=1 THEN $2::text END,'stream','created',
 'window','perf-window-'||g,'credential','SECRET'),now() FROM generate_series(1,$1::integer)g`, unrelated, f.Address); err != nil {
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
	var indexReady bool
	if err := db.Pool.QueryRow(ctx, `SELECT indisvalid AND indisready FROM pg_index WHERE indexrelid='public.console_windows_market_stream_key'::regclass`).Scan(&indexReady); err != nil || !indexReady {
		t.Fatalf("stream page index is not ready: %v %v", indexReady, err)
	}
	web := diagnosticRoleDB(t, db, "aggro_console_web")
	var defaultPlanMode string
	if err := web.Pool.QueryRow(ctx, `SHOW plan_cache_mode`).Scan(&defaultPlanMode); err != nil {
		t.Fatal(err)
	}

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
		if id.Kind == "stream" {
			// The one-connection web pool reuses the prepared statement. PostgreSQL
			// may choose a generic plan after five custom executions; keep repeating
			// this skewed venue query beyond that boundary under the same deadline.
			for attempt := 1; attempt <= 6; attempt++ {
				started := time.Now()
				repeated, err := ReadPipelineChildren(ctx, web, pipelineID(id), "", "", 100)
				if err != nil {
					t.Fatalf("prepared stream execution %d: %v", attempt+1, err)
				}
				encoded, err := json.Marshal(repeated)
				if err != nil || string(encoded) != string(raw) {
					t.Fatalf("prepared stream execution %d changed page: %v", attempt+1, err)
				}
				t.Logf("prepared stream execution %d: %s", attempt+1, time.Since(started))
			}
			var afterPlanMode string
			if err := web.Pool.QueryRow(ctx, `SHOW plan_cache_mode`).Scan(&afterPlanMode); err != nil {
				t.Fatal(err)
			}
			if afterPlanMode != defaultPlanMode {
				t.Fatalf("transaction plan setting leaked into pool: %s -> %s", defaultPlanMode, afterPlanMode)
			}
		}
	}
	// A completed job still links to its actual parent, with datum existence
	// determined without expanding every unrelated historical job.
	node, err := ReadPipelineDetail(ctx, web, pipelineID(pipelineIdentity{Kind: "job", Key: f.JobIDs["complete"]}))
	if err != nil || node.State != "complete" {
		t.Fatalf("completed evidence: %v %v", node, err)
	}
}

func TestPipelineStreamCandidateFiltersPreserveParentPrecedence(t *testing.T) {
	db := adminIntegrationDB(t)
	f := seedPipelineFixture(t, db)
	ctx := context.Background()
	insert := func(kind, stream, policy, window string) string {
		t.Helper()
		var id string
		if err := db.Pool.QueryRow(ctx, `INSERT INTO indexer_jobs(queue,payload)VALUES('market-indexer',jsonb_build_object('kind',$1::text,'stream',$2::text,'policy',NULLIF($3::text,''),'window',NULLIF($4::text,''),'address',$5::text))RETURNING id::text`, kind, stream, policy, window, f.Address).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return pipelineID(pipelineIdentity{Kind: "job", Key: id})
	}
	direct := insert("market-window", "created", "", "missing-window")
	windowed := insert("market-window", "created", "", "market-window")
	output := insert("scan-output", "created", "", "")
	spent := insert("market-window", "spent", "", "")
	resync := insert("market-window", "created", f.Policy, "")
	// Compare every safe field against the original parent projection on the
	// same persisted rows, including window, direct-stream and resync cases.
	original, err := os.ReadFile("../../migrations/016_console_pipeline.sql")
	if err != nil {
		t.Fatal(err)
	}
	oldSQL := string(original)
	oldSQL = oldSQL[strings.Index(oldSQL, "CREATE VIEW console_observe.pipeline_job_links AS"):strings.Index(oldSQL, "CREATE VIEW console_observe.pipeline_base_nodes AS")]
	oldSQL = strings.Replace(oldSQL, "CREATE VIEW console_observe.pipeline_job_links", "CREATE TEMP VIEW original_pipeline_job_links", 1)
	conn, err := db.Pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err = conn.Exec(ctx, oldSQL); err != nil {
		t.Fatal(err)
	}
	var differences int
	if err = conn.QueryRow(ctx, `SELECT count(*) FROM (
 (SELECT * FROM original_pipeline_job_links EXCEPT ALL SELECT * FROM console_observe.pipeline_job_links)
 UNION ALL
 (SELECT * FROM console_observe.pipeline_job_links EXCEPT ALL SELECT * FROM original_pipeline_job_links)) differences`).Scan(&differences); err != nil || differences != 0 {
		t.Fatalf("parent projection drift: %d %v", differences, err)
	}
	if err = conn.QueryRow(ctx, `SELECT count(*) FROM (
 (SELECT kind,key,aux,state,parent_kind,parent_key,parent_aux FROM console_observe.pipeline_nodes WHERE parent_kind='stream' EXCEPT ALL SELECT * FROM console_observe.pipeline_stream_candidates)
 UNION ALL
 (SELECT * FROM console_observe.pipeline_stream_candidates EXCEPT ALL SELECT kind,key,aux,state,parent_kind,parent_key,parent_aux FROM console_observe.pipeline_nodes WHERE parent_kind='stream')) differences`).Scan(&differences); err != nil || differences != 0 {
		t.Fatalf("stream projection drift: %d %v", differences, err)
	}

	// The per-kind optimized candidates must remain exactly the canonical
	// safe parent projection, including absent, malformed and catalog parents.
	unknownAddress := "addr_test1" + strings.Repeat("z", 30)
	if _, err = db.Pool.Exec(ctx, `INSERT INTO indexer_jobs(queue,payload)VALUES
 ('chain-indexer-asset',jsonb_build_object('kind','market-window','policy',$1::text,'address',$2::text,'stream','created','credential','SECRET')),
 ('market-indexer',jsonb_build_object('kind','market-window','address',$3::text,'stream','created','credential','SECRET')),
 ('market-indexer',jsonb_build_object('kind','market-window','address','invalid-address','stream','created'))`, f.Policy, f.Address, unknownAddress); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Pool.Exec(ctx, `INSERT INTO work_windows(id,pipeline,entity_key,epoch,start_slot,end_slot,pending,body)VALUES
 ('unknown-stream-window','market',$2,0,0,1,0,'{"stream":"created"}'),
 ('invalid-stream-window','market',$1,0,0,1,0,'{"stream":"unknown"}'),
 ('invalid-address-window','market','invalid-address',0,0,1,0,'{"stream":"created"}')`, f.Address, unknownAddress); err != nil {
		t.Fatal(err)
	}
	if err = db.Pool.QueryRow(ctx, `WITH optimized AS (
 SELECT * FROM console_observe.pipeline_stream_jobs UNION ALL SELECT * FROM console_observe.pipeline_stream_windows)
 SELECT count(*) FROM (
 (SELECT kind,key,aux,state,parent_kind,parent_key,parent_aux FROM console_observe.pipeline_nodes WHERE parent_kind='stream' EXCEPT ALL SELECT * FROM optimized)
 UNION ALL
 (SELECT * FROM optimized EXCEPT ALL SELECT kind,key,aux,state,parent_kind,parent_key,parent_aux FROM console_observe.pipeline_nodes WHERE parent_kind='stream')) differences`).Scan(&differences); err != nil || differences != 0 {
		t.Fatalf("optimized stream projection drift: %d %v", differences, err)
	}
	var jobsOID, windowsOID uint32
	if err = db.Pool.QueryRow(ctx, `SELECT 'public.indexer_jobs'::regclass::oid,'public.work_windows'::regclass::oid`).Scan(&jobsOID, &windowsOID); err != nil {
		t.Fatal(err)
	}
	web := diagnosticRoleDB(t, db, "aggro_console_web")
	var rawJobs, rawWindows, safeJobs, safeWindows, safeWrite bool
	if err = web.Pool.QueryRow(ctx, `SELECT has_table_privilege(current_user,$1::oid,'SELECT'),has_table_privilege(current_user,$2::oid,'SELECT'),has_table_privilege(current_user,'console_observe.pipeline_stream_jobs','SELECT'),has_table_privilege(current_user,'console_observe.pipeline_stream_windows','SELECT'),has_table_privilege(current_user,'console_observe.pipeline_stream_windows','UPDATE')`, jobsOID, windowsOID).Scan(&rawJobs, &rawWindows, &safeJobs, &safeWindows, &safeWrite); err != nil || rawJobs || rawWindows || !safeJobs || !safeWindows || safeWrite {
		t.Fatalf("optimized views widened role privileges: %v %v %v %v %v %v", rawJobs, rawWindows, safeJobs, safeWindows, safeWrite, err)
	}
	unknown, err := ReadPipelineChildren(ctx, web, pipelineID(pipelineIdentity{Kind: "stream", Key: unknownAddress, Aux: "created"}), "", "", 100)
	if err != nil || len(unknown.Items) != 0 {
		t.Fatalf("absent stream parent acquired children: %+v %v", unknown, err)
	}

	for _, test := range []struct {
		aux      string
		want     string
		excluded []string
	}{
		{"created", direct, []string{windowed, output, spent, resync}},
		{"created:" + f.Policy, resync, []string{direct, windowed, output, spent}},
	} {
		page, err := ReadPipelineChildren(ctx, db, pipelineID(pipelineIdentity{Kind: "stream", Key: f.Address, Aux: test.aux}), "", "", 100)
		if err != nil {
			t.Fatal(err)
		}
		seen := map[string]bool{}
		for _, node := range page.Items {
			seen[node.ID] = true
		}
		if !seen[test.want] {
			t.Fatalf("stream %s omitted direct work", test.aux)
		}
		for _, id := range test.excluded {
			if seen[id] {
				t.Fatalf("stream %s bypassed persisted parent precedence for %s", test.aux, id)
			}
		}
		paged := map[string]bool{}
		cursor := ""
		for {
			part, err := ReadPipelineChildren(ctx, db, pipelineID(pipelineIdentity{Kind: "stream", Key: f.Address, Aux: test.aux}), cursor, "", 1)
			if err != nil {
				t.Fatal(err)
			}
			for _, node := range part.Items {
				if paged[node.ID] || !seen[node.ID] {
					t.Fatal("unexpected or duplicate node across stream kind pages")
				}
				paged[node.ID] = true
			}
			if part.NextCursor == nil {
				break
			}
			cursor = *part.NextCursor
		}
		if len(paged) != len(seen) {
			t.Fatalf("stream pagination omitted nodes: %d versus %d", len(paged), len(seen))
		}
		for _, state := range []string{"ready", "active"} {
			filtered, err := ReadPipelineChildren(ctx, db, pipelineID(pipelineIdentity{Kind: "stream", Key: f.Address, Aux: test.aux}), "", state, 1)
			if err != nil {
				t.Fatal(err)
			}
			if len(filtered.Items) != 1 || filtered.Items[0].State != state {
				t.Fatalf("stream filter %s drift: %+v", state, filtered)
			}
		}

	}
}

func TestPipelineStageFallbackRequiresMissingCursor(t *testing.T) {
	db := adminIntegrationDB(t)
	f := seedPipelineFixture(t, db)
	ctx := context.Background()
	for _, test := range []struct{ stage, table, job string }{
		{"history", "chain_history_cursor", f.HistoryJob},
		{"repair", "chain_metadata_repair", f.RepairJob},
	} {
		id := pipelineID(pipelineIdentity{Kind: "job", Key: test.job})
		page, err := ReadPipelineChildren(ctx, db, "stage:"+test.stage, "", "", 100)
		if err != nil {
			t.Fatal(err)
		}
		for _, node := range page.Items {
			if node.ID == id {
				t.Fatal("job bypassed existing cursor parent", test.stage)
			}
		}
		if _, err = db.Pool.Exec(ctx, "DELETE FROM public."+test.table+" WHERE chain='cardano'"); err != nil {
			t.Fatal(err)
		}
		page, err = ReadPipelineChildren(ctx, db, "stage:"+test.stage, "", "", 100)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, node := range page.Items {
			found = found || node.ID == id
		}
		if !found {
			t.Fatal("fallback work hidden without cursor parent", test.stage)
		}
	}
}

func TestPipelineStreamPageTransitionsPreserveCanonicalOrder(t *testing.T) {
	db := adminIntegrationDB(t)
	f := seedPipelineFixture(t, db)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `INSERT INTO indexer_jobs(queue,payload,finished_at)SELECT 'market-indexer',jsonb_build_object('kind','market-window','address',$1::text,'stream','created','credential','SECRET'),CASE WHEN g%2=0 THEN now() END FROM generate_series(1,103)g`, f.Address); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO work_windows(id,pipeline,entity_key,epoch,start_slot,end_slot,pending,body,completed_at)VALUES('complete-stream-a','market',$1,0,0,1,0,'{"stream":"created"}',now()),('complete-stream-b','market',$1,0,0,1,0,'{"stream":"created"}',now())`, f.Address); err != nil {
		t.Fatal(err)
	}
	web := diagnosticRoleDB(t, db, "aggro_console_web")
	parent := pipelineID(pipelineIdentity{Kind: "stream", Key: f.Address, Aux: "created"})
	for _, tc := range []struct {
		state string
		limit int
	}{{"", 100}, {"", 2}, {"complete", 100}, {"ready", 100}, {"active", 1}} {
		rows, err := db.Pool.Query(ctx, `SELECT kind,key,aux FROM console_observe.pipeline_nodes WHERE parent_kind='stream' AND parent_key=$1 AND parent_aux='created' AND ($2='' OR state=$2) ORDER BY kind,key,aux`, f.Address, tc.state)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{}
		for rows.Next() {
			var id pipelineIdentity
			if err := rows.Scan(&id.Kind, &id.Key, &id.Aux); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			want = append(want, pipelineID(id))
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		rows.Close()
		got := []string{}
		cursor := ""
		for page := 0; ; page++ {
			if page > len(want)+1 {
				t.Fatal("stream pagination did not terminate")
			}
			part, err := ReadPipelineChildren(ctx, web, parent, cursor, tc.state, tc.limit)
			if err != nil {
				t.Fatal(tc, err)
			}
			for _, node := range part.Items {
				got = append(got, node.ID)
				raw, _ := json.Marshal(node)
				if strings.Contains(string(raw), "SECRET") {
					t.Fatal("stream page leaked fixture payload")
				}
			}
			if part.NextCursor == nil {
				break
			}
			cursor = *part.NextCursor
		}
		if len(got) != len(want) {
			t.Fatalf("stream kind boundary omitted rows: %+v got=%d want=%d", tc, len(got), len(want))
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("stream kind boundary reordered/duplicated row: %+v index=%d", tc, i)
			}
		}
	}
}
