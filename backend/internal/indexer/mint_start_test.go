package indexer

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
)

func TestMainnetNativeAssetStartAuthenticatesAndPreservesEveryMintRefresh(t *testing.T) {
	for _, mode := range []string{"authenticated", "wrong intersection", "rollback", "already native", "gap above stability"} {
		t.Run(mode, func(t *testing.T) {
			e := integrationEngine(t)
			e.mintStart = nativeAssetStart("mainnet")
			start := *e.mintStart
			saved := Block{Height: start.Height - 1, Slot: start.Slot - 20, Hash: strings.Repeat("1", 64)}
			if mode == "already native" {
				saved.Height = start.Height + 10
				saved.Slot = start.Slot + 1000
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO block_cursors(chain,height,slot,block_hash,updated_at) VALUES('cardano',$1,$2,$3,1)`, saved.Height, saved.Slot, saved.Hash); err != nil {
				t.Fatal(err)
			}
			policy := strings.Repeat("a", 56)
			pull := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				socket, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer socket.CloseNow()
				for {
					_, raw, err := socket.Read(r.Context())
					if err != nil {
						return
					}
					var request store.Document
					if json.Unmarshal(raw, &request) != nil {
						return
					}
					var result store.Document
					tip := store.Document{"slot": start.Slot + 100000}
					if request["method"] == "findIntersection" {
						points := mapOf(request["params"])["points"].([]any)
						point := mapOf(points[0])
						want := start
						if mode == "already native" {
							want = saved
						}
						if store.Number(point, "slot") != want.Slot || store.String(point, "id") != want.Hash {
							t.Error("wrong start point", point)
							return
						}
						if mode == "wrong intersection" {
							point = store.Document{"slot": start.Slot, "id": strings.Repeat("f", 64)}
						}
						result = store.Document{"intersection": point, "tip": tip}
					} else {
						pull++
						if mode == "already native" || pull == 4 {
							height, ancestor := start.Height+3, strings.Repeat("3", 64)
							if mode == "already native" {
								height, ancestor = saved.Height+1, saved.Hash
							}
							if mode == "gap above stability" {
								ancestor = strings.Repeat("f", 64)
							}
							result = store.Document{"direction": "forward", "tip": tip, "block": store.Document{"height": height, "slot": start.Slot + 100000, "id": strings.Repeat("4", 64), "ancestor": ancestor, "transactions": []any{}}}
						} else if pull == 1 {
							result = store.Document{"direction": "backward", "point": store.Document{"slot": start.Slot, "id": start.Hash}, "tip": tip}
						} else if mode == "rollback" && pull == 3 {
							result = store.Document{"direction": "backward", "point": "origin", "tip": tip}
						} else {
							assets := store.Document{"01": "1", "02": "-1", "000643b003": "1", "000de14003": "1", "0014df1003": "1", "001bc28003": "1"}
							ancestor := start.Hash
							if pull == 3 {
								ancestor = strings.Repeat("2", 64)
								assets = store.Document{"01": "1"}
							}
							result = store.Document{"direction": "forward", "tip": tip, "block": store.Document{"height": start.Height + int64(pull) - 1, "slot": start.Slot + int64(pull), "id": strings.Repeat(fmt.Sprint(pull), 64), "ancestor": ancestor, "transactions": []any{store.Document{"id": strings.Repeat("b", 64), "mint": store.Document{policy: assets}}}}}
						}
					}
					if socket.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": request["id"], "result": result})) != nil {
						return
					}
				}
			}))
			defer server.Close()
			e.Provider.Config.OgmiosURL = server.URL
			err := e.Process(ctx, claimWork(t, e, Work{Kind: "chain-discover"}))
			wantErr := mode == "wrong intersection" || mode == "rollback" || mode == "gap above stability"
			if (err != nil) != wantErr {
				t.Fatalf("%s: %v", mode, err)
			}
			var height, slot int64
			var hash string
			if err = e.DB.Pool.QueryRow(ctx, `SELECT height,slot,block_hash FROM block_cursors`).Scan(&height, &slot, &hash); err != nil {
				t.Fatal(err)
			}
			if wantErr || mode == "already native" {
				if height != saved.Height || slot != saved.Slot || hash != saved.Hash {
					t.Fatal("failed/normal resume changed saved cursor")
				}
				return
			}
			if height != start.Height+2 || slot != start.Slot+3 || hash != strings.Repeat("3", 64) {
				t.Fatalf("wrong post-Mary cursor %d/%d/%s", height, slot, hash)
			}
			var jobs, distinct int
			if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*),count(DISTINCT payload->>'unit') FROM indexer_jobs WHERE payload->>'kind'='sync-asset'`).Scan(&jobs, &distinct); err != nil || jobs != 7 || distinct != 6 {
				t.Fatalf("mint/burn/remint/CIP-68 refresh lost: %d/%d %v", jobs, distinct, err)
			}
		})
	}
	for _, network := range []string{"preprod", "preview", "unknown"} {
		if nativeAssetStart(network) != nil {
			t.Fatal("test network origin changed", network)
		}
	}
}
