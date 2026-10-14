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
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO queue_failures(job_id,queue,payload,parked_at) SELECT id,queue,payload,now() FROM indexer_jobs`); err != nil {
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
