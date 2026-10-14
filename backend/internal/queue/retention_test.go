package queue

import (
	"context"
	"testing"
)

func TestHistoryRetentionPreservesActiveAndUnresolvedWork(t *testing.T) {
	db := integrationDB(t)
	q := Queue{DB: db}
	ctx := context.Background()
	_, err := db.Pool.Exec(ctx, `
 INSERT INTO work_windows(id,pipeline,entity_key,start_slot,end_slot,pending,body,completed_at) VALUES
 ('old','chain','policy',1,10,0,'{}',now()-interval '15 days'),
 ('active','chain','policy',1,10,1,'{}',now()-interval '15 days'),
 ('recent','chain','policy',1,10,0,'{}',now()),
 ('blocked','chain','policy',1,10,0,'{}',now()-interval '15 days'),
 ('parked','chain','policy',1,10,0,'{}',now()-interval '15 days'),
 ('market','market','address',1,10,0,'{}',now()-interval '15 days');
 INSERT INTO window_completions(window_id,item_key) SELECT id,'receipt' FROM work_windows;
 INSERT INTO indexer_jobs(queue,payload,finished_at) VALUES
 ('chain-main','{}',now()-interval '15 days'),
 ('chain-main','{}',now()),
 ('chain-main','{"window":"blocked"}',NULL),
 ('chain-main','{"window":"parked"}',now()-interval '15 days');
 INSERT INTO queue_failures(job_id,queue,payload,parked_at) SELECT id,queue,payload,now() FROM indexer_jobs WHERE payload->>'window'='parked';
 INSERT INTO spent_market_outputs(outref,spend_tx,spent_slot) VALUES('spent','tx',100);
 `)
	if err != nil {
		t.Fatal(err)
	}
	if err = q.PruneHistory(ctx, "chain-main"); err != nil {
		t.Fatal(err)
	}
	var windows, jobs, failures, receipts, tombstones int
	err = db.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM work_windows),(SELECT count(*) FROM indexer_jobs),(SELECT count(*) FROM queue_failures),(SELECT count(*) FROM window_completions),(SELECT count(*) FROM spent_market_outputs)`).Scan(&windows, &jobs, &failures, &receipts, &tombstones)
	if err != nil || windows != 5 || jobs != 3 || failures != 1 || receipts != 5 || tombstones != 1 {
		t.Fatalf("retention lost protected state: windows=%d jobs=%d failures=%d receipts=%d tombstones=%d err=%v", windows, jobs, failures, receipts, tombstones, err)
	}
}
func TestHistoryRetentionBoundsEachPassAndCompletesIncrementally(t *testing.T) {
	db := integrationDB(t)
	q := Queue{DB: db}
	ctx := context.Background()
	_, err := db.Pool.Exec(ctx, `
 INSERT INTO work_windows(id,pipeline,entity_key,start_slot,end_slot,pending,body,completed_at) VALUES('large','chain','policy',1,10,0,'{}',now()-interval '15 days');
 INSERT INTO window_completions(window_id,item_key) SELECT 'large',n::text FROM generate_series(1,1200) n;
 INSERT INTO indexer_jobs(queue,payload,finished_at) SELECT 'chain-main','{}',now()-interval '15 days' FROM generate_series(1,1200);
 `)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []int{700, 200, 0} {
		if err = q.PruneHistory(ctx, "chain-main"); err != nil {
			t.Fatal(err)
		}
		var jobs, receipts, windows int
		if err = db.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM indexer_jobs),(SELECT count(*) FROM window_completions),(SELECT count(*) FROM work_windows)`).Scan(&jobs, &receipts, &windows); err != nil {
			t.Fatal(err)
		}
		wantWindows := 1
		if expected == 0 {
			wantWindows = 0
		}
		if jobs != expected || receipts != expected || windows != wantWindows {
			t.Fatalf("unbounded or incomplete retention: jobs=%d receipts=%d windows=%d want=%d", jobs, receipts, windows, expected)
		}
	}
}
