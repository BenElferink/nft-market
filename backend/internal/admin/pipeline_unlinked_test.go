package admin

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestPipelineUnlinkedBucketsRemainBoundedAndEquivalent(t *testing.T) {
	db := adminIntegrationDB(t)
	f := seedPipelineFixture(t, db)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `INSERT INTO indexer_jobs(queue,payload)VALUES
 ('chain-indexer-asset',jsonb_build_object('kind','market-window','policy',$1::text,'address',$2::text,'stream','created')),
 ('market-indexer-item',jsonb_build_object('kind','chain-discover','policy',$1::text)),
 ('chain-indexer-asset','{"kind":"unknown-legacy-kind","policy":"malformed","window":"missing"}')`, f.Policy, f.Address); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO work_windows(id,pipeline,entity_key,start_slot,end_slot,pending,body)VALUES('unlinked-market-window','market','legacy-invalid-address',0,1,1,'{}')`); err != nil {
		t.Fatal(err)
	}
	var differences int
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM (
 (SELECT kind,key,aux,state,parent_kind,parent_key,parent_aux FROM console_observe.pipeline_nodes WHERE parent_kind='unlinked'
 EXCEPT ALL SELECT kind,key,aux,state,parent_kind,parent_key,parent_aux FROM console_observe.pipeline_unlinked_candidates)
 UNION ALL
 (SELECT kind,key,aux,state,parent_kind,parent_key,parent_aux FROM console_observe.pipeline_unlinked_candidates
 EXCEPT ALL SELECT kind,key,aux,state,parent_kind,parent_key,parent_aux FROM console_observe.pipeline_nodes WHERE parent_kind='unlinked')) differences`).Scan(&differences); err != nil || differences != 0 {
		t.Fatalf("structural unlinked projection drift: %d %v", differences, err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO indexer_jobs(queue,payload,finished_at)
 SELECT 'market-indexer-item',jsonb_build_object('kind','scan-output','address',$1::text,'window',CASE WHEN g%2=0 THEN 'market-window' ELSE 'legacy-missing-'||g END,'credential','SECRET'),CASE WHEN g%3=0 THEN now() END FROM generate_series(1,20000)g`, f.Address); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO indexer_jobs(queue,payload)
 SELECT 'chain-indexer-asset',jsonb_build_object('kind','sync-asset','policy',$1::text,'window','catalog-window') FROM generate_series(1,20000)g`, f.Policy); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `ANALYZE indexer_jobs;ANALYZE work_windows;SELECT console_observe.reconcile_grants()`); err != nil {
		t.Fatal(err)
	}
	web := diagnosticRoleDB(t, db, "aggro_console_web")
	var rawRead, safeRead bool
	if err := db.Pool.QueryRow(ctx, `SELECT has_table_privilege('aggro_console_web','public.indexer_jobs','SELECT'),has_table_privilege('aggro_console_web','console_observe.pipeline_unlinked_candidates','SELECT')`).Scan(&rawRead, &safeRead); err != nil || rawRead || !safeRead {
		t.Fatalf("unlinked privilege boundary: raw=%t safe=%t %v", rawRead, safeRead, err)
	}
	parent := pipelineID(pipelineIdentity{Kind: "unlinked", Key: "market"})
	first, err := ReadPipelineChildren(ctx, web, parent, "", "", 100)
	if err != nil || len(first.Items) != 100 || first.NextCursor == nil {
		t.Fatalf("market unlinked first page: %d %v", len(first.Items), err)
	}
	seen := map[string]bool{}
	for _, n := range first.Items {
		seen[n.ID] = true
	}
	next, err := ReadPipelineChildren(ctx, web, parent, *first.NextCursor, "", 100)
	if err != nil || len(next.Items) != 100 {
		t.Fatalf("market unlinked next page: %d %v", len(next.Items), err)
	}
	for _, n := range next.Items {
		if seen[n.ID] {
			t.Fatal("duplicate unlinked cursor identity")
		}
	}
	raw, _ := json.Marshal(first)
	if strings.Contains(string(raw), "SECRET") {
		t.Fatal("raw job payload leaked")
	}
	for _, test := range []struct{ bucket, state, kind, key string }{
		{"market", "active", "window", "unlinked-market-window"},
		{"catalog", "incomplete", "policy", f.Orphan},
	} {
		page, err := ReadPipelineChildren(ctx, web, pipelineID(pipelineIdentity{Kind: "unlinked", Key: test.bucket}), "", test.state, 100)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, n := range page.Items {
			if n.State != test.state {
				t.Fatal("unlinked filter drift", n.State)
			}
			found = found || n.ID == pipelineID(pipelineIdentity{Kind: test.kind, Key: test.key})
		}
		if !found {
			t.Fatal("missing orphan evidence", test)
		}
	}
	// Exercise lexicographic transitions across all three disjoint kinds.
	catalog := pipelineID(pipelineIdentity{Kind: "unlinked", Key: "catalog"})
	var expected int
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM console_observe.pipeline_nodes WHERE parent_kind='unlinked' AND parent_key='catalog'`).Scan(&expected); err != nil {
		t.Fatal(err)
	}
	catalogSeen := map[string]bool{}
	cursor := ""
	for pageNumber := 0; ; pageNumber++ {
		if pageNumber > 50 {
			t.Fatal("catalog unlinked pagination did not terminate")
		}
		page, err := ReadPipelineChildren(ctx, web, catalog, cursor, "", 1)
		if err != nil {
			t.Fatal(err)
		}
		for _, node := range page.Items {
			if catalogSeen[node.ID] {
				t.Fatal("duplicate cross-kind unlinked page")
			}
			catalogSeen[node.ID] = true
		}
		if page.NextCursor == nil {
			break
		}
		cursor = *page.NextCursor
	}
	if len(catalogSeen) != expected {
		t.Fatalf("cross-kind unlinked pagination omitted evidence: %d versus %d", len(catalogSeen), expected)
	}

}

func TestPipelineUnlinkedStateFiltersCoverEveryKind(t *testing.T) {
	db := adminIntegrationDB(t)
	f := seedPipelineFixture(t, db)
	ctx := context.Background()
	web := diagnosticRoleDB(t, db, "aggro_console_web")
	for _, state := range []string{"ready", "leased", "delayed", "exhausted", "complete", "retryable", "parked", "resolved"} {
		var id string
		if err := db.Pool.QueryRow(ctx, `INSERT INTO indexer_jobs(queue,payload,attempts,max_attempts,recovery_attempt,run_at,locked_until,finished_at)
 VALUES('market-indexer-item','{"kind":"scan-output","window":"missing-unlinked-window"}',CASE WHEN $1 IN ('leased','exhausted') THEN 6 ELSE 0 END,6,CASE WHEN $1='parked' THEN 3 ELSE 0 END,CASE WHEN $1='delayed' THEN now()+interval '1 hour' ELSE now() END,CASE WHEN $1='leased' THEN now()+interval '1 hour' END,CASE WHEN $1 IN ('complete','retryable','parked','resolved') THEN now() END)RETURNING id::text`, state).Scan(&id); err != nil {
			t.Fatal(err)
		}
		if state == "retryable" || state == "parked" || state == "resolved" {
			if _, err := db.Pool.Exec(ctx, `INSERT INTO queue_failures(job_id,queue,payload,parked_at,resolved_at)VALUES($1::uuid,'market-indexer-item','{}',CASE WHEN $2='parked' THEN now() END,CASE WHEN $2='resolved' THEN now() END)`, id, state); err != nil {
				t.Fatal(err)
			}
		}
		page, err := ReadPipelineChildren(ctx, web, pipelineID(pipelineIdentity{Kind: "unlinked", Key: "market"}), "", state, 100)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, n := range page.Items {
			if n.State != state {
				t.Fatal("unlinked job state mismatch")
			}
			found = found || n.ID == pipelineID(pipelineIdentity{Kind: "job", Key: id})
		}
		if !found {
			t.Fatal("unlinked job hidden", state)
		}
	}
	for _, state := range []string{"incomplete", "complete", "parked"} {
		policy := f.Orphan
		if state != "incomplete" {
			prefix := "ff"
			if state == "complete" {
				prefix = "fe"
			}
			policy = prefix + strings.Repeat("a", 54)
			if _, err := db.Pool.Exec(ctx, `INSERT INTO collections(chain,policy_id,assets_complete,catalog_gap_parked,body)VALUES('cardano',$1,$2,$3,'{}')`, policy, state == "complete", state == "parked"); err != nil {
				t.Fatal(err)
			}
		}
		page, err := ReadPipelineChildren(ctx, web, pipelineID(pipelineIdentity{Kind: "unlinked", Key: "catalog"}), "", state, 100)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, n := range page.Items {
			if n.State != state {
				t.Fatal("unlinked policy state mismatch")
			}
			found = found || n.ID == pipelineID(pipelineIdentity{Kind: "policy", Key: policy})
		}
		if !found {
			t.Fatal("orphan policy hidden", state)
		}
	}
	for _, state := range []string{"active", "complete", "superseded"} {
		id := "unlinked-window-" + state
		if _, err := db.Pool.Exec(ctx, `INSERT INTO work_windows(id,pipeline,entity_key,start_slot,end_slot,pending,body,completed_at)VALUES($1,'market','missing-address',0,1,0,jsonb_build_object('superseded',$2::boolean),CASE WHEN $3 THEN now() END)`, id, state == "superseded", state == "complete"); err != nil {
			t.Fatal(err)
		}
		page, err := ReadPipelineChildren(ctx, web, pipelineID(pipelineIdentity{Kind: "unlinked", Key: "market"}), "", state, 100)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, n := range page.Items {
			if n.State != state {
				t.Fatal("unlinked window state mismatch")
			}
			found = found || n.ID == pipelineID(pipelineIdentity{Kind: "window", Key: id})
		}
		if !found {
			t.Fatal("orphan window hidden", state)
		}
	}
	// A historical failure record must not override an unfinished job's live
	// state or leak it into the finished failure-driven read subset.
	var unfinished string
	if err := db.Pool.QueryRow(ctx, `INSERT INTO indexer_jobs(queue,payload)VALUES('market-indexer-item','{}')RETURNING id::text`).Scan(&unfinished); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO queue_failures(job_id,queue,payload,parked_at)VALUES($1::uuid,'market-indexer-item','{}',now())`, unfinished); err != nil {
		t.Fatal(err)
	}
	var failureDrift int
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM (
 (SELECT * FROM console_observe.pipeline_unlinked_jobs WHERE state IN ('retryable','parked','resolved')
 EXCEPT ALL SELECT * FROM console_observe.pipeline_unlinked_failures)
 UNION ALL
 (SELECT * FROM console_observe.pipeline_unlinked_failures
 EXCEPT ALL SELECT * FROM console_observe.pipeline_unlinked_jobs WHERE state IN ('retryable','parked','resolved'))) differences`).Scan(&failureDrift); err != nil || failureDrift != 0 {
		t.Fatalf("native failure subset drift: %d %v", failureDrift, err)
	}

}
