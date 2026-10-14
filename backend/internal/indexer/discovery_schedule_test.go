package indexer

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestDiscoveryKicksDoNotMultiplyAndLegacyChainsDrain(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	e.Provider.Config.HistorySource = "ogmios"
	seedHistoryCursor(t, e, 100)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer s.CloseNow()
		var slot int64
		var hash string
		for {
			_, raw, err := s.Read(r.Context())
			if err != nil {
				return
			}
			var q store.Document
			if json.Unmarshal(raw, &q) != nil {
				return
			}
			var result store.Document
			if q["method"] == "findIntersection" {
				p := mapOf(mapOf(q["params"])["points"].([]any)[0])
				slot = store.Number(p, "slot")
				hash = store.String(p, "id")
				result = store.Document{"intersection": p}
			} else {
				assets := store.Document{}
				for i := 0; i < 48; i++ {
					assets[fmt.Sprintf("%02x", i)] = "1"
				}
				next := fmt.Sprintf("%064x", slot/100+1)
				result = store.Document{"direction": "forward", "tip": store.Document{"slot": 10000}, "block": store.Document{"height": slot/100 + 1, "slot": slot + 100, "id": next, "ancestor": hash, "transactions": []any{historyRawTx(fmt.Sprintf("%064x", slot+1), []any{}, []any{}, store.Document{strings.Repeat("a", 56): assets})}}}
			}
			if s.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"id": q["id"], "result": result})) != nil {
				return
			}
		}
	}))
	defer server.Close()
	e.Provider.Config.OgmiosURL = server.URL
	count := func(want int) {
		t.Helper()
		var n int
		if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM indexer_jobs WHERE queue='chain-indexer-discover' AND payload->>'kind'='chain-discover' AND finished_at IS NULL`).Scan(&n); err != nil || n != want {
			t.Fatal(n, want, err)
		}
	}
	kick := func() {
		t.Helper()
		if err := e.Process(ctx, claimWork(t, e, Work{Kind: "chain-start"})); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 8; i++ {
		kick()
	}
	count(1)
	jobs := make([]*queue.Job, 8)
	for i := range jobs {
		jobs[i] = claimWork(t, e, Work{Kind: "chain-start"})
	}
	var wg sync.WaitGroup
	errs := make(chan error, len(jobs))
	for _, job := range jobs {
		wg.Add(1)
		go func(j *queue.Job) { defer wg.Done(); errs <- e.Process(ctx, j) }(job)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	count(1)
	// A real cursor commit hands the root to a distinct successor key. Later kicks
	// must observe that successor, rather than recreate the now-finished root key.
	j, err := e.Queue.Claim(ctx, "chain-indexer-discover")
	if err != nil || j == nil {
		t.Fatal(j, err)
	}
	if err = e.Process(ctx, j); err != nil {
		t.Fatal(err)
	}
	count(1)
	for i := 0; i < 8; i++ {
		kick()
	}
	count(1)
	for i := 0; i < 3; i++ {
		if _, err = queue.Enqueue(ctx, e.DB.Pool, "chain-indexer-discover", Work{Kind: "chain-discover"}, fmt.Sprintf("legacy:%d", i), 0); err != nil {
			t.Fatal(err)
		}
	}
	count(4)
	for _, want := range []int{3, 2, 1, 1} {
		j, err = e.Queue.Claim(ctx, "chain-indexer-discover")
		if err != nil || j == nil {
			t.Fatal(j, err)
		}
		if err = e.Process(ctx, j); err != nil {
			t.Fatal(err)
		}
		count(want)
		kick()
		count(want)
	}
	var slot int64
	if err = e.DB.Pool.QueryRow(ctx, `SELECT slot FROM chain_history_cursor`).Scan(&slot); err != nil || slot != 600 {
		t.Fatal("coverage lost", slot, err)
	}
	// A final-claim crash is recovered durably; the normal restart kick wakes one
	// fresh discovery job without resurrecting any old continuation chain.
	if _, err = e.DB.Pool.Exec(ctx, `UPDATE indexer_jobs SET attempts=max_attempts,recovery_attempt=3,locked_until=now()-interval '1 second' WHERE queue='chain-indexer-discover' AND payload->>'kind'='chain-discover' AND finished_at IS NULL`); err != nil {
		t.Fatal(err)
	}
	if err = e.Queue.Recover(ctx, "chain-indexer-discover"); err != nil {
		t.Fatal(err)
	}
	count(0)
	kick()
	count(1)
}
