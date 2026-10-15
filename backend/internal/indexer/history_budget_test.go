package indexer

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
)

func TestHistoryPullByteBudgetCommitsBoundedPrefixAndResumesExactly(t *testing.T) {
	e := integrationEngine(t)
	e.Provider.Config.HistorySource = "ogmios"
	seedHistoryCursor(t, e, 100)
	var pulls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		height, slot, hash := int64(1), int64(100), strings.Repeat("e", 64)
		for {
			_, raw, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var q store.Document
			if json.Unmarshal(raw, &q) != nil {
				return
			}
			var result store.Document
			if q["method"] == "findIntersection" {
				point := mapOf(mapOf(q["params"])["points"].([]any)[0])
				slot = store.Number(point, "slot")
				hash = store.String(point, "id")
				height = slot / 100
				result = store.Document{"intersection": point}
			} else {
				pulls.Add(1)
				next := fmt.Sprintf("%064x", height+1)
				result = store.Document{"direction": "forward", "tip": store.Document{"slot": 10000}, "block": store.Document{"height": height + 1, "slot": slot + 100, "id": next, "ancestor": hash, "transactions": []any{historyRawTx(fmt.Sprintf("%064x", height+100), []any{}, []any{}, nil)}}}
				// Large retained transaction data without minting must still hit the byte
				// budget; a block-count-only cap would accumulate thousands of these.
				mapOf(result["block"])["transactions"].([]any)[0].(map[string]any)["padding"] = strings.Repeat("x", HistoryPullBytes/2)
				height++
				slot += 100
				hash = next
			}
			if conn.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": q["id"], "result": result})) != nil {
				return
			}
		}
	}))
	defer server.Close()
	e.Provider.Config.OgmiosURL = server.URL
	for _, want := range []int64{200, 300} {
		if err := e.Process(context.Background(), claimWork(t, e, Work{Kind: "chain-discover"})); err != nil {
			t.Fatal(err)
		}
		var slot, covered int64
		var hash string
		if err := e.DB.Pool.QueryRow(context.Background(), `SELECT slot,covered_slot,block_hash FROM chain_history_cursor`).Scan(&slot, &covered, &hash); err != nil || slot != want || covered != want || hash != fmt.Sprintf("%064x", want/100) {
			t.Fatal(slot, covered, hash, err)
		}
	}
	if pulls.Load() != 4 {
		t.Fatal("unbounded pulls", pulls.Load())
	}
}
