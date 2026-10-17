package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
)

func TestHolderSnapshotRequiresCanonicalHistoryAndOneAcquiredPoint(t *testing.T) {
	for _, scenario := range []string{"valid", "wrong-history", "wrong-acquired", "stale", "unexpected-output", "cancel"} {
		t.Run(scenario, func(t *testing.T) {
			now, _ := CurrentSlot("mainnet", time.Now())
			slot := now - 1
			if scenario == "stale" {
				slot = now - 901
			}
			hash := strings.Repeat("a", 64)
			history := Point{Slot: 100, Hash: strings.Repeat("b", 64)}
			var acquired, queries, connections atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("dmtr-api-key") != "fixture-key" {
					t.Error("missing authenticated upstream header")
				}
				socket, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				connections.Add(1)
				defer socket.Close(websocket.StatusNormalClosure, "done")
				for {
					_, raw, err := socket.Read(r.Context())
					if err != nil {
						return
					}
					var q store.Document
					if json.Unmarshal(raw, &q) != nil {
						return
					}
					var result any
					switch q["method"] {
					case "findIntersection":
						p := store.Document{"slot": history.Slot, "id": history.Hash}
						if scenario == "wrong-history" {
							p["id"] = hash
						}
						result = store.Document{"intersection": p}
					case "queryLedgerState/tip":
						result = store.Document{"slot": slot, "id": hash}
					case "acquireLedgerState":
						acquired.Add(1)
						p := store.Document{"slot": slot, "id": hash}
						if scenario == "wrong-acquired" {
							p["slot"] = slot - 1
						}
						result = store.Document{"acquired": "ledgerState", "point": p}
					case "queryLedgerState/utxo":
						queries.Add(1)
						if acquired.Load() != 1 {
							t.Error("holder lookup escaped acquired state")
						}
						if scenario == "cancel" {
							socket.Read(r.Context())
							return
						}
						var fixture store.Document
						json.Unmarshal([]byte(ledgerFixtureResponse()), &fixture)
						result = fixture["result"]
						if scenario == "unexpected-output" {
							result = []store.Document{{"transaction": store.Document{"id": strings.Repeat("c", 64)}, "index": 0}}
						}
					default:
						t.Errorf("unexpected method %v", q["method"])
						return
					}
					if socket.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": q["id"], "result": result})) != nil {
						return
					}
				}
			}))
			defer srv.Close()
			c := New(config.Config{Public: config.Public{Network: "mainnet"}, OgmiosURL: srv.URL, OgmiosKey: "fixture-key"})
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			defer cancel()
			outputs, p, err := c.HolderSnapshot(WithPublicBudget(ctx), []cardano.Ref{{TxHash: strings.Repeat("aa", 32), Index: 0}}, history)
			if scenario == "valid" {
				if err != nil || len(outputs) != 1 || p.Slot != slot || p.Hash != hash {
					t.Fatalf("snapshot %+v %+v %v", outputs, p, err)
				}
			} else if err == nil {
				t.Fatalf("unsafe scenario %s accepted", scenario)
			}
			if c.publicBudget.active.Load() != 0 {
				t.Fatal("snapshot socket admission leaked")
			}
			if connections.Load() != 1 {
				t.Fatal("multiple authenticated sessions")
			}
			if queries.Load() > 1 || acquired.Load() > 1 {
				t.Fatal("multiple ledger points/queries")
			}
		})
	}
}
