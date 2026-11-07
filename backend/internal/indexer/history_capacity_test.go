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

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
)

type historyCapacityFixture struct {
	active, accepted, rejected, proofs atomic.Int32
	failNext                           atomic.Bool
}

// Model the scarce connection itself, rather than stubbing Connect. Every
// proof and stream uses a real authenticated WebSocket on the same endpoint.
func newHistoryCapacityFixture(t *testing.T, e *Engine, next func(context.Context) store.Document) *historyCapacityFixture {
	t.Helper()
	f := &historyCapacityFixture{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("dmtr-api-key") != "capacity-fixture" {
			t.Error("connection lost provider authentication")
		}
		if f.failNext.Swap(false) {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if !f.active.CompareAndSwap(0, 1) {
			f.rejected.Add(1)
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		defer f.active.Add(-1)
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		f.accepted.Add(1)
		defer conn.CloseNow()
		for {
			_, raw, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var q store.Document
			if err = json.Unmarshal(raw, &q); err != nil {
				t.Error(err)
				return
			}
			result := store.Document{}
			switch q["method"] {
			case "findIntersection":
				f.proofs.Add(1)
				result["intersection"] = mapOf(q["params"])["points"].([]any)[0]
			case "nextBlock":
				result = next(r.Context())
			default:
				t.Errorf("unexpected capacity-fixture method %v", q["method"])
				return
			}
			if err = conn.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"id": q["id"], "result": result})); err != nil {
				return
			}
		}
	}))
	t.Cleanup(func() { e.Close(); server.Close() })
	e.Provider.Config.OgmiosURL = server.URL
	e.Provider.Config.OgmiosKey = "capacity-fixture"
	return f
}

func TestHistoryCapacityProofPullProofAndCancellation(t *testing.T) {
	e := integrationEngine(t)
	e.Provider.Config.HistorySource = "ogmios"
	seedHistoryCursor(t, e, 100)
	f := newHistoryCapacityFixture(t, e, func(context.Context) store.Document { return store.Document{"direction": "forward"} })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := e.historyPoint(ctx); err != nil {
		t.Fatal(err)
	}
	// Arrange an actual idle callback waiting behind the proof gate. Stream
	// turnover must invalidate it before any later proof connection is retained.
	unlock, err := e.lockHistoryProof(ctx)
	if err != nil {
		t.Fatal(err)
	}
	e.armHistoryProofIdle(time.Millisecond)
	time.Sleep(20 * time.Millisecond)
	unlock()
	s, closeStream, err := e.connectHistoryStream(ctx)
	if err != nil {
		t.Fatal("retained proof blocked the history pull", err)
	}
	defer closeStream()
	before := f.accepted.Load()
	waitCtx, stop := context.WithTimeout(ctx, 40*time.Millisecond)
	_, _, err = e.connectHistoryStream(waitCtx)
	stop()
	if !errors.Is(err, context.DeadlineExceeded) || f.accepted.Load() != before {
		t.Fatal("waiting stream dialed or lost cancellation", err, f.accepted.Load())
	}
	waitCtx, stop = context.WithTimeout(ctx, 40*time.Millisecond)
	_, err = e.historyPoint(waitCtx)
	stop()
	if !errors.Is(err, context.DeadlineExceeded) || f.accepted.Load() != before {
		t.Fatal("proof reopened while pull held capacity", err, f.accepted.Load())
	}
	if _, err = s.Call(ctx, "nextBlock", store.Document{}); err != nil {
		t.Fatal("stale callback or waiter interrupted pull", err)
	}
	if _, err = e.DB.Pool.Exec(ctx, `UPDATE chain_history_cursor SET slot=200,block_hash=$1`, strings.Repeat("a", 64)); err != nil {
		t.Fatal(err)
	}
	// Closing is safe through both explicit pre-commit cleanup and defer, even
	// when separate cleanup paths arrive concurrently.
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() { defer wg.Done(); closeStream() }()
	}
	wg.Wait()
	p, err := e.historyPoint(ctx)
	if err != nil || p.Slot != 200 || p.Hash != strings.Repeat("a", 64) {
		t.Fatal("fresh proof did not authenticate updated cursor", p, err)
	}
	time.Sleep(20 * time.Millisecond)
	if _, err = e.historyPoint(ctx); err != nil || f.accepted.Load() != 3 || f.proofs.Load() != 3 || f.rejected.Load() != 0 {
		t.Fatal("stale callback closed newer proof or capacity overlapped", err, f.accepted.Load(), f.proofs.Load(), f.rejected.Load())
	}
}

func TestHistoryCapacityConnectFailureReleasesGate(t *testing.T) {
	e := integrationEngine(t)
	e.Provider.Config.HistorySource = "ogmios"
	seedHistoryCursor(t, e, 100)
	f := newHistoryCapacityFixture(t, e, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := e.historyPoint(ctx); err != nil {
		t.Fatal(err)
	}
	f.failNext.Store(true)
	if _, closeStream, err := e.connectHistoryStream(ctx); err == nil {
		closeStream()
		t.Fatal("rejected stream unexpectedly connected")
	}
	if _, err := e.historyPoint(ctx); err != nil || f.accepted.Load() != 2 || f.rejected.Load() != 0 {
		t.Fatal("failed stream retained proof capacity or gate", err, f.accepted.Load(), f.rejected.Load())
	}
}

func TestHistoryCapacityNonHistoryStreamDoesNotTakeProofGate(t *testing.T) {
	e := integrationEngine(t)
	e.Provider.Config.HistorySource = "kupo"
	f := newHistoryCapacityFixture(t, e, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	unlock, err := e.lockHistoryProof(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	s, closeStream, err := e.connectHistoryStream(ctx)
	if err != nil || s == nil {
		t.Fatal("non-history stream inherited proof serialization", s, err)
	}
	defer closeStream()
	// The HTTP upgrade can reach the client before the peer increments accepted.
	// A response synchronizes that observation while the proof gate stays held.
	_, err = s.Call(ctx, "findIntersection", store.Document{"points": []store.Document{{"slot": 100, "id": strings.Repeat("a", 64)}}})
	if err != nil || f.accepted.Load() != 1 {
		t.Fatal("non-history stream did not complete while proof gate was held", err, f.accepted.Load())
	}
	closeStream()
	closeStream()
}

func TestHistoryCapacityGateReleasedBeforeCommit(t *testing.T) {
	for _, variant := range []string{"discovery", "repair-scanning", "repair-projecting"} {
		t.Run(variant, func(t *testing.T) {
			e := integrationEngine(t)
			e.Provider.Config.HistorySource = "ogmios"
			seedHistoryCursor(t, e, 5000)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			hash := strings.Repeat("f", 64)
			work := Work{Kind: "chain-discover"}
			blocks := []store.Document{
				{"height": 2, "slot": 6000, "id": hash, "ancestor": strings.Repeat("e", 64), "transactions": []any{}},
				{"height": 3, "slot": 6001, "id": strings.Repeat("d", 64), "ancestor": hash, "transactions": []any{}},
			}
			if variant != "discovery" {
				work.Kind = "chain-metadata-repair"
				seedMetadataRepair(t, e, 1, 200, hash)
				blocks = []store.Document{
					{"height": 0, "slot": 100, "id": strings.Repeat("d", 64), "transactions": []any{}},
					{"height": 1, "slot": 200, "id": hash, "ancestor": strings.Repeat("d", 64), "transactions": []any{}},
				}
				if variant == "repair-projecting" {
					if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_metadata_repair SET state='projecting',height=target_height,slot=target_slot,block_hash=target_hash`); err != nil {
						t.Fatal(err)
					}
				}
			}
			index := 0
			f := newHistoryCapacityFixture(t, e, func(context.Context) store.Document {
				if index >= len(blocks) {
					t.Error("history stream read past bounded fixture")
					return store.Document{}
				}
				b := blocks[index]
				index++
				return store.Document{"direction": "forward", "block": b, "tip": store.Document{"slot": 6000 + StabilitySlots}}
			})
			if _, err := e.historyPoint(ctx); err != nil {
				t.Fatal(err)
			}
			blocker, err := e.DB.Pool.Acquire(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer blocker.Release()
			if _, err = blocker.Exec(ctx, `SELECT pg_advisory_lock(714903519)`); err != nil {
				t.Fatal(err)
			}
			defer blocker.Exec(context.Background(), `SELECT pg_advisory_unlock(714903519)`)
			job := claimWork(t, e, work)
			done := make(chan error, 1)
			go func() { done <- e.Process(ctx, job) }()
			for {
				var waiting bool
				if err = e.DB.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_locks WHERE locktype='advisory' AND classid=0 AND objid=714903519::oid AND NOT granted)`).Scan(&waiting); err != nil {
					t.Fatal(err)
				}
				if waiting {
					break
				}
				select {
				case err := <-done:
					t.Fatal("worker failed before reaching commit fence", err)
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				case <-time.After(5 * time.Millisecond):
				}
			}
			proofCtx, stop := context.WithTimeout(ctx, time.Second)
			p, err := e.historyPoint(proofCtx)
			stop()
			if err != nil || p.Slot != 5000 || f.rejected.Load() != 0 {
				t.Fatal("stream retained gate or socket through DB commit", p, err, f.rejected.Load())
			}
			if _, err = blocker.Exec(ctx, `SELECT pg_advisory_unlock(714903519)`); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			p, err = e.historyPoint(ctx)
			wantSlot := int64(5000)
			wantProofs := int32(4)
			if variant == "discovery" {
				wantSlot = 6000
			} else if variant == "repair-scanning" {
				wantProofs = 5 // target and resume are independently authenticated
			}
			if err != nil || p.Slot != wantSlot || f.accepted.Load() != 3 || f.rejected.Load() != 0 || f.proofs.Load() != wantProofs {
				t.Fatal("fresh post-commit cursor proof failed", p, err, f.accepted.Load(), f.rejected.Load(), f.proofs.Load())
			}
		})
	}
}
