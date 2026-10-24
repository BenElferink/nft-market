package queue

import (
	"context"
	"github.com/benelferink/nft-market/backend/internal/store"
	"strings"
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
 ('chain-main','{"kind":"scan-output","match":{"large":"detail"},"metadata":{"detail":true}}',now()-interval '15 days'),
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
	if err != nil || windows != 6 || jobs != 4 || failures != 1 || receipts != 6 || tombstones != 1 {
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
 INSERT INTO indexer_jobs(queue,payload,finished_at) SELECT 'chain-main','{"kind":"scan-output","match":{"detail":true}}',now()-interval '15 days' FROM generate_series(1,1200);
 `)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []int{500, 1000, 1200} {
		if err = q.PruneHistory(ctx, "chain-main"); err != nil {
			t.Fatal(err)
		}
		var jobs, receipts, windows, trimmed int
		if err = db.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM indexer_jobs),(SELECT count(*) FROM window_completions),(SELECT count(*) FROM work_windows),(SELECT count(*) FROM indexer_jobs WHERE detail_pruned_at IS NOT NULL AND NOT(payload ? 'match') AND payload->>'kind'='scan-output')`).Scan(&jobs, &receipts, &windows, &trimmed); err != nil {
			t.Fatal(err)
		}
		if jobs != 1200 || receipts != 1200 || windows != 1 || trimmed != expected {
			t.Fatalf("retention receipts/bounds: jobs=%d receipts=%d windows=%d trimmed=%d want=%d", jobs, receipts, windows, trimmed, expected)
		}
	}
}

func TestHistoryRetentionKeepsDormantProjectionAndSignedReceiptEvidence(t *testing.T) {
	db := integrationDB(t)
	q := Queue{DB: db}
	ctx := context.Background()
	hash := strings.Repeat("a", 64)
	ref := strings.Repeat("b", 64) + "#0"
	payload := store.Document{"kind": "scan-output", "match": store.Document{"transaction_id": strings.Repeat("b", 64), "output_index": 0, "datum_hash": hash, "value": store.Document{"large": "detail"}}, "metadata": store.Document{"large": "detail"}}
	for _, key := range []string{"ordinary", "projection", "signed", "dormant"} {
		p := store.Document{}
		for k, v := range payload {
			p[k] = v
		}
		if key == "signed" {
			p["kind"] = "sync-market-policy"
		}
		idKey := key
		if key == "dormant" {
			idKey = "market-datum:" + ref
		}
		if _, err := db.Pool.Exec(ctx, `INSERT INTO indexer_jobs(queue,payload,idempotency_key,claim_token,finished_at,waiting_datum_outref,waiting_datum_hash) VALUES('market-indexer-item',$1,$2,7,now()-interval '15 days',CASE WHEN $3 THEN $4 ELSE NULL END,CASE WHEN $3 THEN $5 ELSE NULL END)`, store.JSON(p), idKey, key == "dormant", ref, hash); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO index_sync_failures(id,chain,pipeline,entity_type,entity_key,reason,retryable,attempts,first_failed_at,last_failed_at,body) VALUES('projection','cardano','market','asset','other-identity','missing-evidence',true,1,1,1,'{}'); INSERT INTO signed_write_receipts(id,created_at) VALUES('signed-resync',1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO accepted_unavailable_datums(outref,datum_hash,address,cohort,evidence) VALUES($1,$2,'fixture-address','cohort','local evidence')`, ref, hash); err != nil {
		t.Fatal(err)
	}
	if err := q.PruneHistory(ctx, "market-indexer-item"); err != nil {
		t.Fatal(err)
	}
	var ordinary bool
	var protected, receipts int
	if err := db.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM indexer_jobs WHERE idempotency_key='ordinary' AND claim_token=7 AND detail_pruned_at IS NOT NULL AND NOT(payload ? 'match') AND payload->'evidenceReceipt'->>'outref'=$1),(SELECT count(*) FROM indexer_jobs WHERE idempotency_key<>'ordinary' AND payload ? 'match' AND detail_pruned_at IS NULL),(SELECT count(*) FROM signed_write_receipts)`, ref).Scan(&ordinary, &protected, &receipts); err != nil || !ordinary || protected != 3 || receipts != 1 {
		t.Fatal(ordinary, protected, receipts, err)
	}
}
