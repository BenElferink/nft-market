package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
)

func TestHistoryProofReusesConnectionWithoutCachingIntersections(t *testing.T) {
	e := integrationEngine(t)
	e.Provider.Config.HistorySource = "ogmios"
	seedHistoryCursor(t, e, 100)
	var handshakes, calls atomic.Int32
	var fork, disconnect atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		handshakes.Add(1)
		defer conn.CloseNow()
		for {
			_, raw, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var request store.Document
			if json.Unmarshal(raw, &request) != nil {
				return
			}
			if request["method"] != "findIntersection" {
				t.Error("proof session used for other work")
				return
			}
			calls.Add(1)
			if disconnect.Swap(false) {
				return
			}
			point := mapOf(mapOf(request["params"])["points"].([]any)[0])
			if fork.Load() {
				point["id"] = strings.Repeat("f", 64)
			}
			if conn.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"id": request["id"], "result": store.Document{"intersection": point}})) != nil {
				return
			}
		}
	}))
	defer server.Close()
	defer e.Close()
	e.Provider.Config.OgmiosURL = server.URL
	ctx := context.Background()
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, err := e.historyPoint(ctx)
			if err != nil || p.Slot != 100 {
				t.Errorf("proof: %v %v", p, err)
			}
		}()
	}
	wg.Wait()
	if handshakes.Load() != 1 || calls.Load() != 12 {
		t.Fatalf("handshakes=%d calls=%d", handshakes.Load(), calls.Load())
	}
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_history_cursor SET slot=200,block_hash=$1`, strings.Repeat("a", 64)); err != nil {
		t.Fatal(err)
	}
	if p, err := e.historyPoint(ctx); err != nil || p.Slot != 200 || p.Hash != strings.Repeat("a", 64) {
		t.Fatal("stale proof", p, err)
	}
	fork.Store(true)
	if _, err := e.historyPoint(ctx); err == nil || e.historyProof.session != nil {
		t.Fatal("fork accepted or connection retained", err)
	}
	fork.Store(false)
	if _, err := e.historyPoint(ctx); err != nil {
		t.Fatal(err)
	}
	if handshakes.Load() != 2 {
		t.Fatal("fork did not require a fresh session")
	}
	disconnect.Store(true)
	if _, err := e.historyPoint(ctx); err == nil || e.historyProof.session != nil {
		t.Fatal("failed connection retained", err)
	}
	if _, err := e.historyPoint(ctx); err != nil {
		t.Fatal(err)
	}
	if handshakes.Load() != 3 {
		t.Fatal("transport failure did not reconnect")
	}
	// A worker waiting behind an in-flight proof can cancel without opening a socket.
	unlock, err := e.lockHistoryProof(ctx)
	if err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = e.historyPoint(canceled); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	unlock()
	before := calls.Load()
	if _, err = e.DB.Pool.Exec(ctx, `UPDATE chain_history_cursor SET watch_hash='changed'`); err != nil {
		t.Fatal(err)
	}
	if _, err = e.historyPoint(ctx); err == nil || calls.Load() != before || e.historyProof.session != nil {
		t.Fatal("changed watch reused proof", err)
	}
}

func TestHistoryStartupDoesNotConsumeDependentJobAttempts(t *testing.T) {
	e := integrationEngine(t)
	e.Provider.Config.HistorySource = "ogmios"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := strings.Repeat("a", 56)
	seedCollection(t, e, p, 1, 0)
	name := "chain-indexer-asset"
	if _, err := queue.Enqueue(ctx, e.DB.Pool, name, Work{Kind: "sync-asset", Policy: p, Unit: p + "01", Epoch: 1}, "startup", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE indexer_jobs SET attempts=1,max_attempts=2 WHERE queue=$1`, name); err != nil {
		t.Fatal(err)
	}
	e.Provider.Config.HistorySource = "kupo"
	if ready, err := e.historyQueueReady(ctx, name); err != nil || !ready {
		t.Fatal("Kupo startup delayed", ready, err)
	}
	e.Provider.Config.HistorySource = "ogmios"
	done := make(chan struct{})
	go func() { defer close(done); e.worker(ctx, name) }()
	defer func() { cancel(); <-done }()
	time.Sleep(1200 * time.Millisecond)
	var attempts, failures int
	if err := e.DB.Pool.QueryRow(ctx, `SELECT attempts,(SELECT count(*) FROM queue_failures) FROM indexer_jobs WHERE queue=$1`, name).Scan(&attempts, &failures); err != nil || attempts != 1 || failures != 0 {
		t.Fatalf("startup consumed last attempt: %d %d %v", attempts, failures, err)
	}
	for _, q := range []string{"chain-indexer-policy", "chain-indexer-asset", "market-indexer", "market-indexer-item"} {
		if ready, err := e.historyQueueReady(ctx, q); err != nil || ready {
			t.Fatal(q, ready, err)
		}
	}
	if ready, err := e.historyQueueReady(ctx, "chain-indexer-discover"); err != nil || !ready {
		t.Fatal(ready, err)
	}
	seedHistoryCursor(t, e, 100)
	deadline := time.Now().Add(4 * time.Second)
	for {
		var finished bool
		if err := e.DB.Pool.QueryRow(ctx, `SELECT finished_at IS NOT NULL FROM indexer_jobs WHERE queue=$1`, name).Scan(&finished); err != nil {
			t.Fatal(err)
		}
		if finished {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("job did not resume after cursor commit")
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err := e.DB.Pool.QueryRow(ctx, `SELECT attempts,(SELECT count(*) FROM queue_failures) FROM indexer_jobs WHERE queue=$1`, name).Scan(&attempts, &failures); err != nil || attempts != 2 || failures != 0 {
		t.Fatalf("resumed job: %d %d %v", attempts, failures, err)
	}
}
