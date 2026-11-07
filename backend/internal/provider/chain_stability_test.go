package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
)

func TestIndependentNativeStabilityProof(t *testing.T) {
	point := Point{Slot: 100, Hash: strings.Repeat("a", 64)}
	for _, kind := range []string{"valid", "equal-point", "wrong-network", "network-fraction", "missing-tip", "fraction", "exponent", "string-slot", "overflow", "negative", "missing-hash", "same-slot-wrong-hash", "same-hash-wrong-slot", "behind", "candidate-rejected", "different-candidate", "malformed-candidate", "transport", "canceled", "deadline", "release-failure"} {
		t.Run(kind, func(t *testing.T) {
			var calls, dials atomic.Int32
			closed := make(chan struct{}, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				dials.Add(1)
				conn, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer func() { conn.CloseNow(); closed <- struct{}{} }()
				for {
					_, raw, err := conn.Read(r.Context())
					if err != nil {
						return
					}
					var q store.Document
					if json.Unmarshal(raw, &q) != nil {
						t.Error("bad request")
						return
					}
					calls.Add(1)
					var result any
					switch q["method"] {
					case "queryNetwork/genesisConfiguration":
						magic := any(764824073)
						if kind == "wrong-network" {
							magic = 1
						}
						if kind == "network-fraction" {
							magic = json.RawMessage("764824073.0")
						}
						result = store.Document{"networkMagic": magic}
					case "findIntersection":
						params := q["params"].(map[string]any)["points"].([]any)
						p := params[0].(map[string]any)
						if len(params) != 1 || store.Number(p, "slot") != point.Slot || store.String(p, "id") != point.Hash {
							t.Error("non-exact candidate request")
							return
						}
						if kind == "transport" {
							conn.Close(websocket.StatusInternalError, "private-key-canary")
							return
						}
						if kind == "deadline" {
							_, _, _ = conn.Read(r.Context())
							return
						}
						intersection := any(store.Document{"slot": point.Slot, "id": point.Hash})
						tip := store.Document{"slot": int64(3000), "id": strings.Repeat("b", 64)}
						switch kind {
						case "equal-point":
							tip = store.Document{"slot": point.Slot, "id": point.Hash}
						case "fraction":
							tip["slot"] = json.RawMessage("3000.5")
						case "exponent":
							tip["slot"] = json.RawMessage("3e3")
						case "string-slot":
							tip["slot"] = "3000"
						case "overflow":
							tip["slot"] = json.RawMessage("9223372036854775808")
						case "negative":
							tip["slot"] = -1
						case "missing-hash":
							delete(tip, "id")
						case "same-slot-wrong-hash":
							tip["slot"] = point.Slot
						case "same-hash-wrong-slot":
							tip["id"] = point.Hash
						case "behind":
							tip["slot"] = point.Slot - 1
						case "candidate-rejected":
							intersection = "origin"
						case "different-candidate":
							intersection = store.Document{"slot": point.Slot, "id": strings.Repeat("c", 64)}
						case "malformed-candidate":
							intersection = store.Document{"slot": "100", "id": point.Hash}
						}
						result = store.Document{"intersection": intersection, "tip": tip}
						if kind == "missing-tip" {
							delete(result.(store.Document), "tip")
						}
					default:
						t.Error("unexpected proof operation", q["method"])
						return
					}
					if conn.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": q["id"], "result": result})) != nil {
						return
					}
				}
			}))
			defer server.Close()
			client := New(config.Config{OgmiosURL: server.URL, Public: config.Public{Network: "mainnet", NetworkMagic: 764824073}})
			if kind == "release-failure" {
				client = admittedClient(providerSQLFixture(t), server.URL, 8*time.Second)
				client.Admission = failedReleaseAdmission{client.Admission.(*store.DB)}
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			if kind == "canceled" {
				cancel()
			}
			if kind == "deadline" {
				var stop context.CancelFunc
				ctx, stop = context.WithTimeout(ctx, 50*time.Millisecond)
				defer stop()
			}
			tip, err := client.VerifyChainStability(ctx, point)
			if kind == "valid" || kind == "equal-point" {
				if err != nil || tip.Hash == "" || calls.Load() != 2 || dials.Load() != 1 {
					t.Fatal(tip, err, calls.Load(), dials.Load())
				}
			} else {
				if err == nil || tip != (Point{}) || errors.Is(err, ErrChainSourceUnavailable) || errors.Is(err, ErrChainCheckpointContradiction) || strings.Contains(err.Error(), "private-key-canary") {
					t.Fatal("unsafe proof failure", tip, err)
				}
				if kind == "candidate-rejected" || kind == "different-candidate" {
					if !errors.Is(err, ErrChainCandidateChanged) {
						t.Fatal(err)
					}
				}
				if kind == "transport" || kind == "canceled" || kind == "deadline" {
					if _, ok := AdmissionRetryDelay(err); !ok {
						t.Fatal("missing durable deferral", err)
					}
				}
			}
			if kind == "canceled" {
				if dials.Load() != 0 {
					t.Fatal("canceled proof dialed")
				}
			} else {
				select {
				case <-closed:
				case <-time.After(time.Second):
					t.Fatal("proof socket retained")
				}
			}
			if calls.Load() > 2 || dials.Load() > 1 {
				t.Fatal("unexpected retry", calls.Load(), dials.Load())
			}
		})
	}
}
