package admin

import (
	"context"
	"fmt"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/blake2b"
	"strings"
	"testing"
)

// Disposition belongs to a reviewed output/hash pair. Sharing its hash must not
// hide a new failure, and pending evidence must never be displayed as recovered.
func TestDormantDatumObservability(t *testing.T) {
	db := adminIntegrationDB(t)
	ctx := context.Background()
	hash := fmt.Sprintf("%x", blake2b.Sum256([]byte{0x80}))
	ref := strings.Repeat("1", 64) + "#0"
	newRef := strings.Repeat("2", 64) + "#0"
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO accepted_unavailable_datums(outref,datum_hash,address,cohort,evidence) VALUES($1,$2,'fixture-address','reviewed','SECRET archive evidence')`, ref, hash)
	var job string
	if err := db.Pool.QueryRow(ctx, `INSERT INTO indexer_jobs(queue,payload,idempotency_key,waiting_datum_hash,attempts,max_attempts) VALUES('market-indexer-item',jsonb_build_object('kind','scan-output','match',jsonb_build_object('datum_hash',$2::text)),'market-datum:'||$1,$2,6,6) RETURNING id::text`, ref, hash).Scan(&job); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO datum_lookup_state(hash,misses,next_remote_at,failure_kind) VALUES($1,4,now()+interval '1 hour','outage')`, hash)
	check := func(wantState string, wantOutage int, wantWaiting int) {
		t.Helper()
		n, err := ReadPipelineDetail(ctx, db, pipelineID(pipelineIdentity{Kind: "job", Key: job}))
		if err != nil || n.State != "dormant" || n.Details["acceptedUnavailable"] != true {
			t.Fatalf("recorded job lost dormant evidence: %+v %v", n, err)
		}
		n, err = ReadPipelineDetail(ctx, db, pipelineID(pipelineIdentity{Kind: "datum", Key: hash}))
		if err != nil || n.State != wantState {
			t.Fatalf("hash gate state: %+v %v", n, err)
		}
		var accepted, dormant, outage, waiting int
		if err = db.Pool.QueryRow(ctx, `SELECT (metrics->>'acceptedUnavailable')::int,(metrics->>'dormantJobs')::int,(metrics->>'outage')::int,(metrics->>'waitingJobs')::int FROM console_observe.pipeline_stage_summary WHERE stage='datum'`).Scan(&accepted, &dormant, &outage, &waiting); err != nil || accepted != 1 || dormant != 1 || outage != wantOutage || waiting != wantWaiting {
			t.Fatalf("datum summary accepted=%d dormant=%d outage=%d waiting=%d err=%v", accepted, dormant, outage, waiting, err)
		}
	}
	check("dormant", 0, 0)
	var ready, exhausted, dormant int
	if err := db.Pool.QueryRow(ctx, `SELECT ready,exhausted,dormant FROM console_observe.queue_summary WHERE queue='market-indexer-item'`).Scan(&ready, &exhausted, &dormant); err != nil || ready != 0 || exhausted != 0 || dormant != 1 {
		t.Fatalf("dormant counted runnable/exhausted: %d %d %d %v", ready, exhausted, dormant, err)
	}
	page, err := ReadPipelineChildren(ctx, db, pipelineID(pipelineIdentity{Kind: "unlinked", Key: "market"}), "", "dormant", 10)
	if err != nil || len(page.Items) != 1 || page.Items[0].State != "dormant" {
		t.Fatalf("dormant state paging: %+v %v", page, err)
	}
	var newJob string
	if err = db.Pool.QueryRow(ctx, `INSERT INTO indexer_jobs(queue,payload,idempotency_key,waiting_datum_hash,waiting_datum_outref) VALUES('market-indexer-item',jsonb_build_object('kind','scan-output'),'market-datum:'||$1,$2,$1) RETURNING id::text`, newRef, hash).Scan(&newJob); err != nil {
		t.Fatal(err)
	}
	check("outage", 1, 1)
	n, err := ReadPipelineDetail(ctx, db, pipelineID(pipelineIdentity{Kind: "job", Key: newJob}))
	if err != nil || n.State != "ready" {
		t.Fatalf("new same-hash output hidden: %+v %v", n, err)
	}
	exec(`UPDATE indexer_jobs SET finished_at=now() WHERE id=$1::uuid`, newJob)
	check("dormant", 0, 0)
	// A new retained sync failure can exist before its queue job is recreated.
	exec(`INSERT INTO index_sync_failures(id,chain,pipeline,entity_type,entity_key,reason,retryable,attempts,first_failed_at,last_failed_at,body) VALUES('new-hash-failure','cardano','market','market_datum',$1,'datum_missing',true,1,1,1,jsonb_build_object('datumHash',$2::text))`, newRef, hash)
	check("outage", 1, 0)
	exec(`UPDATE index_sync_failures SET resolved_at=1 WHERE id='new-hash-failure'`)
	check("dormant", 0, 0)
	// Preserve an accepted sync receipt as an unavailable gap.
	exec(`INSERT INTO index_sync_failures(id,chain,pipeline,entity_type,entity_key,reason,retryable,attempts,first_failed_at,last_failed_at,body) VALUES('accepted-hash-failure','cardano','market','market_datum',$1,'datum_missing',true,1,1,1,jsonb_build_object('datumHash',$2::text))`, ref, hash)
	var syncReason string
	var syncRetryable bool
	if err = db.Pool.QueryRow(ctx, `SELECT reason,retryable FROM console_observe.failures WHERE key='sync:accepted-hash-failure'`).Scan(&syncReason, &syncRetryable); err != nil || syncReason != "datum_accepted_unavailable" || syncRetryable {
		t.Fatal("accepted sync receipt counted as operational failure", syncReason, syncRetryable, err)
	}
	// Keep accepted receipts visible, without calling them operational retries.
	exec(`UPDATE indexer_jobs SET finished_at=now() WHERE id=$1::uuid`, job)
	exec(`INSERT INTO queue_failures(job_id,queue,payload) SELECT id,queue,payload FROM indexer_jobs WHERE id=$1::uuid`, job)
	var reason string
	var retryable bool
	if err = db.Pool.QueryRow(ctx, `SELECT reason,retryable FROM console_observe.failures WHERE key='queue:'||$1`, job).Scan(&reason, &retryable); err != nil || reason != "datum_accepted_unavailable" || retryable {
		t.Fatal("accepted receipt lost distinct disposition", reason, retryable, err)
	}
	// Owner-rights projections must work through the read-only role, while neither
	// private evidence nor the underlying mutable table is granted to it.
	var acceptedOID uint32
	if err = db.Pool.QueryRow(ctx, `SELECT 'operations.accepted_unavailable_datums'::regclass::oid`).Scan(&acceptedOID); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SET LOCAL ROLE aggro_render_console`); err != nil {
		t.Fatal(err)
	}
	var raw string
	if err = tx.QueryRow(ctx, `SELECT row_to_json(v)::text FROM console_observe.pipeline_nodes v WHERE kind='job' AND key=$1`, job).Scan(&raw); err != nil || strings.Contains(raw, "SECRET") || !strings.Contains(raw, "dormant") {
		t.Fatal("safe console role projection", raw, err)
	}
	var baseAccess bool
	if err = tx.QueryRow(ctx, `SELECT has_table_privilege(current_user,$1::oid,'SELECT')`, acceptedOID).Scan(&baseAccess); err != nil || baseAccess {
		t.Fatal("console granted business-table access", baseAccess, err)
	}
	if _, err = tx.Exec(ctx, `SELECT count(*) FROM console_observe.pipeline_accepted_datums`); err != nil {
		t.Fatal("safe accepted projection unavailable", err)
	}
	if err = tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO chain_history_datums(hash,cbor) VALUES($1,'80')`, hash)
	n, err = ReadPipelineDetail(ctx, db, pipelineID(pipelineIdentity{Kind: "job", Key: job}))
	if err != nil || n.State != "retryable" || n.Details["acceptedUnavailable"] != false {
		t.Fatalf("verified bytes did not lift dormant observation: %+v %v", n, err)
	}
	var accepted int
	if err = db.Pool.QueryRow(ctx, `SELECT (metrics->>'acceptedUnavailable')::int FROM console_observe.pipeline_stage_summary WHERE stage='datum'`).Scan(&accepted); err != nil || accepted != 0 {
		t.Fatal("verified cache still counted unavailable", accepted, err)
	}
}

// Summary collection must remain bounded by the accepted cohort and active work,
// even with unrelated completed history. Match the actual reviewed output count.
func TestDormantDatumSummaryAtCohortScale(t *testing.T) {
	db := adminIntegrationDB(t)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `INSERT INTO accepted_unavailable_datums(outref,datum_hash,address,cohort,evidence)
 SELECT lpad(to_hex(g),64,'0')||'#0',lpad(to_hex(g+10000),64,'0'),'fixture','scale','reviewed' FROM generate_series(1,3266)g;
 INSERT INTO indexer_jobs(queue,payload,idempotency_key,waiting_datum_hash)
 SELECT 'market-indexer-item',jsonb_build_object('kind','scan-output','match',jsonb_build_object('datum_hash',datum_hash)),'market-datum:'||outref,datum_hash FROM accepted_unavailable_datums;
 INSERT INTO datum_lookup_state(hash,misses,failure_kind) SELECT datum_hash,1,'outage' FROM accepted_unavailable_datums;
 INSERT INTO indexer_jobs(queue,payload,finished_at) SELECT 'market-indexer-item','{"kind":"scan-output"}',now() FROM generate_series(1,100000);
 ANALYZE accepted_unavailable_datums; ANALYZE indexer_jobs; ANALYZE datum_lookup_state;`); err != nil {
		t.Fatal(err)
	}
	var summary map[string]map[string]*float64
	err := readOnly(ctx, db, func(tx pgx.Tx) error { var err error; summary, err = readPipelineSummary(ctx, tx); return err })
	if err != nil {
		t.Fatal("cohort summary exceeded bounded read", err)
	}
	for key, want := range map[string]float64{"acceptedUnavailable": 3266, "dormantJobs": 3266, "waitingJobs": 0, "outage": 0} {
		if got := summary["datum"][key]; got == nil || *got != want {
			t.Fatalf("cohort %s=%v want %v", key, got, want)
		}
	}
	page, err := ReadPipelineChildren(ctx, db, "stage:datum", "", "dormant", 100)
	if err != nil || len(page.Items) != 100 || page.NextCursor == nil {
		t.Fatalf("cohort datum paging: returned=%d cursor=%v err=%v", len(page.Items), page.NextCursor, err)
	}
}
