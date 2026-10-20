package admin

import (
	"context"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/migrations"
)

// Compare the optimization with the original projection in the same statement
// snapshot, including queue state precedence and synthetic missing datum gates.
func TestPipelineSummaryPreservesOriginalMetrics(t *testing.T) {
	db := adminIntegrationDB(t)
	ctx := context.Background()
	source, err := migrations.Files.ReadFile("016_console_pipeline.sql")
	if err != nil {
		t.Fatal(err)
	}
	_, original, ok := strings.Cut(string(source), "CREATE VIEW console_observe.pipeline_stage_summary AS")
	if !ok {
		t.Fatal("original summary projection missing")
	}
	original, _, ok = strings.Cut(original, ";")
	if !ok {
		t.Fatal("original summary terminator missing")
	}
	compare := func(label string) {
		t.Helper()
		var differences int
		err := db.Pool.QueryRow(ctx, `WITH before AS (`+original+`),after AS(SELECT stage,metrics - ARRAY['dormant','acceptedUnavailable','dormantJobs'] FROM console_observe.pipeline_stage_summary) SELECT count(*) FROM ((SELECT * FROM before EXCEPT ALL SELECT * FROM after) UNION ALL (SELECT * FROM after EXCEPT ALL SELECT * FROM before)) differences`).Scan(&differences)
		if err != nil || differences != 0 {
			t.Fatalf("%s summary mismatch: rows=%d error=%v", label, differences, err)
		}
	}
	compare("empty")
	seedPipelineFixture(t, db)
	// Cross queue/kind combinations prevent an optimization from assuming that a
	// work kind only occurs in its usual queue. Include an excluded queue too.
	_, err = db.Pool.Exec(ctx, `INSERT INTO indexer_jobs(queue,payload,attempts,max_attempts,recovery_attempt,run_at,locked_until,finished_at,waiting_datum_hash)
 SELECT queue,jsonb_build_object('kind',kind),CASE WHEN state IN ('leased','exhausted') THEN 6 ELSE 0 END,6,CASE WHEN state='parked' THEN 3 ELSE 0 END,
 CASE WHEN state='delayed' THEN now()+interval '1 hour' ELSE now() END,
 CASE WHEN state='leased' THEN now()+interval '1 hour' END,
 CASE WHEN state IN ('complete','retryable','parked','resolved') THEN now() END,repeat('f',64)
 FROM unnest(ARRAY['chain-indexer-discover','chain-indexer-policy','chain-indexer-asset','market-indexer','market-indexer-item','excluded'])q(queue)
 CROSS JOIN unnest(ARRAY['chain-discover','chain-metadata-repair','sync-asset'])k(kind)
 CROSS JOIN unnest(ARRAY['ready','leased','delayed','exhausted','complete','retryable','parked','resolved'])s(state);
 INSERT INTO queue_failures(job_id,queue,payload,resolved_at,parked_at)
 SELECT id,queue,payload,CASE WHEN recovery_attempt=0 AND payload->>'kind'='sync-asset' THEN now() END,CASE WHEN recovery_attempt=3 THEN now() END
 FROM indexer_jobs WHERE finished_at IS NOT NULL ON CONFLICT(job_id) DO NOTHING;
 INSERT INTO datum_lookup_state(hash,misses,next_remote_at,lease_until,failure_kind)
 VALUES(repeat('1',64),0,now()+interval '1 hour',now()+interval '1 hour','outage'),
 (repeat('2',64),0,now()+interval '1 hour',NULL,'outage'),
 (repeat('3',64),0,now()+interval '1 hour',NULL,'missing'),
 (repeat('4',64),0,now()-interval '1 hour',NULL,NULL);`)
	if err != nil {
		t.Fatal(err)
	}
	compare("all states and queue boundaries")
	var waiting float64
	if err = db.Pool.QueryRow(ctx, `SELECT (metrics->>'waitingJobs')::double precision FROM console_observe.pipeline_stage_summary WHERE stage='datum'`).Scan(&waiting); err != nil || waiting != 46 {
		t.Fatalf("waiting work must include exhausted jobs with live leases: waiting=%v error=%v", waiting, err)
	}
}
