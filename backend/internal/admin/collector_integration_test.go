package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestCollectorSQLFreshnessPagingAndQueueSemantics(t *testing.T) {
	db := adminIntegrationDB(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	// Independent queue states match the worker's final-attempt lease semantics.
	exec(`INSERT INTO indexer_jobs(queue,payload,run_at,locked_until,attempts,max_attempts,waiting_datum_hash) VALUES
 ('fixture','{}',now()-interval '5 minutes',NULL,0,6,NULL),
 ('fixture','{}',now(),now()+interval '1 minute',6,6,NULL),
 ('fixture','{}',now()+interval '5 minutes',NULL,0,6,repeat('a',64)),
 ('fixture','{}',now(),NULL,6,6,NULL)`)
	exec(`WITH j AS(INSERT INTO indexer_jobs(queue,payload,finished_at)VALUES('fixture','{}',now()) RETURNING id)INSERT INTO queue_failures(job_id,queue,payload)SELECT id,'fixture','{}'FROM j`)
	// Terminal recovery generations remain parked even if an older writer did not stamp parked_at.
	exec(`WITH j AS(INSERT INTO indexer_jobs(queue,payload,finished_at,recovery_attempt)VALUES('fixture','{}',now(),3) RETURNING id)INSERT INTO queue_failures(job_id,queue,payload)SELECT id,'fixture','{}'FROM j`)
	var ready, leased, delayed, exhausted, waiting, unfinished, retryable, parked int
	var oldest *time.Time
	err := db.Pool.QueryRow(ctx, `SELECT ready,leased,delayed,exhausted,"waitingDatum",unfinished,"retryableFailures","parkedFailures","oldestReadyAt" FROM console_observe.queue_summary WHERE queue='fixture'`).Scan(&ready, &leased, &delayed, &exhausted, &waiting, &unfinished, &retryable, &parked, &oldest)
	if err != nil || ready != 1 || leased != 1 || delayed != 1 || exhausted != 1 || waiting != 1 || unfinished != 4 || retryable != 1 || parked != 1 || oldest == nil {
		t.Fatalf("exclusive queue states %d %d %d %d waiting=%d unfinished=%d failures=%d/%d at=%v error=%v", ready, leased, delayed, exhausted, waiting, unfinished, retryable, parked, oldest, err)
	}
	// Successful partial payloads are fresh. Later source failures retain them.
	if err = saveObservation(ctx, db, "pipeline", "fixture", "partial", "Live tip unavailable", map[string]any{"ready": 4}); err != nil {
		t.Fatal(err)
	}
	first, err := ReadObservation(ctx, db, "pipeline")
	if err != nil || first.LastSuccessAt == nil || first.Status != "partial" {
		t.Fatal("successful partial freshness", first, err)
	}
	if err = saveObservation(ctx, db, "pipeline", "fixture", "unavailable", "Upstream failed", nil); err != nil {
		t.Fatal(err)
	}
	failed, err := ReadObservation(ctx, db, "pipeline")
	if err != nil || failed.LastSuccessAt == nil || !failed.LastSuccessAt.Equal(*first.LastSuccessAt) || failed.Status != "partial" || !failed.SampledAt.Equal(first.SampledAt) || string(failed.Data) != string(first.Data) {
		t.Fatal("failed source erased last-good", first, failed, err)
	}
	exec(`UPDATE console_observe.snapshots SET sampled_at=now()-interval '3 minutes' WHERE section='pipeline'`)
	stale, err := ReadObservation(ctx, db, "pipeline")
	if err != nil || stale.Status != "stale" {
		t.Fatal("stale source not marked", stale, err)
	}
	if _, err = ReadObservation(ctx, db, "arbitrary"); err != ErrInvalidObservationRequest {
		t.Fatal("invalid section accepted", err)
	}
	// Safe details never expose collection body fields and use stable keyset pages.
	for i := 0; i < 102; i++ {
		exec(`INSERT INTO collections(chain,policy_id,body)VALUES('cardano',$1,'{"secret":"SHOULD_NOT_LEAK"}')`, fmt.Sprintf("%056x", i))
	}
	firstPage, err := ReadDetail(ctx, db, "policies", "", "", 100)
	if err != nil || len(firstPage.Items) != 100 || firstPage.NextCursor == nil {
		t.Fatal("first detail page", len(firstPage.Items), err)
	}
	secondPage, err := ReadDetail(ctx, db, "policies", *firstPage.NextCursor, "", 100)
	if err != nil || len(secondPage.Items) != 2 || secondPage.NextCursor != nil {
		t.Fatal("second detail page", len(secondPage.Items), err)
	}
	raw, _ := json.Marshal(firstPage)
	if strings.Contains(string(raw), "SHOULD_NOT_LEAK") || strings.Contains(string(raw), "body") {
		t.Fatal("raw collection body leaked")
	}
	for _, args := range []struct {
		kind, cursor string
		limit        int
	}{{"indexer_jobs", "", 10}, {"policies", "not!!base64", 10}, {"policies", "", 101}} {
		if _, err = ReadDetail(ctx, db, args.kind, args.cursor, "", args.limit); err != ErrInvalidObservationRequest {
			t.Fatal("unbounded detail accepted", args, err)
		}
	}
	// Workload drill-down uses cached samples and exact namespace ownership.
	kubeData := KubernetesData{Workloads: []Workload{{Namespace: "cardano", Kind: "Deployment", Name: "chain-indexer", Pods: 1}, {Namespace: "public", Kind: "Deployment", Name: "chain-indexer", Pods: 1}}, Pods: []Pod{{Namespace: "cardano", Name: "chain-1", OwnerKind: "Deployment", OwnerName: "chain-indexer", Containers: []Container{{Name: "main", Image: "digest", Reason: "CrashLoopBackOff", Restarts: 4}}}, {Namespace: "public", Name: "other", OwnerKind: "Deployment", OwnerName: "chain-indexer"}}}
	if err = saveObservation(ctx, db, "kubernetes", "fixture", "ok", "", kubeData); err != nil {
		t.Fatal(err)
	}
	workload, err := ReadDetail(ctx, db, "workloads", "", "cardano/Deployment/chain-indexer", 10)
	if err != nil || len(workload.Items) != 1 {
		t.Fatal("workload detail missing", workload, err)
	}
	pods, ok := workload.Items[0]["pods"].([]Pod)
	if !ok || len(pods) != 1 || pods[0].Name != "chain-1" || pods[0].Containers[0].Restarts != 4 {
		t.Fatal("workload crossed namespace or dropped diagnostics", workload)
	}
	// Range queries reduce seven days of minute samples to <=720 real points.
	exec(`INSERT INTO console_observe.history(section,sampled_at,data)SELECT 'pipeline',date_trunc('minute',now())-g*interval '1 minute',jsonb_build_object('tipSlot',10080-g) FROM generate_series(0,10079)g`)
	trend, err := ReadHistory(ctx, db, "7d", "pipeline")
	if err != nil || len(trend.Points) == 0 || len(trend.Points) > 720 {
		t.Fatal("unbounded history", len(trend.Points), err)
	}
	if time.Since(trend.Points[len(trend.Points)-1].SampledAt) > 2*time.Minute {
		t.Fatal("latest history sample dropped")
	}
	if _, err = ReadHistory(ctx, db, "100y", "pipeline"); err != ErrInvalidObservationRequest {
		t.Fatal("unbounded history range accepted")
	}
	// A failed source with preserved data must not create a misleading new point.
	exec(`DELETE FROM console_observe.history;DELETE FROM console_observe.snapshots WHERE section<>'pipeline';UPDATE console_observe.snapshots SET sampled_at=now(),last_success_at=now()-interval '10 minutes' WHERE section='pipeline'`)
	if err = aggregateHistory(ctx, db); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = db.Pool.QueryRow(ctx, `SELECT count(*) FROM console_observe.history`).Scan(&count); err != nil || count != 0 {
		t.Fatal("stale payload turned into fresh history", count, err)
	}
}
func TestCollectorRoleGrantReconciliation(t *testing.T) {
	db := adminIntegrationDB(t)
	ctx := context.Background()
	// Recreate the optional role after migrations to cover late provisioning.
	if _, err := db.Pool.Exec(ctx, `DROP OWNED BY aggro_console_collector;DROP ROLE aggro_console_collector;CREATE ROLE aggro_console_collector NOSUPERUSER NOCREATEDB NOCREATEROLE;SELECT console_observe.reconcile_grants()`); err != nil {
		t.Fatal(err)
	}
	conn, err := db.Pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if _, err = conn.Exec(ctx, `SET ROLE aggro_console_collector`); err != nil {
		t.Fatal(err)
	}
	defer conn.Exec(ctx, `RESET ROLE`)
	for _, query := range []string{`SELECT * FROM console_observe.queue_summary`, `SELECT * FROM console_observe.database_summary`, `SELECT * FROM console_observe.policies`} {
		if _, err = conn.Exec(ctx, query); err != nil {
			t.Fatal("safe observation denied", err)
		}
	}
	for _, query := range []string{`SELECT * FROM public.indexer_jobs`, `UPDATE public.collections SET title='forged'`, `SELECT console_observe.reconcile_grants()`} {
		if _, err = conn.Exec(ctx, query); err == nil {
			t.Fatal("collector privilege escalation", query)
		}
	}
	if _, err = conn.Exec(ctx, `INSERT INTO console_observe.snapshots(section,source,status,sampled_at,interval_seconds,data)VALUES('pipeline','fixture','ok',now(),15,'{}')`); err != nil {
		t.Fatal("collector cannot persist observations", err)
	}
}

func TestCollectorUnresolvedFailureUnionAndEntityPaging(t *testing.T) {
	db := adminIntegrationDB(t)
	ctx := context.Background()
	policy := strings.Repeat("a", 56)
	unit := policy + "01"
	address := "addr1" + strings.Repeat("q", 60)
	seedQueue := func(queue string, parked, resolved bool, recovery int) string {
		t.Helper()
		payload, err := json.Marshal(map[string]any{"policy": policy, "unit": unit, "address": address, "credential": "DO_NOT_LEAK", "metadata": map[string]string{"secret": "DO_NOT_LEAK"}})
		if err != nil {
			t.Fatal(err)
		}
		var id string
		err = db.Pool.QueryRow(ctx, `WITH job AS(INSERT INTO indexer_jobs(queue,payload,attempts,max_attempts,recovery_attempt,finished_at,last_error)VALUES($1,$2,6,6,$3,now(),'DO_NOT_LEAK')RETURNING id)
 INSERT INTO queue_failures(job_id,queue,payload,parked_at,resolved_at)SELECT id,$1,$2,CASE WHEN $4 THEN now() END,CASE WHEN $5 THEN now() END FROM job RETURNING job_id::text`, queue, payload, recovery, parked, resolved).Scan(&id)
		if err != nil {
			t.Fatal(err)
		}
		return "queue:" + id
	}
	retryKey := seedQueue("chain-indexer-policy", false, false, 0)
	parkedKey := seedQueue("market-indexer-item", true, false, 3)
	resolvedKey := seedQueue("chain-indexer-policy", false, true, 0)
	page, err := ReadDetail(ctx, db, "failures", "", "", 100)
	if err != nil || len(page.Items) != 2 {
		t.Fatal("queue-only failures omitted", page, err)
	}
	for _, item := range page.Items {
		if item["source"] != "queue" || item["key"] == resolvedKey || item["resolved_at"] != nil {
			t.Fatal("resolved or misattributed queue failure", item)
		}
	}
	var unresolved, retryable, parked, syncCount, queueCount int
	err = db.Pool.QueryRow(ctx, `SELECT sum(unresolved),sum(retryable),sum(parked),sum("syncFailures"),sum("queueFailures") FROM console_observe.failure_summary`).Scan(&unresolved, &retryable, &parked, &syncCount, &queueCount)
	if err != nil || unresolved != 2 || retryable != 1 || parked != 1 || syncCount != 0 || queueCount != 2 {
		t.Fatal("queue-only summary missing", unresolved, retryable, parked, syncCount, queueCount, err)
	}
	_, err = db.Pool.Exec(ctx, `INSERT INTO index_sync_failures(id,chain,pipeline,entity_type,entity_key,reason,retryable,attempts,first_failed_at,last_failed_at,resolved_at,policy_id,body)VALUES
 ('unresolved','cardano','chain','asset',$1,'DO_NOT_LEAK',true,2,10,20,NULL,$2,'{"secret":"DO_NOT_LEAK"}'),
 ('resolved','cardano','chain','asset',$1,'DO_NOT_LEAK',true,2,10,20,30,$2,'{"secret":"DO_NOT_LEAK"}')`, unit, policy)
	if err != nil {
		t.Fatal(err)
	}
	// Paging uses prefixed identities and cannot confuse a UUID with a sync ID.
	keys := []string{}
	cursor := ""
	for {
		page, err = ReadDetail(ctx, db, "failures", cursor, "", 1)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Items) != 1 {
			t.Fatal("unexpected page length", page)
		}
		key, _ := page.Items[0]["key"].(string)
		if len(keys) > 0 && key <= keys[len(keys)-1] {
			t.Fatal("unstable keyset order", keys, key)
		}
		keys = append(keys, key)
		if page.NextCursor == nil {
			break
		}
		cursor = *page.NextCursor
		if len(keys) > 3 {
			t.Fatal("pagination repeated a row")
		}
	}
	if len(keys) != 3 || keys[2] != "sync:unresolved" {
		t.Fatal("resolved sync rows leaked or unresolved rows missing", keys)
	}
	for _, entity := range []string{policy, unit, address, retryKey, parkedKey, "chain-indexer-policy"} {
		page, err = ReadDetail(ctx, db, "failures", "", entity, 100)
		if err != nil || len(page.Items) == 0 {
			t.Fatal("failure entity drilldown missing", entity, page, err)
		}
		for _, item := range page.Items {
			if item["entity_key"] != entity && item["policy_id"] != entity && item["venue_address"] != entity && item["key"] != entity && item["queue"] != entity {
				t.Fatal("unrelated entity failure returned", entity, item)
			}
		}
		raw, _ := json.Marshal(page)
		for _, unsafe := range []string{"DO_NOT_LEAK", "payload", "last_error", "credential"} {
			if strings.Contains(string(raw), unsafe) {
				t.Fatal("unsafe failure detail exposed", unsafe, string(raw))
			}
		}
	}
	page, err = ReadDetail(ctx, db, "failures", "", resolvedKey, 100)
	if err != nil || len(page.Items) != 0 {
		t.Fatal("resolved failure exposed by exact key", page, err)
	}
	err = db.Pool.QueryRow(ctx, `SELECT sum(unresolved),sum("syncFailures"),sum("queueFailures") FROM console_observe.failure_summary`).Scan(&unresolved, &syncCount, &queueCount)
	if err != nil || unresolved != 3 || syncCount != 1 || queueCount != 2 {
		t.Fatal("union summary does not match details", unresolved, syncCount, queueCount, err)
	}
}

func TestCollectorHistoryCoverageReportsObservedBounds(t *testing.T) {
	db := adminIntegrationDB(t)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Minute)
	oldest, newest := now.Add(-6*24*time.Hour), now.Add(-time.Minute)
	for _, at := range []time.Time{oldest, newest, now.Add(-8 * 24 * time.Hour), now.Add(2 * time.Hour)} {
		if _, err := db.Pool.Exec(ctx, `INSERT INTO console_observe.history(section,sampled_at,data)VALUES('pipeline',$1,'{}')`, at); err != nil {
			t.Fatal(err)
		}
	}
	all, err := ReadHistoryCoverage(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	actual := coverageFor(all, "pipeline")
	if actual.Status != "available" || actual.Points != 2 || actual.OldestAt == nil || !actual.OldestAt.Equal(oldest) || actual.NewestAt == nil || !actual.NewestAt.Equal(newest) || actual.RetentionSeconds != 604800 || actual.CadenceSeconds != 60 {
		t.Fatal("coverage included expired/future points or assumed retention", actual)
	}
	empty := coverageFor(all, "database")
	if empty.Status != "available" || empty.Points != 0 || empty.OldestAt != nil || empty.NewestAt != nil {
		t.Fatal("empty valid source must be known, with no observed history", empty)
	}
	for _, fallback := range []HistoryCoverage{coverageFor(all, "unknown"), coverageFor(nil, "pipeline")} {
		if fallback.Status != "unavailable" || fallback.Points != 0 || fallback.OldestAt != nil || fallback.NewestAt != nil || fallback.RetentionSeconds != 604800 || fallback.CadenceSeconds != 60 {
			t.Fatal("missing coverage falsely presented as available", fallback)
		}
	}
}
