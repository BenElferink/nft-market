package provider

import (
	"context"
	"encoding/json"
	"fmt"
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

func TestOwnerSnapshotAuthenticatesBoundedCandidatesAtFreshLedgerPoint(t *testing.T) {
	for _, mode := range []string{"valid", "deep-wallet", "opaque-reference", "unknown", "duplicate-hint", "overflow", "kupo-failure", "wrong-network", "missing-network", "fractional-network", "stale", "fractional-tip", "wrong-acquired", "missing-output", "wrong-ref", "duplicate-output", "wrong-unit", "wrong-address-network", "canceled"} {
		t.Run(mode, func(t *testing.T) {
			unit, ref, hash := strings.Repeat("a", 56)+"01", strings.Repeat("b", 64), strings.Repeat("c", 64)
			wallet, _ := cardano.FromKeys(strings.Repeat("d", 56), strings.Repeat("e", 56), "mainnet")
			liar, _ := cardano.FromKeys(strings.Repeat("f", 56), "", "mainnet")
			var sockets, queries, ku atomic.Int32
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Upgrade") != "websocket" {
					ku.Add(1)
					if r.URL.Path != "/matches/"+unit[:56]+"."+unit[56:] || len(r.URL.Query()) != 1 || !r.URL.Query().Has("unspent") {
						t.Error("owner escaped exact unit query")
						w.WriteHeader(500)
						return
					}
					if mode == "kupo-failure" {
						w.WriteHeader(503)
						return
					}
					rows := []store.Document{{"transaction_id": ref, "output_index": 0, "address": liar, "value": store.Document{"coins": 999, "assets": store.Document{unit[:56] + "." + unit[56:]: 99}}, "datum": "d87980", "datum_type": "inline"}}
					if mode == "unknown" {
						rows = []store.Document{}
					}
					if mode == "duplicate-hint" {
						rows = append(rows, rows[0])
					}
					if mode == "overflow" {
						for i := 1; i < 5; i++ {
							rows = append(rows, store.Document{"transaction_id": ref, "output_index": i, "address": liar, "value": store.Document{"coins": 1, "assets": store.Document{unit[:56] + "." + unit[56:]: 1}}})
						}
					}
					w.Write(store.JSON(rows))
					return
				}
				sockets.Add(1)
				s, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer s.CloseNow()
				slot, _ := CurrentSlot("mainnet", time.Now())
				slot--
				if mode == "stale" {
					slot -= 901
				}
				acquired := false
				for {
					_, raw, err := s.Read(r.Context())
					if err != nil {
						return
					}
					var q store.Document
					if json.Unmarshal(raw, &q) != nil {
						t.Error("request JSON")
						return
					}
					var result any
					switch q["method"] {
					case "queryNetwork/genesisConfiguration":
						result = store.Document{"networkMagic": 764824073}
						if mode == "wrong-network" {
							result = store.Document{"networkMagic": 1}
						}
						if mode == "missing-network" {
							result = store.Document{}
						}
						if mode == "fractional-network" {
							result = store.Document{"networkMagic": 764824073.5}
						}
					case "queryLedgerState/tip":
						result = store.Document{"slot": slot, "id": hash}
						if mode == "fractional-tip" {
							result = store.Document{"slot": float64(slot) + .5, "id": hash}
						}
					case "acquireLedgerState":
						acquired = true
						point := store.Document{"slot": slot, "id": hash}
						if mode == "wrong-acquired" {
							point["id"] = ref
						}
						result = store.Document{"acquired": "ledgerState", "point": point}
					case "queryLedgerState/utxo":
						queries.Add(1)
						if !acquired {
							t.Error("query escaped acquired ledger")
						}
						params, _ := q["params"].(map[string]any)
						refs, _ := params["outputReferences"].([]any)
						if len(refs) != 1 {
							t.Error("unexpected reference count")
							return
						}
						item, _ := refs[0].(map[string]any)
						tx, _ := item["transaction"].(map[string]any)
						if tx["id"] != ref || store.Number(item, "index") != 0 {
							t.Error("reference differs")
							return
						}
						if mode == "canceled" {
							cancel()
							s.Read(r.Context())
							return
						}
						address := wallet
						if mode == "wrong-address-network" {
							address, _ = cardano.FromKeys(strings.Repeat("d", 56), "", "preprod")
						}
						row := store.Document{"transaction": store.Document{"id": ref}, "index": 0, "address": address, "value": store.Document{"ada": store.Document{"lovelace": 2000000}, unit[:56]: store.Document{unit[56:]: 1}}, "datum": "d8799f01ff"}
						if mode == "deep-wallet" {
							row["datum"] = strings.Repeat("81", 33) + "00"
						}
						if mode == "opaque-reference" {
							row["script"] = store.Document{"language": "future-ledger-language", "cbor": "00"}
						}
						if mode == "wrong-ref" {
							row["index"] = 1
						}
						if mode == "wrong-unit" {
							row["value"] = store.Document{"ada": store.Document{"lovelace": 2000000}}
						}
						result = []store.Document{row}
						if mode == "missing-output" {
							result = []store.Document{}
						}
						if mode == "duplicate-output" {
							result = []store.Document{row, row}
						}
					default:
						t.Errorf("unexpected owner RPC %v", q["method"])
						return
					}
					if s.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": q["id"], "result": result})) != nil {
						return
					}
				}
			}))
			defer srv.Close()
			c := New(config.Config{Public: config.Public{Network: "mainnet", NetworkMagic: 764824073}, KupoURL: srv.URL, OgmiosURL: srv.URL})
			rows, err := c.OwnerSnapshot(WithPublicBudget(ctx), unit)
			if mode == "valid" || mode == "deep-wallet" || mode == "opaque-reference" {
				if err != nil || len(rows) != 1 {
					t.Fatalf("owner snapshot %v %#v", err, rows)
				}
				got := rows[0]
				if got.Address != wallet || got.Quantity(unit).String() != "1" || got.Lovelace != "2000000" || got.Datum != nil || got.ReferenceScript != nil {
					t.Fatalf("trusted Kupo projection instead of ledger: %+v", got)
				}
			} else if mode == "unknown" {
				if err != nil || len(rows) != 0 {
					t.Fatal("empty hints are unknown")
				}
			} else if err == nil {
				t.Fatalf("unsafe %s accepted", mode)
			}
			if ku.Load() != 1 || queries.Load() > 1 || sockets.Load() > 1 || c.publicBudget.active.Load() != 0 {
				t.Fatal("owner bounds/admission changed", ku.Load(), queries.Load(), sockets.Load())
			}
			if !c.verifiedAt.IsZero() {
				t.Fatal("owner snapshot warmed unrelated Kupo verification cache")
			}
			if mode == "unknown" || mode == "duplicate-hint" || mode == "overflow" || mode == "kupo-failure" {
				if sockets.Load() != 0 {
					t.Fatal("invalid hints spent ledger session")
				}
			}
		})
	}
}

func TestOwnerSnapshotInvalidUnitDoesNoProviderWork(t *testing.T) {
	c := New(config.Config{})
	if _, err := c.OwnerSnapshot(context.Background(), "not-a-unit"); err == nil {
		t.Fatal(fmt.Sprint("invalid unit accepted"))
	}
}
