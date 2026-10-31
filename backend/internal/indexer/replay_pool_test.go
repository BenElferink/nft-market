package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
)

func TestReplayPoolOneAdmitsProviderBeforeSnapshotAndRefusesChangedPoint(t *testing.T) {
	for _, scenario := range []string{"valid", "slot", "hash", "coverage", "watch"} {
		t.Run(scenario, func(t *testing.T) {
			e := integrationEngine(t)
			admin := e.DB
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			e.Venues = []Venue{{Venue: "jpg-v3", Address: "replay-venue"}}
			e.Provider.Config.HistorySource = "ogmios"
			seedHistoryCursor(t, e, 5090)
			if _, err := admin.Pool.Exec(ctx, `INSERT INTO discover_addresses(chain,address,body) VALUES('cardano','replay-venue','{"createdSlot":5100,"spentSlot":5100}')`); err != nil {
				t.Fatal(err)
			}
			pc := admin.Pool.Config()
			pc.MaxConns = 1
			pool, err := pgxpool.NewWithConfig(ctx, pc)
			one := &store.DB{Pool: pool}
			if err != nil {
				t.Fatal(err)
			}
			defer one.Close()
			e.DB = one
			var replayCalls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/checkpoints" {
					fmt.Fprintf(w, `[{"slot_no":100,"header_hash":%q}]`, strings.Repeat("a", 64))
					return
				}
				conn, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer conn.CloseNow()
				for {
					_, raw, err := conn.Read(r.Context())
					if err != nil {
						return
					}
					var request store.Document
					if err = json.Unmarshal(raw, &request); err != nil {
						t.Error(err)
						return
					}
					var result store.Document
					switch request["method"] {
					case "queryNetwork/genesisConfiguration":
						result = store.Document{"networkMagic": 764824073}
					case "findIntersection":
						points, _ := mapOf(request["params"])["points"].([]any)
						if len(points) != 1 {
							t.Error("unexpected proof points")
							return
						}
						point := mapOf(points[0])
						result = store.Document{"intersection": point}
						if store.Number(point, "slot") == 5090 {
							replayCalls.Add(1)
							sql := ""
							switch scenario {
							case "slot":
								sql = `UPDATE chain_history_cursor SET slot=5091,covered_slot=GREATEST(covered_slot,5091)`
							case "hash":
								sql = `UPDATE chain_history_cursor SET block_hash=repeat('d',64)`
							case "coverage":
								sql = `UPDATE chain_history_cursor SET covered_slot=covered_slot+1`
							case "watch":
								sql = `UPDATE chain_history_cursor SET watch_hash=repeat('d',64)`
							}
							if sql != "" {
								if _, err = admin.Pool.Exec(ctx, sql); err != nil {
									t.Error(err)
									return
								}
							}
						}
					default:
						t.Error("unexpected provider operation", request["method"])
						return
					}
					if err = conn.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"id": request["id"], "result": result})); err != nil {
						return
					}
				}
			}))
			defer server.Close()
			e.Provider = provider.New(config.Config{HistorySource: "ogmios", Public: config.Public{Network: "mainnet", NetworkMagic: 764824073}, KupoURL: server.URL, OgmiosURL: server.URL, ProviderAdmission: config.ProviderAdmission{Required: true, QueueWait: 5 * time.Second, SessionHold: time.Second, ReconnectGrace: 2 * time.Second}})
			e.Provider.ConfigureAdmission(one)
			result, err := e.ReplayCheck(ctx, 5000)
			if errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
				t.Fatalf("pool1 provider admission waited behind its own snapshot: %v", err)
			}
			if replayCalls.Load() != 1 {
				t.Fatalf("expected real SQL-admitted checkpoint authentication, got %d: %v", replayCalls.Load(), err)
			}
			if scenario == "valid" {
				if err != nil || store.Number(result, "chainSlot") != 5090 {
					t.Fatalf("valid one-slot replay: %v %v", result, err)
				}
			} else if err == nil || (!strings.Contains(err.Error(), "changed") && !strings.Contains(err.Error(), "coverage is incomplete")) {
				t.Fatalf("point changed during proof but snapshot accepted it: %v %v", result, err)
			}
			if one.Pool.Stat().AcquiredConns() != 0 || one.Pool.Stat().TotalConns() > 1 {
				t.Fatal("replay retained or multiplied SQL connections")
			}
		})
	}
}
