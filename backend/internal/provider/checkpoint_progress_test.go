package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
)

func TestIndexedProgressRequiresFreshAuthenticatedResponse(t *testing.T) {
	for _, scenario := range []string{"checkpoints", "header-fallback", "behind", "missing-headers", "wrong-fork", "invalid-json", "upstream-failure"} {
		t.Run(scenario, func(t *testing.T) {
			hash := strings.Repeat("a", 64)
			var indexed atomic.Int64
			indexed.Store(5000)
			var intersections atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
					conn, err := websocket.Accept(w, r, nil)
					if err != nil {
						return
					}
					defer conn.CloseNow()
					_, b, err := conn.Read(r.Context())
					if err != nil {
						return
					}
					var q store.Document
					json.Unmarshal(b, &q)
					intersections.Add(1)
					point := store.Document{"slot": indexed.Load(), "id": hash}
					if scenario == "wrong-fork" {
						point["id"] = strings.Repeat("b", 64)
					}
					conn.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": q["id"], "result": store.Document{"intersection": point}}))
					return
				}
				switch r.URL.Path {
				case "/checkpoints":
					if scenario == "header-fallback" {
						http.NotFound(w, r)
						return
					}
					json.NewEncoder(w).Encode([]Point{{Slot: indexed.Load(), Hash: hash}})
				case "/":
					json.NewEncoder(w).Encode(store.Document{"jsonrpc": "2.0", "id": "backend", "result": store.Document{"slot": 10000}})
				default:
					if scenario == "upstream-failure" {
						w.WriteHeader(503)
						return
					}
					if scenario != "missing-headers" {
						w.Header().Set("X-Most-Recent-Checkpoint", strconv.FormatInt(indexed.Load(), 10))
						w.Header().Set("ETag", hash)
					}
					if scenario == "invalid-json" {
						w.Write([]byte(`{}`))
						return
					}
					w.Write([]byte(`[]`))
				}
			}))
			defer server.Close()
			c := New(config.Config{KupoURL: server.URL, OgmiosURL: server.URL})
			c.verifiedAt = time.Now()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if scenario == "checkpoints" || scenario == "header-fallback" {
				for _, slot := range []int64{5000, 6000} {
					indexed.Store(slot)
					got, err := c.IndexedTip(ctx, []string{"known-venue"})
					if err != nil || got != slot {
						t.Fatalf("cached/stale tip: %d %v", got, err)
					}
				}
				if intersections.Load() != 2 {
					t.Fatal("fresh points were not authenticated")
				}
				return
			}
			through := int64(4000)
			if scenario == "behind" {
				through = 6000
			}
			rows, err := c.MatchesThrough(ctx, "known-venue", url.Values{"created_before": {strconv.FormatInt(through, 10)}}, through)
			if err == nil || rows != nil {
				t.Fatalf("unproven progress accepted: %s %v %v", scenario, rows, err)
			}
			if (scenario == "behind" || scenario == "missing-headers") && !errors.Is(err, ErrIndexBehind) {
				t.Fatalf("incorrect retry classification: %v", err)
			}
		})
	}
}
