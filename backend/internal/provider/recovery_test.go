package provider

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
)

func TestRecoveryRequiresExpiredInputsAtOneAcquiredLedgerPoint(t *testing.T) {
	for _, scenario := range []string{"expired unspent", "still valid", "spent input", "wrong acquired point", "provider failure", "stale point", "wrong input"} {
		t.Run(scenario, func(t *testing.T) {
			now, _ := CurrentSlot("mainnet", time.Now())
			slot := now - 5
			expiry := now - 10
			if scenario == "still valid" {
				expiry = now + 100
			}
			if scenario == "stale point" {
				slot = now - 901
			}
			hash := strings.Repeat("ab", 32)
			acquired := false
			queries := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				socket, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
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
					case "queryLedgerState/tip":
						result = store.Document{"slot": slot, "id": hash}
					case "acquireLedgerState":
						p := q["params"].(map[string]any)["point"].(map[string]any)
						if store.Number(p, "slot") != slot || store.String(p, "id") != hash {
							t.Error("did not acquire selected tip")
						}
						point := store.Document{"slot": slot, "id": hash}
						if scenario == "wrong acquired point" {
							point["id"] = strings.Repeat("cd", 32)
						}
						result = store.Document{"acquired": "ledgerState", "point": point}
						acquired = true
					case "queryLedgerState/utxo":
						queries++
						if !acquired {
							t.Error("queried inputs without acquiring a ledger point")
						}
						var fixture store.Document
						if err = json.Unmarshal([]byte(ledgerFixtureResponse()), &fixture); err != nil {
							t.Error(err)
							return
						}
						result = fixture["result"]
						if scenario == "spent input" {
							result = []any{}
						}
						if scenario == "wrong input" {
							result = []any{store.Document{"transaction": store.Document{"id": strings.Repeat("cc", 32)}, "index": 0}}
						}
						if scenario == "provider failure" {
							socket.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"id": q["id"], "error": store.Document{"code": 2000}}))
							continue
						}
					default:
						t.Errorf("unexpected recovery query %v", q["method"])
						return
					}
					if socket.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": q["id"], "result": result})) != nil {
						return
					}
				}
			}))
			defer server.Close()
			wire, err := cardano.Encode([]any{map[uint64]any{0: []any{[]any{bytes.Repeat([]byte{0xaa}, 32), uint64(0)}}, 1: []any{}, 2: uint64(200000), 3: uint64(expiry)}, map[uint64]any{}, true, nil})
			if err != nil {
				t.Fatal(err)
			}
			tx, err := cardano.ParseTransaction(hex.EncodeToString(wire))
			if err != nil {
				t.Fatal(err)
			}
			c := New(config.Config{Public: config.Public{Network: "mainnet"}, OgmiosURL: server.URL})
			recovered, err := c.ExpiredUnspent(WithPublicBudget(context.Background()), tx)
			if recovered != (scenario == "expired unspent") {
				t.Fatalf("unsafe recovery=%v err=%v", recovered, err)
			}
			if scenario == "expired unspent" && err != nil {
				t.Fatal(err)
			}
			if scenario == "still valid" && queries != 0 {
				t.Fatal("queried inputs for a body still able to settle")
			}
			if c.publicBudget.active.Load() != 0 {
				t.Fatal("public websocket admission leaked")
			}
		})
	}
}
