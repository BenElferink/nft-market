package indexer

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

func TestHistoryMarketFailureHandoffIsBoundedAndUsesLocalSpendEvidence(t *testing.T) {
	e := integrationEngine(t)
	e.Provider.Config.HistorySource = "ogmios"
	e.Provider.Config.OgmiosURL = "https://ogmios.fixture"
	ctx := context.Background()
	address := historyAddress(t, "1")
	e.Venues = []Venue{{"jpg-v3", address}}
	hash, spend := strings.Repeat("b", 64), strings.Repeat("c", 64)
	create := historyRawTx(hash, []any{}, []any{historyRawOutput(address, "2000000", "", "", "00")}, nil)
	persistHistoryFixture(t, e, Block{Slot: 100, Transactions: []store.Document{create}})
	consumed := historyRawTx(spend, []any{store.Document{"transaction": store.Document{"id": hash}, "index": 0}}, []any{historyRawOutput(historyAddress(t, "2"), "1000000", "", "", "")}, nil)
	persistHistoryFixture(t, e, Block{Slot: 200, Transactions: []store.Document{consumed}})
	seedHistoryCursor(t, e, 5000)
	// Retained old payload deliberately lacks the later consumption proof.
	old := provider.Match{TxHash: hash, Address: address, Datum: "00", Created: &provider.Point{Slot: 100}}
	for i := 0; i < 21; i++ {
		kind := "scan-output"
		if i%2 == 1 {
			kind = "spend-tx"
		}
		w := Work{Kind: kind, Venue: "jpg-v3", Address: address, Match: &old, TxHash: spend}
		id := fmt.Sprintf("%08x-1111-4111-8111-111111111111", i+1)
		if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO indexer_jobs(id,queue,payload,created_at,finished_at,last_error,recovery_attempt) VALUES($1,'market-indexer-item',$2::jsonb,now()-interval '1 hour',now(),'datum unavailable',3)`, id, store.JSON(w)); err != nil {
			t.Fatal(err)
		}
	}
	// Seed failures only for the exhausted market cohort, not independent
	// metadata work durably scheduled by the retained datum above.
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO queue_failures(job_id,queue,payload,parked_at) SELECT id,queue,payload,now() FROM indexer_jobs WHERE queue='market-indexer-item' AND finished_at IS NOT NULL`); err != nil {
		t.Fatal(err)
	}
	for _, want := range []int{20, 21, 21} {
		if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error { return e.retryHistoryFailures(ctx, tx, "market") }); err != nil {
			t.Fatal(err)
		}
		var count int
		if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM indexer_jobs WHERE payload->>'source'='ogmios'`).Scan(&count); err != nil || count != want {
			t.Fatal(count, err)
		}
	}
	e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(r *http.Request) (*http.Response, error) {
		t.Fatalf("recovery queried a current provider: %s", r.URL)
		return nil, nil
	}), 5000)}
	seenKinds := map[string]bool{}
	for i := 0; i < 21; i++ {
		j, err := e.Queue.Claim(ctx, "market-indexer-item")
		if err != nil || j == nil {
			t.Fatal(j, err)
		}
		var work Work
		if err = json.Unmarshal(j.Payload, &work); err != nil {
			t.Fatal(err)
		}
		seenKinds[work.Kind] = true
		if work.Source != "ogmios" || work.Match == nil || work.Match.Spent == nil || work.Match.Spent.TxHash != spend || work.Match.Spent.Slot != 200 {
			t.Fatal(work)
		}
		if err = e.Process(ctx, j); err != nil {
			t.Fatal(err)
		}
	}
	if !seenKinds["scan-output"] || !seenKinds["spend-tx"] {
		t.Fatal(seenKinds)
	}
	// A failure under the new source cannot repeatedly reset exhausted retries.
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE indexer_jobs SET finished_at=now(),last_error='Kupo checkpoint unavailable' WHERE payload->>'source'='ogmios'; INSERT INTO queue_failures(job_id,queue,payload,parked_at) SELECT id,queue,payload,now() FROM indexer_jobs WHERE payload->>'source'='ogmios'`); err != nil {
		t.Fatal(err)
	}
	if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error { return e.retryHistoryFailures(ctx, tx, "market") }); err != nil {
		t.Fatal(err)
	}
	var jobs, unresolved int
	if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM indexer_jobs WHERE payload->>'source'='ogmios'),(SELECT count(*) FROM queue_failures WHERE resolved_at IS NULL)`).Scan(&jobs, &unresolved); err != nil || jobs != 21 || unresolved != 21 {
		t.Fatal(jobs, unresolved, err)
	}
}

func TestHistoryMarketTransportHandoffDoesNotResetNewFailures(t *testing.T) {
	e := integrationEngine(t)
	e.Provider.Config.HistorySource = "ogmios"
	ctx := context.Background()
	address := historyAddress(t, "1")
	e.Venues = []Venue{{"jpg-v3", address}}
	cases := []struct {
		kind, source, message, name string
		recent                      bool
		want                        bool
	}{
		{"market-window", "", "upstream connection failed (timeout)", "market-indexer", false, true},
		{"market-window", "", "upstream response read failed", "market-indexer", false, true},
		{"market-window", "", "upstream connection failed (transport)", "market-indexer", false, true},
		{"market-window", "ogmios", "upstream connection failed (timeout)", "market-indexer", false, false},
		{"market-window", "", "upstream connection failed (timeout)", "market-indexer", true, false},
		{"market-window", "", "invalid datum", "market-indexer", false, false},
		{"policy-window", "", "upstream connection failed (timeout)", "chain-indexer-policy", false, false},
		{"market-window", "", "upstream connection failed (timeout)", "unrelated", false, false},
	}
	for i, c := range cases {
		id := fmt.Sprintf("%08x-2222-4222-8222-222222222222", i+1)
		w := Work{Kind: c.kind, Source: c.source, Address: address, Venue: "jpg-v3", Stream: "created"}
		if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO indexer_jobs(id,queue,payload,created_at,finished_at,last_error,recovery_attempt) VALUES($1,$2,$3::jsonb,CASE WHEN $4 THEN now()+interval '1 hour' ELSE now()-interval '1 hour' END,now(),$5,3)`, id, c.name, store.JSON(w), c.recent, c.message); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO queue_failures(job_id,queue,payload,parked_at) SELECT id,queue,payload,now() FROM indexer_jobs`); err != nil {
		t.Fatal(err)
	}
	// No first cursor means no source handoff, even when old work was parked.
	if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error { return e.retryHistoryFailures(ctx, tx, "market") }); err != nil {
		t.Fatal(err)
	}
	var before int
	if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM indexer_jobs WHERE idempotency_key LIKE 'history-source-retry:%'`).Scan(&before); err != nil || before != 0 {
		t.Fatal("handoff before history existed", before, err)
	}
	seedHistoryCursor(t, e, 5000)
	for _, pipeline := range []string{"chain", "market", "market"} {
		if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error { return e.retryHistoryFailures(ctx, tx, pipeline) }); err != nil {
			t.Fatal(err)
		}
	}
	for i, c := range cases {
		id := fmt.Sprintf("%08x-2222-4222-8222-222222222222", i+1)
		var resolved bool
		if err := e.DB.Pool.QueryRow(ctx, `SELECT resolved_at IS NOT NULL FROM queue_failures WHERE job_id=$1`, id).Scan(&resolved); err != nil || resolved != c.want {
			t.Fatalf("case%d resolved=%v want=%v err=%v", i, resolved, c.want, err)
		}
	}
	var handoffs int
	if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM indexer_jobs WHERE idempotency_key LIKE 'history-source-retry:%'`).Scan(&handoffs); err != nil || handoffs != 3 {
		t.Fatal(handoffs, err)
	}
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO discover_addresses(chain,address,body) VALUES('cardano',$1,'{"createdSlot":1,"createdSpan":1000}')`, address); err != nil {
		t.Fatal(err)
	}
	e.Provider.Config.OgmiosURL = "https://ogmios.fixture"
	e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "ogmios.fixture" {
			t.Errorf("handoff queried old provider: %s", r.URL.Host)
		}
		return upstreamJSON(store.Document{"result": store.Document{"slot": 5000 + StabilitySlots}}), nil
	}), 5000)}
	for i := 0; i < 3; i++ {
		j, err := e.Queue.Claim(ctx, "market-indexer")
		if err != nil || j == nil {
			t.Fatal(j, err)
		}
		if err = e.Process(ctx, j); err != nil {
			t.Fatal(err)
		}
	}
	// Completing those handoffs proves local processing, never a reset of exhausted Ogmios work.
	var completed int
	if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM indexer_jobs WHERE idempotency_key LIKE 'history-source-retry:%' AND finished_at IS NOT NULL`).Scan(&completed); err != nil || completed != 3 {
		t.Fatal(completed, err)
	}
}
