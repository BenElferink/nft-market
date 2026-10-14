package indexer

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
)

// Existing fixtures model synchronized Kupo/Ogmios. Add real WebSocket
// intersections and response watermarks without hiding the scenario's HTTP
// errors or affecting its match-query counters. Lag/fork tests use explicit
// provider fixtures instead of this synchronized wrapper.
func checkpointTransport(t *testing.T, next http.RoundTripper, indexed ...int64) http.RoundTripper {
	t.Helper()
	var slot atomic.Int64
	if len(indexed) > 0 {
		slot.Store(indexed[0])
	}
	hash := strings.Repeat("e", 64)
	ws := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer conn.CloseNow()
		for {
			_, b, err := conn.Read(r.Context())
			if err != nil {
				return
			}
			var q struct {
				ID     any    `json:"id"`
				Method string `json:"method"`
				Params struct {
					Points []provider.Point `json:"points"`
				} `json:"params"`
			}
			// Ogmios uses id, whereas Kupo names the same hash header_hash.
			var raw store.Document
			if json.Unmarshal(b, &q) != nil || json.Unmarshal(b, &raw) != nil {
				return
			}
			params := mapOf(raw["params"])
			points, _ := params["points"].([]any)
			result := store.Document{}
			if q.Method == "findIntersection" && len(points) == 1 {
				p := mapOf(points[0])
				if store.Number(p, "slot") == slot.Load() && store.String(p, "id") == hash {
					result["intersection"] = p
				}
			}
			if err = conn.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": q.ID, "result": result})); err != nil {
				return
			}
		}
	}))
	t.Cleanup(ws.Close)
	wsURL, _ := url.Parse(ws.URL)
	return mockUpstreams(func(r *http.Request) (*http.Response, error) {
		if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			copy := r.Clone(r.Context())
			copy.URL.Scheme, copy.URL.Host = wsURL.Scheme, wsURL.Host
			return http.DefaultTransport.RoundTrip(copy)
		}
		if r.URL.Path == "/checkpoints" {
			return upstreamJSON([]provider.Point{{Slot: slot.Load(), Hash: hash}}), nil
		}
		resp, err := next.RoundTrip(r)
		if err != nil || resp == nil {
			return resp, err
		}
		if r.URL.Host == "ogmios.fixture" && resp.StatusCode == 200 {
			b, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			if err != nil {
				return nil, err
			}
			resp.Body = io.NopCloser(bytes.NewReader(b))
			var d store.Document
			if json.Unmarshal(b, &d) == nil {
				if n := store.Number(mapOf(d["result"]), "slot"); n > 0 && len(indexed) == 0 {
					slot.Store(n)
				}
			}
		}
		if strings.HasPrefix(r.URL.Path, "/matches/") && slot.Load() > 0 {
			if resp.Header == nil {
				resp.Header = make(http.Header)
			}
			if resp.Header.Get("X-Most-Recent-Checkpoint") == "" {
				resp.Header.Set("X-Most-Recent-Checkpoint", strconv.FormatInt(slot.Load(), 10))
			}
			if resp.Header.Get("ETag") == "" {
				resp.Header.Set("ETag", hash)
			}
		}
		return resp, nil
	})
}
