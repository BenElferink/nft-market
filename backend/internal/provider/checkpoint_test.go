package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
)

func TestMatchCheckpointRequiresPairedUnambiguousHeaders(t *testing.T) {
	hash := strings.Repeat("ab", 32)
	for _, tc := range []struct {
		slot, tag string
		valid     bool
	}{
		{"1234", hash, true}, {"1234", "\"" + hash + "\"", true}, {"1234", strings.ToUpper(hash), true},
		{"", hash, false}, {"0", hash, false}, {"-1", hash, false}, {"+1", hash, false}, {"1.0", hash, false}, {strings.Repeat("9", 30), hash, false}, {"1234", "", false}, {"1234", "W/\"" + hash + "\"", false}, {"1234", "\"\"" + hash + "\"\"", false},
	} {
		header := http.Header{}
		header.Set("X-Most-Recent-Checkpoint", tc.slot)
		header.Set("ETag", tc.tag)
		point, ok := matchCheckpoint(header)
		if ok != tc.valid || (ok && (point.Slot != 1234 || point.Hash != hash)) {
			t.Fatalf("wrong checkpoint %v %+v %v", tc, point, ok)
		}
	}
	for _, name := range []string{"ETag", "X-Most-Recent-Checkpoint"} {
		header := http.Header{}
		header.Set("X-Most-Recent-Checkpoint", "1234")
		header.Set("ETag", hash)
		header.Add(name, header.Get(name))
		if _, ok := matchCheckpoint(header); ok {
			t.Fatalf("accepted duplicate %s", name)
		}
	}
}

func TestEmptyBoundedMatchesAuthenticateHeaderAgainstOgmios(t *testing.T) {
	for _, wrong := range []bool{false, true} {
		t.Run(fmt.Sprint(wrong), func(t *testing.T) {
			hash := strings.Repeat("ab", 32)
			intersections := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/checkpoints" {
					w.WriteHeader(404)
					return
				}
				if strings.HasPrefix(r.URL.Path, "/matches/") {
					if !r.URL.Query().Has("created_after") || !r.URL.Query().Has("created_before") {
						t.Error("unbounded proof request")
					}
					w.Header().Set("X-Most-Recent-Checkpoint", "1234")
					w.Header().Set("ETag", "\""+hash+"\"")
					fmt.Fprint(w, "[]")
					return
				}
				if r.Header.Get("Upgrade") == "websocket" {
					socket, err := websocket.Accept(w, r, nil)
					if err != nil {
						return
					}
					defer socket.CloseNow()
					_, raw, err := socket.Read(r.Context())
					if err != nil {
						return
					}
					var request store.Document
					json.Unmarshal(raw, &request)
					point := map[string]any{"slot": 1234, "id": hash}
					if wrong {
						point["id"] = strings.Repeat("cd", 32)
					}
					intersections++
					socket.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": request["id"], "result": store.Document{"intersection": point}}))
					return
				}
				var rpc store.Document
				json.NewDecoder(r.Body).Decode(&rpc)
				answer := store.Document{"networkMagic": 764824073}
				if rpc["method"] == "queryNetwork/tip" {
					answer = store.Document{"slot": 30000, "id": hash}
				}
				fmt.Fprintf(w, `{"jsonrpc":"2.0","id":"backend","result":%s}`, store.JSON(answer))
			}))
			defer server.Close()
			client := New(config.Config{Public: config.Public{Network: "mainnet", NetworkMagic: 764824073}, KupoURL: server.URL, OgmiosURL: server.URL})
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			err := client.Verify(ctx, []string{"known-venue"})
			if (err != nil) != wrong || intersections != 1 {
				t.Fatalf("header bypassed authentication err=%v intersections=%d", err, intersections)
			}
			if wrong && !client.verifiedAt.IsZero() {
				t.Fatal("mismatched header proof cached")
			}
		})
	}
}

func TestCheckpointHeadersCannotAuthenticateInvalidMatchResponse(t *testing.T) {
	for _, body := range []string{"null", "{}", "[", "[] {}", `[{"transaction_id":"invalid","output_index":0,"value":{"coins":1}}}]`, strings.Repeat(" ", 8000001)} {
		t.Run(fmt.Sprint(len(body))+body[:min(5, len(body))], func(t *testing.T) {
			attemptedSocket := false
			hash := strings.Repeat("ab", 32)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/checkpoints" {
					w.WriteHeader(404)
					return
				}
				if strings.HasPrefix(r.URL.Path, "/matches/") {
					w.Header().Set("X-Most-Recent-Checkpoint", "1234")
					w.Header().Set("ETag", hash)
					fmt.Fprint(w, body)
					return
				}
				if r.Header.Get("Upgrade") == "websocket" {
					attemptedSocket = true
					w.WriteHeader(400)
					return
				}
				var rpc store.Document
				json.NewDecoder(r.Body).Decode(&rpc)
				answer := store.Document{"networkMagic": 764824073}
				if rpc["method"] == "queryNetwork/tip" {
					answer = store.Document{"slot": 30000, "id": hash}
				}
				fmt.Fprintf(w, `{"jsonrpc":"2.0","id":"backend","result":%s}`, store.JSON(answer))
			}))
			defer server.Close()
			client := New(config.Config{Public: config.Public{Network: "mainnet", NetworkMagic: 764824073}, KupoURL: server.URL, OgmiosURL: server.URL})
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if err := client.Verify(ctx, []string{"known-venue"}); err == nil || attemptedSocket || !client.verifiedAt.IsZero() {
				t.Fatalf("invalid body established proof err=%v socket=%t", err, attemptedSocket)
			}
		})
	}
}

func TestQuietVenueUsesBoundedUnspentPoint(t *testing.T) {
	for _, mode := range []string{"verified", "wrong-intersection", "future-point", "overflow"} {
		t.Run(mode, func(t *testing.T) {
			hash := strings.Repeat("ab", 32)
			queries := 0
			intersections := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/checkpoints" {
					w.WriteHeader(404)
					return
				}
				if strings.HasPrefix(r.URL.Path, "/matches/") {
					queries++
					q := r.URL.Query()
					if q.Get("created_before") != "17840" || strings.Contains(r.URL.Path, "*") {
						t.Error("unbounded or arbitrary proof query")
					}
					if !q.Has("unspent") {
						if q.Get("created_after") != "7840" {
							t.Error("recent window changed")
						}
						fmt.Fprint(w, "[]")
						return
					}
					if q.Get("created_after") != "1" || q.Get("order") != "most_recent_first" {
						t.Error("unspent bounds/order missing")
					}
					if mode == "overflow" {
						fmt.Fprint(w, strings.Repeat(" ", 8000001))
						return
					}
					slot := 1234
					if mode == "future-point" {
						slot = 19000
					}
					fmt.Fprintf(w, `[{"transaction_id":%q,"output_index":0,"value":{"coins":2000000,"assets":{}},"created_at":{"slot_no":%d,"header_hash":%q}}]`, strings.Repeat("cd", 32), slot, hash)
					return
				}
				if r.Header.Get("Upgrade") == "websocket" {
					socket, err := websocket.Accept(w, r, nil)
					if err != nil {
						return
					}
					defer socket.CloseNow()
					_, raw, err := socket.Read(r.Context())
					if err != nil {
						return
					}
					var request store.Document
					json.Unmarshal(raw, &request)
					intersections++
					point := store.Document{"slot": 1234, "id": hash}
					if mode == "wrong-intersection" {
						point["id"] = strings.Repeat("ef", 32)
					}
					socket.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": request["id"], "result": store.Document{"intersection": point}}))
					return
				}
				var rpc store.Document
				json.NewDecoder(r.Body).Decode(&rpc)
				answer := store.Document{"networkMagic": 764824073}
				if rpc["method"] == "queryNetwork/tip" {
					answer = store.Document{"slot": 20000, "id": hash}
				}
				fmt.Fprintf(w, `{"jsonrpc":"2.0","id":"backend","result":%s}`, store.JSON(answer))
			}))
			defer server.Close()
			client := New(config.Config{Public: config.Public{Network: "mainnet", NetworkMagic: 764824073}, KupoURL: server.URL, OgmiosURL: server.URL})
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			err := client.Verify(ctx, []string{"known-venue"})
			expectedIntersections := 0
			if mode == "verified" || mode == "wrong-intersection" {
				expectedIntersections = 1
			}
			if (err == nil) != (mode == "verified") || queries != 2 || intersections != expectedIntersections {
				t.Fatalf("quiet proof mode=%s err=%v queries=%d intersections=%d", mode, err, queries, intersections)
			}
			if mode != "verified" && !client.verifiedAt.IsZero() {
				t.Fatal("invalid quiet proof cached")
			}
		})
	}
}
