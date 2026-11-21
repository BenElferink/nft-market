package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/evidence"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
)

// provenOpenFixture serves the independent Ogmios proof (counting every call)
// and an executable bridge that logs each protocol operation it receives.
func provenOpenFixture(t *testing.T, wrongIntersection bool) (*AdderSource, *int32, func() string) {
	t.Helper()
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
			atomic.AddInt32(&calls, 1)
			var q store.Document
			if json.Unmarshal(raw, &q) != nil {
				return
			}
			var result any
			switch q["method"] {
			case "queryNetwork/genesisConfiguration":
				result = store.Document{"networkMagic": int64(764824073)}
			case "findIntersection":
				point := q["params"].(map[string]any)["points"].([]any)[0]
				if wrongIntersection {
					point = "origin"
				}
				result = store.Document{"intersection": point}
			default:
				return
			}
			if conn.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": q["id"], "result": result})) != nil {
				return
			}
		}
	}))
	t.Cleanup(server.Close)
	dir := t.TempDir()
	log := filepath.Join(dir, "ops.log")
	script := "#!/bin/sh\nwhile IFS= read -r row; do\ncase \"$row\" in\n*'\"op\":\"verify\"'*) echo verify >> '" + log + "'; printf '%s\\n' '{\"ok\":true}' ;;\n*'\"op\":\"open\"'*) echo open >> '" + log + "'; printf '%s\\n' '{\"ok\":true}' ;;\nesac\ndone\n"
	path := filepath.Join(dir, "bridge")
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	c := New(config.Config{HistorySource: "adder", Public: config.Public{Network: "mainnet", NetworkMagic: 764824073}, OgmiosURL: server.URL, UTxORPCURL: "https://utxorpc.fixture", UTxORPCKeyHeader: "dmtr-api-key", AdderBridgePath: path, UTxORPCOriginalCBOR: true, UTxORPCMeteringVerified: true})
	source, err := NewConfiguredChainSource(c)
	if err != nil {
		t.Fatal(err)
	}
	return source.(*AdderSource), &calls, func() string { b, _ := os.ReadFile(log); return string(b) }
}

func provenCheckpoint() Checkpoint {
	return Checkpoint{Network: "mainnet", WatchHash: strings.Repeat("a", 64), SchemaVersion: evidence.SchemaVersion, Point: &Point{Slot: 1000, Hash: strings.Repeat("b", 64)}, Height: 50, CoveredSlot: 1000, Fence: Fence{JobID: "fixture", Token: 1}}
}

func deepProof(cp Checkpoint) CheckpointProof {
	return CheckpointProof{Point: *cp.Point, Height: cp.Height, Tip: Point{Slot: cp.Point.Slot + ImmutableSlots, Hash: strings.Repeat("c", 64)}}
}

func openProvenForTest(t *testing.T, source *AdderSource, cp Checkpoint, proof CheckpointProof) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	stream, err := source.OpenProven(ctx, cp, proof)
	if stream != nil {
		if closeErr := stream.Close(); closeErr != nil {
			t.Error("close:", closeErr)
		}
	}
	return err
}

func TestNativeOpenProvenSkipsOnlyCheckpointProof(t *testing.T) {
	source, calls, ops := provenOpenFixture(t, false)
	cp := provenCheckpoint()
	if err := openProvenForTest(t, source, cp, deepProof(cp)); err != nil {
		t.Fatal(err)
	}
	if n := atomic.LoadInt32(calls); n != 0 {
		t.Fatalf("immutable proven open made %d Ogmios calls", n)
	}
	if got := ops(); got != "verify\nopen\n" {
		t.Fatalf("bridge verification and open must still run, got %q", got)
	}
}

func TestNativeOpenProvenFallsBackOnMismatchedOrShallowProof(t *testing.T) {
	cases := []struct {
		name  string
		build func(cp Checkpoint) (Checkpoint, CheckpointProof)
	}{
		{"hash", func(cp Checkpoint) (Checkpoint, CheckpointProof) {
			p := deepProof(cp)
			p.Point.Hash = strings.Repeat("d", 64)
			return cp, p
		}},
		{"slot", func(cp Checkpoint) (Checkpoint, CheckpointProof) {
			p := deepProof(cp)
			p.Point.Slot++
			return cp, p
		}},
		{"height", func(cp Checkpoint) (Checkpoint, CheckpointProof) {
			p := deepProof(cp)
			p.Height++
			return cp, p
		}},
		{"shallow", func(cp Checkpoint) (Checkpoint, CheckpointProof) {
			p := deepProof(cp)
			p.Tip.Slot-- // tip - slot = 129599
			return cp, p
		}},
		{"origin", func(cp Checkpoint) (Checkpoint, CheckpointProof) {
			p := deepProof(cp)
			cp.Point, cp.Height, cp.CoveredSlot = nil, -1, 0
			return cp, p
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name+"/full proof runs", func(t *testing.T) {
			source, calls, ops := provenOpenFixture(t, false)
			cp, proof := tc.build(provenCheckpoint())
			if err := openProvenForTest(t, source, cp, proof); err != nil {
				t.Fatal(err)
			}
			if n := atomic.LoadInt32(calls); n < 2 {
				t.Fatalf("expected the full proof's Ogmios calls, got %d", n)
			}
			if got := ops(); got != "verify\nopen\n" {
				t.Fatalf("bridge ops %q", got)
			}
		})
		if tc.name == "origin" {
			continue // an origin checkpoint has no point to contradict
		}
		t.Run(tc.name+"/contradiction", func(t *testing.T) {
			source, calls, _ := provenOpenFixture(t, true)
			cp, proof := tc.build(provenCheckpoint())
			err := openProvenForTest(t, source, cp, proof)
			if !errors.Is(err, ErrChainCheckpointContradiction) {
				t.Fatalf("want contradiction, got %v", err)
			}
			if atomic.LoadInt32(calls) < 2 {
				t.Fatal("full proof did not run")
			}
		})
	}
}
