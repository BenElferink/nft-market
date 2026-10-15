package indexer

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/coder/websocket"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
)

func TestReplayCoverageRejectsIncompleteAndInconsistentState(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	venues := []Venue{{Venue: "jpg-v3", Address: "replay-venue"}}
	if err := store.EnsureCollection(ctx, e.DB.Pool, p); err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := e.DB.Pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE collections SET assets_complete=true,policy_locked=false,catalog_cursor_slot=5000`)
	exec(`INSERT INTO discover_addresses(chain,address,body) VALUES('cardano','replay-venue','{"createdSlot":5000,"spentSlot":5000}')`)
	check := func(want string) {
		t.Helper()
		_, err := replayDatabaseCheck(ctx, e.DB.Pool, venues, 5000, 5100, strings.Repeat("b", 64))
		if want == "" {
			if err != nil {
				t.Fatal(err)
			}
			return
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("want %q, got %v", want, err)
		}
	}
	check("")
	exec(`INSERT INTO chain_metadata_repair(chain,target_height,target_slot,target_hash,watch_hash,state) VALUES('cardano',1,5000,$1,'watch','projecting')`, strings.Repeat("a", 64))
	check("unfinished metadata repair")
	exec(`UPDATE chain_metadata_repair SET state='complete'`)
	check("")
	exec(`UPDATE discover_addresses SET body='{"createdSlot":5000,"spentSlot":4999}'`)
	check("venue")
	exec(`UPDATE discover_addresses SET body='{"createdSlot":5000,"spentSlot":5000}'`)
	exec(`UPDATE collections SET catalog_cursor_slot=4999`)
	check("incomplete catalog")
	exec(`UPDATE collections SET catalog_cursor_slot=5000,catalog_gap_parked=true`)
	check("incomplete catalog")
	exec(`UPDATE collections SET catalog_gap_parked=false`)
	exec(`INSERT INTO work_windows(id,pipeline,entity_key,start_slot,end_slot,pending,body) VALUES('old','market','replay-venue',4000,6000,1,'{}')`)
	check("historical windows")
	exec(`UPDATE work_windows SET completed_at=now(),pending=0`)
	check("")
	exec(`INSERT INTO market_volume_totals(chain,policy_id,volume_lovelace) VALUES('cardano',$1,100)`, p)
	check("volume totals")
	exec(`DELETE FROM market_volume_totals`)
	check("")
	if _, err := replayDatabaseCheck(ctx, e.DB.Pool, nil, 5000, 5100, strings.Repeat("b", 64)); err == nil {
		t.Fatal("empty venue set accepted")
	}
}

func TestReplayCheckAuthenticatesFrozenCheckpoint(t *testing.T) {
	for _, source := range []string{"kupo", "ogmios"} {
		t.Run(source, func(t *testing.T) {
			e := integrationEngine(t)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			hash := strings.Repeat("b", 64)
			if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO block_cursors(chain,height,slot,block_hash,updated_at) VALUES('cardano',1,5100,$1,1)`, hash); err != nil {
				t.Fatal(err)
			}
			if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO discover_addresses(chain,address,body) VALUES('cardano','replay-venue','{"createdSlot":5100,"spentSlot":5100}')`); err != nil {
				t.Fatal(err)
			}
			e.Venues = []Venue{{Venue: "jpg-v3", Address: "replay-venue"}}
			for _, scenario := range []string{"valid", "wrong magic", "forked cursor", "future coverage", "changed watch"} {
				t.Run(scenario, func(t *testing.T) {
					server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						if r.URL.Path == "/checkpoints" {
							fmt.Fprintf(w, `[{"slot_no":100,"header_hash":%q}]`, strings.Repeat("e", 64))
							return
						}
						if r.Header.Get("Upgrade") == "websocket" {
							conn, err := websocket.Accept(w, r, nil)
							if err != nil {
								return
							}
							defer conn.CloseNow()
							_, raw, err := conn.Read(r.Context())
							if err != nil {
								return
							}
							var q store.Document
							if json.Unmarshal(raw, &q) != nil {
								return
							}
							params := mapOf(q["params"])
							points, _ := params["points"].([]any)
							point := mapOf(points[0])
							result := store.Document{"intersection": point}
							if scenario == "forked cursor" && store.Number(point, "slot") >= 5090 {
								result = store.Document{"intersection": store.Document{"slot": 5099, "id": strings.Repeat("c", 64)}}
							}
							conn.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": q["id"], "result": result}))
							return
						}
						magic := 764824073
						if scenario == "wrong magic" {
							magic = 1
						}
						fmt.Fprintf(w, `{"jsonrpc":"2.0","id":"backend","result":{"networkMagic":%d}}`, magic)
					}))
					defer server.Close()
					e.Provider = provider.New(config.Config{Public: config.Public{Network: "mainnet", NetworkMagic: 764824073}, KupoURL: server.URL, OgmiosURL: server.URL})
					e.Provider.Config.HistorySource = source
					if source == "ogmios" {
						if _, err := e.DB.Pool.Exec(ctx, `DELETE FROM chain_history_cursor`); err != nil {
							t.Fatal(err)
						}
						seedHistoryCursor(t, e, 5090)
						if scenario == "changed watch" {
							if _, err := e.DB.Pool.Exec(ctx, `UPDATE chain_history_cursor SET watch_hash=$1`, strings.Repeat("a", 64)); err != nil {
								t.Fatal(err)
							}
						}
					} else if scenario == "changed watch" {
						return
					}
					floor := int64(5000)
					if scenario == "future coverage" {
						floor = 5101
					}
					result, err := e.ReplayCheck(ctx, floor)
					if scenario == "valid" {
						wantSlot, wantHash := int64(5100), hash
						if source == "ogmios" {
							wantSlot, wantHash = 5090, strings.Repeat("e", 64)
						}
						if err != nil || store.Number(result, "chainSlot") != wantSlot || store.String(result, "chainHash") != wantHash {
							t.Fatalf("valid replay: %v %v", result, err)
						}
					} else if err == nil {
						t.Fatalf("accepted %s", scenario)
					}
				})
			}
		})
	}
}
