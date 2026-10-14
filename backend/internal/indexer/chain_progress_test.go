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

type byronCapture struct {
	Intersection store.Document   `json:"intersection"`
	NextBlocks   []store.Document `json:"nextBlocks"`
}

func TestCapturedMainnetByronBoundaries(t *testing.T) {
	var captured byronCapture
	fixture(t, "mainnet-byron-origin", &captured)
	p := chainProgress{Height: -1}
	for _, row := range captured.NextBlocks[1:] {
		b, err := ParseBlock(mapOf(row["block"]))
		if err != nil {
			t.Fatal(err)
		}
		if err = p.accept(b); err != nil {
			t.Fatal(err)
		}
		if b.EpochBoundary && b.Slot != -1 {
			t.Fatal("invented a boundary slot")
		}
	}
	if p.Height != 3 || p.Slot != 2 {
		t.Fatalf("unexpected progress %+v", p)
	}
	// A later EBB repeats consensus difficulty and has no slot. It cannot
	// reset the last ordinary slot or manufacture another ordinary height.
	ebb := store.Document{"era": "byron", "type": "ebb", "height": 3, "id": strings.Repeat("a", 64), "ancestor": p.Hash}
	b, err := ParseBlock(ebb)
	if err != nil {
		t.Fatal(err)
	}
	if err = p.accept(b); err != nil || p.Slot != 2 {
		t.Fatalf("later boundary %+v %v", p, err)
	}
	next := Block{Height: 4, Slot: 21600, Hash: strings.Repeat("b", 64), Ancestor: b.Hash}
	if err = p.accept(next); err != nil {
		t.Fatal(err)
	}
	for _, change := range []store.Document{
		{"era": "shelley"}, {"slot": 0}, {"transactions": []any{}}, {"height": -1}, {"ancestor": "bad"}, {"transactionCount": 0},
	} {
		poisoned := store.Document{}
		for k, v := range ebb {
			poisoned[k] = v
		}
		for k, v := range change {
			poisoned[k] = v
		}
		if _, err = ParseBlock(poisoned); err == nil {
			t.Fatalf("accepted malformed boundary %v", change)
		}
	}
	for _, bad := range []Block{
		{Height: 4, Slot: -1, Hash: strings.Repeat("c", 64), Ancestor: next.Hash, EpochBoundary: true},
		{Height: 5, Slot: 0, Hash: strings.Repeat("c", 64), Ancestor: next.Hash},
		{Height: 6, Slot: 21601, Hash: strings.Repeat("c", 64), Ancestor: next.Hash},
		{Height: 5, Slot: 21601, Hash: strings.Repeat("c", 64), Ancestor: strings.Repeat("d", 64)},
		{Height: 5, Slot: 21601, Hash: strings.Repeat("c", 64)},
	} {
		copy := p
		// The first case is a valid later boundary; test a repeated one instead.
		if bad.EpochBoundary {
			copy.boundary = true
		}
		if err = copy.accept(bad); err == nil {
			t.Fatalf("accepted discontinuity %+v", bad)
		}
	}
}

func TestDiscoveryPersistsOrdinaryMainnetPointAcrossBoundaries(t *testing.T) {
	e := integrationEngine(t)
	var captured byronCapture
	fixture(t, "mainnet-byron-origin", &captured)
	responses := append([]store.Document{}, captured.NextBlocks...)
	last := mapOf(responses[len(responses)-1]["block"])
	boundary := store.Document{"era": "byron", "type": "ebb", "height": 3, "id": strings.Repeat("a", 64), "ancestor": last["id"]}
	tip := store.Document{"slot": 200000000}
	responses = append(responses, store.Document{"direction": "forward", "block": boundary, "tip": tip})
	unstable := store.Document{"height": 4, "slot": 200000000, "id": strings.Repeat("b", 64), "ancestor": boundary["id"], "transactions": []any{}}
	responses = append(responses, store.Document{"direction": "forward", "block": unstable, "tip": tip})
	pulls := 0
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
			var q store.Document
			if json.Unmarshal(raw, &q) != nil {
				return
			}
			var answer store.Document
			if q["method"] == "findIntersection" {
				params := mapOf(q["params"])
				points, _ := params["points"].([]any)
				if len(points) != 1 {
					t.Error("unexpected intersection points")
					return
				}
				if pulls == 0 {
					if points[0] != "origin" {
						t.Error("fresh discovery did not intersect origin")
					}
					answer = captured.Intersection
				} else {
					point := mapOf(points[0])
					if store.Number(point, "slot") != 2 || store.String(point, "id") != store.String(last, "id") {
						t.Errorf("saved EBB invented point %v", point)
					}
					answer = store.Document{"intersection": point, "tip": tip}
				}
				pulls++
			} else if q["method"] == "nextBlock" {
				if pulls == 1 {
					answer = responses[0]
					responses = responses[1:]
				} else {
					if len(responses) == 0 {
						answer = store.Document{"direction": "forward", "block": boundary, "tip": tip}
						responses = append(responses, store.Document{"direction": "forward", "block": unstable, "tip": tip})
					} else {
						answer = responses[0]
						responses = responses[1:]
					}
				}
			} else {
				t.Errorf("unexpected method %v", q["method"])
				return
			}
			if err = socket.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": q["id"], "result": answer})); err != nil {
				return
			}
		}
	}))
	defer server.Close()
	e.Provider.Config.OgmiosURL = server.URL
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for i := 0; i < 2; i++ {
		if err := e.Process(ctx, claimWork(t, e, Work{Kind: "chain-discover"})); err != nil {
			t.Fatal(err)
		}
		var height, slot int64
		var hash string
		if err := e.DB.Pool.QueryRow(ctx, `SELECT height,slot,block_hash FROM block_cursors`).Scan(&height, &slot, &hash); err != nil || height != 3 || slot != 2 || hash != store.String(last, "id") {
			t.Fatalf("cursor %d/%d/%s err=%v", height, slot, hash, err)
		}
	}
}

func TestDiscoveryRollbackDiscardsForwardPrefix(t *testing.T) {
	for _, ordinary := range []bool{false, true} {
		t.Run(fmt.Sprintf("ordinary=%t", ordinary), func(t *testing.T) {
			e := integrationEngine(t)
			var captured byronCapture
			fixture(t, "mainnet-byron-origin", &captured)
			rows := append([]store.Document{}, captured.NextBlocks[:2]...)
			if ordinary {
				rows = append(rows, captured.NextBlocks[2])
			}
			rows = append(rows, captured.NextBlocks[0]) // backward origin after forward data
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
					var q store.Document
					if json.Unmarshal(raw, &q) != nil {
						return
					}
					answer := captured.Intersection
					if q["method"] == "nextBlock" {
						answer = rows[0]
						rows = rows[1:]
					}
					if socket.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": q["id"], "result": answer})) != nil {
						return
					}
				}
			}))
			defer server.Close()
			e.Provider.Config.OgmiosURL = server.URL
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			err := e.Process(ctx, claimWork(t, e, Work{Kind: "chain-discover"}))
			if err == nil || !strings.Contains(err.Error(), "rollback") {
				t.Fatalf("rollback accepted: %v", err)
			}
			var cursors, runs int
			if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM block_cursors),(SELECT count(*) FROM pipeline_runs)`).Scan(&cursors, &runs); err != nil || cursors+runs != 0 {
				t.Fatalf("failed pull committed prefix %d %d %v", cursors, runs, err)
			}
		})
	}
}
