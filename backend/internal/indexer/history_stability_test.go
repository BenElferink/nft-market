package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
)

// This is an explicit synthetic independent node, never native proof. Its
// head is distinct from the candidate and its accepted endpoint is exact.
func installNativeStabilityPeer(t *testing.T, e *Engine, point provider.Point, stream *recordingNativeStream, outcome ...string) *atomic.Int32 {
	t.Helper()
	closed := make(chan struct{})
	prior := stream.onClose
	stream.onClose = func() {
		if prior != nil {
			prior()
		}
		close(closed)
	}
	calls := &atomic.Int32{}
	mode := "valid"
	if len(outcome) > 0 {
		mode = outcome[0]
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-closed:
		default:
			t.Error("final proof opened before source close")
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
			var q store.Document
			if json.Unmarshal(raw, &q) != nil {
				t.Error("invalid request")
				return
			}
			calls.Add(1)
			var result any
			switch q["method"] {
			case "queryNetwork/genesisConfiguration":
				result = store.Document{"networkMagic": 764824073}
			case "findIntersection":
				p := q["params"].(map[string]any)["points"].([]any)[0].(map[string]any)
				if store.Number(p, "slot") != point.Slot || store.String(p, "id") != point.Hash {
					t.Error("proof did not bind final candidate")
					return
				}
				if mode == "unavailable" {
					return
				}
				intersection := any(store.Document{"slot": point.Slot, "id": point.Hash})
				if mode == "rejected" {
					intersection = "origin"
				}
				result = store.Document{"intersection": intersection, "tip": store.Document{"slot": point.Slot + StabilitySlots, "id": strings.Repeat("c", 64)}}
			default:
				t.Error("unexpected provider fallback/request", q["method"])
				return
			}
			if conn.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": q["id"], "result": result})) != nil {
				return
			}
		}
	}))
	t.Cleanup(server.Close)
	e.Provider.Config.OgmiosURL = server.URL
	e.Provider.Config.Public.NetworkMagic = 764824073
	return calls
}

func TestNativeFinalProofFailureNeverFallsBackOrCommits(t *testing.T) {
	for _, mode := range []string{"rejected", "unavailable"} {
		t.Run(mode, func(t *testing.T) {
			e := integrationEngine(t)
			e.Provider.Config.HistorySource = "adder"
			e.WorkerStatus = &WorkerStatus{}
			o, b, _ := syntheticNativeFixture(t, false)
			seedNativeCursor(t, e, b)
			stream := &recordingNativeStream{nativeFixtureStream: nativeFixtureStream{events: []provider.ChainEvent{{Direction: provider.ChainForward, Block: &o, Tip: o.Point}}, terminal: provider.ErrChainSourceYield}}
			e.ChainSource = &recordingNativeSource{stream: stream}
			calls := installNativeStabilityPeer(t, e, o.Point, stream, mode)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			err := e.Process(ctx, claimWork(t, e, Work{Kind: "chain-discover"}))
			if e.WorkerStatus.chainTip.Load() != nil {
				t.Fatal("failed proof published a live tip")
			}
			if err == nil || errors.Is(err, provider.ErrChainSourceUnavailable) || errors.Is(err, provider.ErrChainCheckpointContradiction) || len(stream.acks) != 0 || calls.Load() != 2 {
				t.Fatal("unsafe final proof failure", err, len(stream.acks), calls.Load())
			}
			if _, ok := provider.AdmissionRetryDelay(err); !ok {
				t.Fatal("transient candidate failure consumed poison budget", err)
			}
			var height int64
			var effects int
			if err := e.DB.Pool.QueryRow(ctx, `SELECT height,(SELECT count(*) FROM chain_history_transactions)+(SELECT count(*) FROM evidence_archive_outbox) FROM chain_history_cursor`).Scan(&height, &effects); err != nil || height != b.Height-1 || effects != 0 {
				t.Fatal("failed proof changed SQL", height, effects, err)
			}
		})
	}
}

func TestNativeIndependentStabilitySelection(t *testing.T) {
	cp := provider.Checkpoint{Height: 1, Point: &provider.Point{Slot: 100, Hash: strings.Repeat("a", 64)}, CoveredSlot: 100}
	for _, tc := range []struct {
		name    string
		cutoff  int64
		slots   []int64
		want    int
		atTip   bool
		invalid bool
	}{
		{"exact-2160", 200, []int64{200}, 1, false, false},
		{"2159-unconfirmed", 199, []int64{200}, 0, true, false},
		{"prefix-and-lookahead", 250, []int64{200, 300}, 1, true, false},
		{"empty-interval-lookahead", 150, []int64{200}, 0, true, false},
		{"bounded-all-stable", 400, []int64{200, 300}, 2, false, false},
		{"head-behind-coverage", 99, []int64{200}, 0, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidate := historyPull{stop: "bound"}
			for i, s := range tc.slots {
				candidate.blocks = append(candidate.blocks, Block{Height: int64(i + 2), Slot: s})
			}
			got, err := selectStableNative(candidate, cp, provider.Point{Slot: tc.cutoff + StabilitySlots, Hash: strings.Repeat("b", 64)})
			if tc.invalid {
				if !errors.Is(err, provider.ErrChainSourceEvidence) {
					t.Fatal(err)
				}
				return
			}
			if err != nil || len(got.blocks) != tc.want || got.atTip != tc.atTip || got.atTip && got.stableThrough != tc.cutoff {
				t.Fatal(got, err)
			}
		})
	}
}

func TestNativeNoCandidateOrFailedCloseCannotProveCoverage(t *testing.T) {
	o, b, _ := syntheticNativeFixture(t, false)
	for _, kind := range []string{"empty", "bootstrap-only", "duplicate-only", "close-failed", "covered-interval"} {
		t.Run(kind, func(t *testing.T) {
			cp := provider.Checkpoint{Network: "mainnet", Height: b.Height - 1, Point: &provider.Point{Slot: b.Slot - 1, Hash: b.Ancestor}, CoveredSlot: b.Slot - 1}
			stream := &recordingNativeStream{nativeFixtureStream: nativeFixtureStream{terminal: provider.ErrChainSourceYield}}
			var initial []Block
			switch kind {
			case "bootstrap-only":
				initial = []Block{{Height: cp.Height, Slot: cp.Point.Slot, Hash: cp.Point.Hash}}
			case "duplicate-only":
				cp.Height = b.Height
				cp.Point = &o.Point
				cp.CoveredSlot = b.Slot
				stream.events = []provider.ChainEvent{{Direction: provider.ChainForward, Block: &o, Tip: o.Point}}
			case "close-failed", "covered-interval":
				stream.events = []provider.ChainEvent{{Direction: provider.ChainForward, Block: &o, Tip: o.Point}}
				if kind == "close-failed" {
					stream.closeErr = errors.New("fixture close failed")
				} else {
					cp.CoveredSlot = b.Slot + 10
				}
			}
			e := &Engine{Provider: &provider.Client{}, ChainSource: &recordingNativeSource{stream: stream}}
			calls := installNativeStabilityPeer(t, e, o.Point, stream)
			pull, handle, err := e.pullChainSource(context.Background(), cp, initial)
			if err == nil || handle != nil || len(pull.blocks) != 0 || pull.atTip || calls.Load() != 0 || !stream.closed {
				t.Fatal("noncandidate/failed close escaped", pull, err, calls.Load())
			}
			if kind == "covered-interval" && !errors.Is(err, provider.ErrChainCheckpointContradiction) {
				t.Fatal("already covered history not fenced", err)
			}
		})
	}
}
