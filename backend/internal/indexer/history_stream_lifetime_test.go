package indexer

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
)

// Observe a remote close on the same authenticated stream while the real
// worker is blocked on the discovery/repair commit fence.
func TestHistoryStreamsCloseBeforeCommit(t *testing.T) {
	for _, variant := range []string{"discovery", "repair-scanning", "repair-projecting"} {
		t.Run(variant, func(t *testing.T) {
			e := integrationEngine(t)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			e.Provider.Config.HistorySource = "ogmios"
			p := strings.Repeat("a", 56)
			unit := p + "41"
			hash := strings.Repeat("f", 64)
			blocks := []store.Document{}
			work := Work{Kind: "chain-metadata-repair"}
			if variant == "discovery" {
				seedHistoryCursor(t, e, 5000)
				work.Kind = "chain-discover"
				blocks = []store.Document{
					{"height": 2, "slot": 6000, "id": hash, "ancestor": strings.Repeat("e", 64), "transactions": []any{metadataTx(p, "41", "1", store.Document{"name": "from-discovery"})}},
					{"height": 3, "slot": 6001, "id": strings.Repeat("d", 64), "ancestor": hash, "transactions": []any{}},
				}
			} else {
				persistHistoryFixture(t, e, Block{Slot: 100, Transactions: []store.Document{metadataTx(p, "41", "7", nil)}})
				seedHistoryCursor(t, e, 5000)
				seedMetadataRepair(t, e, 1, 200, hash)
				blocks = []store.Document{
					{"height": 0, "slot": 100, "id": strings.Repeat("d", 64), "transactions": []any{metadataTx(p, "41", "7", store.Document{"name": "from-repair"})}},
					{"height": 1, "slot": 200, "id": hash, "ancestor": strings.Repeat("d", 64), "transactions": []any{}},
				}
				if variant == "repair-projecting" {
					if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_history_assets SET metadata='{"name":"from-repair","complete":true}'::jsonb; UPDATE chain_metadata_repair SET state='projecting',height=target_height,slot=target_slot,block_hash=target_hash; UPDATE assets SET complete=false,body=body||'{"complete":false}'::jsonb`); err != nil {
						t.Fatal(err)
					}
				}
			}
			remoteClosed := make(chan struct{})
			var responses, intersections atomic.Int64
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer conn.CloseNow()
				defer close(remoteClosed)
				index := 0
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
						intersections.Add(1)
						result["intersection"] = mapOf(q["params"])["points"].([]any)[0]
					case "nextBlock":
						if index >= len(blocks) {
							t.Error("stream read past bounded fixture")
							return
						}
						result = store.Document{"direction": "forward", "block": blocks[index], "tip": store.Document{"slot": 6000 + StabilitySlots}}
						index++
						responses.Add(1)
					default:
						t.Errorf("unexpected stream method %v", q["method"])
						return
					}
					if err = conn.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": q["id"], "result": result})); err != nil {
						return
					}
				}
			}))
			defer server.Close()
			e.Provider.Config.OgmiosURL = server.URL
			blocker, err := e.DB.Pool.Acquire(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer blocker.Release()
			if _, err = blocker.Exec(ctx, `SELECT pg_advisory_lock(714903519)`); err != nil {
				t.Fatal(err)
			}
			released := false
			release := func() {
				if !released {
					_, _ = blocker.Exec(context.Background(), `SELECT pg_advisory_unlock(714903519)`)
					released = true
				}
			}
			defer release()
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
					t.Fatal("worker finished before paused commit", err)
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				case <-time.After(5 * time.Millisecond):
				}
			}
			closedBeforeCommit := false
			select {
			case <-remoteClosed:
				closedBeforeCommit = true
			case <-time.After(500 * time.Millisecond):
			}
			// No canonical checkpoint/data may be committed while the fence is held.
			var height int64
			if err = e.DB.Pool.QueryRow(ctx, `SELECT height FROM chain_history_cursor`).Scan(&height); err != nil || height != 1 {
				t.Fatal("premature primary progress", height, err)
			}
			if variant != "discovery" {
				saved, err := readMetadataRepair(ctx, e.DB.Pool, false)
				if err != nil {
					t.Fatal(err)
				}
				if variant == "repair-scanning" && (saved.Height != -1 || saved.State != "scanning") {
					t.Fatal("premature repair progress", saved)
				}
				if variant == "repair-projecting" && saved.State != "projecting" {
					t.Fatal("premature projection completion", saved)
				}
			}
			release()
			select {
			case err = <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			a, err := e.DB.Asset(ctx, unit)
			if err != nil {
				t.Fatal(err)
			}
			if variant == "discovery" {
				if err = e.DB.Pool.QueryRow(ctx, `SELECT height FROM chain_history_cursor`).Scan(&height); err != nil || height != 2 {
					t.Fatal(height, err)
				}
				if a["quantity"] != "1" || a["name"] != "from-discovery" {
					t.Fatal(a)
				}
				if responses.Load() != 2 || intersections.Load() != 1 {
					t.Fatal("changed authenticated pull", responses.Load(), intersections.Load())
				}
			} else {
				if err = e.DB.Pool.QueryRow(ctx, `SELECT height FROM chain_history_cursor`).Scan(&height); err != nil || height != 1 {
					t.Fatal("repair changed primary cursor", height, err)
				}
				saved, err := readMetadataRepair(ctx, e.DB.Pool, false)
				if err != nil || saved.Height != 1 || saved.Slot != 200 || saved.Hash != hash {
					t.Fatal(saved, err)
				}
				if a["quantity"] != "7" || a["name"] != "from-repair" || a["complete"] != true {
					t.Fatal(a)
				}
				if variant == "repair-scanning" {
					if saved.State != "projecting" || responses.Load() != 2 || intersections.Load() != 2 {
						t.Fatal(saved, responses.Load(), intersections.Load())
					}
				} else {
					var completed bool
					if err = e.DB.Pool.QueryRow(ctx, `SELECT completed_at IS NOT NULL FROM chain_metadata_repair`).Scan(&completed); err != nil || !completed || saved.State != "complete" {
						t.Fatal(saved, completed, err)
					}
					if responses.Load() != 0 || intersections.Load() != 1 {
						t.Fatal("projection replayed blocks", responses.Load(), intersections.Load())
					}
				}
			}
			if !closedBeforeCommit {
				t.Fatal("authenticated provider stream remained open while database commit was blocked")
			}
		})
	}
}
