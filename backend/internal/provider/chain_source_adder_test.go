package provider

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/evidence"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger"
	"github.com/blinklabs-io/gouroboros/protocol/blockfetch"
	"github.com/coder/websocket"
)

func chainSourceFixture(t *testing.T) ([]byte, ledger.Block) {
	t.Helper()
	raw, err := os.ReadFile("../evidence/testdata/conway_block.hex")
	if err != nil {
		t.Fatal(err)
	}
	wire, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	b, err := ledger.NewBlockFromCbor(ledger.BlockTypeConway, wire)
	if err != nil {
		t.Fatal(err)
	}
	wrapped, err := cbor.Encode(blockfetch.WrappedBlock{Type: ledger.BlockTypeConway, RawBlock: wire})
	if err != nil {
		t.Fatal(err)
	}
	return wrapped, b
}

func TestNativeChainFrameUndoRetainsPostActionAncestor(t *testing.T) {
	wire, b := chainSourceFixture(t)
	for _, kind := range []string{"apply", "undo", "reset", "removed-header", "missing-bytes", "unwrapped", "suffix", "missing-tip", "tip-hash-slot", "tip-slot-hash", "reset-tip"} {
		t.Run(kind, func(t *testing.T) {
			tip := &Point{Slot: int64(b.SlotNumber()), Hash: b.Hash().String()}
			f := bridgeFrame{OK: true, Action: "apply", Native: wire, Tip: tip}
			switch kind {
			case "undo":
				f.Action = "undo"
				f.Tip = &Point{Slot: int64(b.SlotNumber()) - 1, Hash: b.PrevHash().String()}
			case "reset":
				f.Action = "reset"
				f.Reset = &Point{Slot: 1, Hash: strings.Repeat("a", 64)}
			case "removed-header":
				f.Action = "undo"
			case "missing-bytes":
				f.Native = nil
			case "unwrapped":
				f.Native = b.Cbor()
			case "suffix":
				f.Native = append(bytes.Clone(wire), 0)
			case "missing-tip":
				f.Tip = nil
			case "tip-hash-slot":
				f.Tip.Slot++
			case "tip-slot-hash":
				f.Tip.Hash = strings.Repeat("d", 64)
			case "reset-tip":
				f.Action = "reset"
				f.Reset = &Point{Slot: f.Tip.Slot + 1, Hash: f.Tip.Hash}
			}
			e, err := decodeNativeFrame(f, "mainnet")
			if kind != "apply" && kind != "undo" && kind != "reset" {
				if !errors.Is(err, ErrChainSourceEvidence) {
					t.Fatal(e, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if e.Tip != *f.Tip {
				t.Fatal("post-action tip discarded")
			}
			if kind == "undo" && (e.RollbackTo == nil || e.RollbackTo.Hash != b.PrevHash().String() || e.RollbackTo.Hash == b.Hash().String()) {
				t.Fatal("removed block installed as checkpoint", e)
			}
			if kind == "reset" && (e.RollbackTo == nil || *e.RollbackTo != *f.Reset) {
				t.Fatal("reset point changed", e)
			}
			if kind == "apply" && (e.Block == nil || !bytes.Equal(e.Block.Original.CBOR, b.Cbor())) {
				t.Fatal("block bytes changed")
			}
		})
	}
}

func TestNativeAcknowledgementBindsDeliveredProgressAndFence(t *testing.T) {
	cp := Checkpoint{Network: "mainnet", WatchHash: strings.Repeat("a", 64), SchemaVersion: evidence.SchemaVersion, Point: &Point{Slot: 1, Hash: strings.Repeat("b", 64)}, Height: 1, CoveredSlot: 1, Fence: Fence{JobID: "fixture", Token: 1}}
	for _, kind := range []string{"valid", "skip", "regress", "wrong-fence", "wrong-watch", "wrong-network", "unknown-point"} {
		t.Run(kind, func(t *testing.T) {
			point := Point{Slot: 2, Hash: strings.Repeat("c", 64)}
			s := &adderStream{initial: cp, delivered: map[Point]int64{point: 2}}
			ack := cp
			ack.Point = &point
			ack.Height = 2
			ack.CoveredSlot = 2
			switch kind {
			case "skip":
				ack.Height = 3
			case "regress":
				ack.Height = 0
			case "wrong-fence":
				ack.Fence.Token++
			case "wrong-watch":
				ack.WatchHash = strings.Repeat("d", 64)
			case "wrong-network":
				ack.Network = "preview"
			case "unknown-point":
				point.Hash = strings.Repeat("e", 64)
			}
			err := s.Acknowledge(context.Background(), ack)
			if kind == "valid" {
				if err != nil {
					t.Fatal(err)
				}
				if s.Acknowledge(context.Background(), ack) == nil {
					t.Fatal("duplicate ACK admitted")
				}
			} else if err == nil {
				t.Fatal("invalid ACK admitted")
			}
		})
	}
}

func TestNativeBridgeFramePreservesOriginalBytes(t *testing.T) {
	wire, b := chainSourceFixture(t)
	f := bridgeFrame{OK: true, Action: "apply", Native: wire, Tip: &Point{Slot: int64(b.SlotNumber()), Hash: b.Hash().String()}}
	raw, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	var copy bridgeFrame
	if err = json.Unmarshal(raw, &copy); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(copy.Native, wire) {
		t.Fatal("bridge byte identity lost")
	}
	if _, err = decodeNativeFrame(copy, "mainnet"); err != nil {
		t.Fatal(err)
	}
	s := &adderStream{deadline: time.Now().Add(100 * time.Millisecond)}
	if _, err = s.Next(context.Background()); !errors.Is(err, ErrChainSourceYield) {
		t.Fatal("admission yield deadline ignored", err)
	}
}

func TestNativeUndoSeparatesKnownRetainedCursorFromPostActionTip(t *testing.T) {
	wire, b := chainSourceFixture(t)
	retained := Point{Slot: int64(b.SlotNumber()) - 1, Hash: b.PrevHash().String()}
	tip := &Point{Slot: int64(b.SlotNumber()) + 5000, Hash: strings.Repeat("f", 64)}
	f := bridgeFrame{OK: true, Action: "undo", Native: wire, Tip: tip}
	e, err := decodeNativeFrameWithAncestor(f, "mainnet", func(hash string, height int64) *Point {
		if hash != retained.Hash || height != int64(b.BlockNumber())-1 {
			t.Fatal("wrong removed ancestor", hash, height)
		}
		return &retained
	})
	if err != nil || e.RollbackTo == nil || *e.RollbackTo != retained || e.Tip != *tip {
		t.Fatal("undo mixed stream cursor and chain tip", e, err)
	}
	if _, err = decodeNativeFrame(f, "mainnet"); !errors.Is(err, ErrChainSourceEvidence) {
		t.Fatal("unknown retained ancestor invented", err)
	}
}

func TestNativeDeepUndoCannotHideBehindUnknownRetainedAncestor(t *testing.T) {
	wire, b := chainSourceFixture(t)
	f := bridgeFrame{OK: true, Action: "undo", Native: wire, Tip: &Point{Slot: int64(b.SlotNumber()) + 5000, Hash: strings.Repeat("f", 64)}}
	cp := Checkpoint{Height: int64(b.BlockNumber()), Point: &Point{Slot: int64(b.SlotNumber()), Hash: b.Hash().String()}}
	if !nativeUndoCrossesCheckpoint(f, cp) {
		t.Fatal("committed removal was not classified for freeze")
	}
	cp.Height--
	cp.Point = &Point{Slot: int64(b.SlotNumber()) - 1, Hash: b.PrevHash().String()}
	if nativeUndoCrossesCheckpoint(f, cp) {
		t.Fatal("uncommitted suffix was classified as a committed rollback")
	}
}

func TestNativeProcessCloseAndIndependentNetworkCheckpointProof(t *testing.T) {
	wire, b := chainSourceFixture(t)
	for _, kind := range []string{"valid", "wrong-network", "wrong-intersection", "native-unavailable"} {
		t.Run(kind, func(t *testing.T) {
			proofClosed := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer conn.CloseNow()
				defer close(proofClosed)
				for {
					_, raw, err := conn.Read(r.Context())
					if err != nil {
						return
					}
					var q store.Document
					if json.Unmarshal(raw, &q) != nil {
						return
					}
					var result any
					switch q["method"] {
					case "queryNetwork/genesisConfiguration":
						magic := int64(764824073)
						if kind == "wrong-network" {
							magic = 2
						}
						result = store.Document{"networkMagic": magic}
					case "findIntersection":
						params := q["params"].(map[string]any)
						point := params["points"].([]any)[0]
						if kind == "wrong-intersection" {
							point = "origin"
						}
						result = store.Document{"intersection": point}
					default:
						t.Errorf("unexpected proof method %v", q["method"])
						return
					}
					if conn.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"jsonrpc": "2.0", "id": q["id"], "result": result})) != nil {
						return
					}
				}
			}))
			defer server.Close()
			frame, _ := json.Marshal(bridgeFrame{OK: true, Action: "apply", Native: wire, Tip: &Point{Slot: int64(b.SlotNumber()), Hash: b.Hash().String()}})
			verify := "{\"ok\":true}"
			if kind == "native-unavailable" {
				verify = "{\"error\":\"unavailable\"}"
			}
			// The executable fixture implements only the private process boundary;
			// the real SDK/Adder pipeline is tested in its isolated module.
			script := "#!/bin/sh\nwhile IFS= read -r row; do\ncase \"$row\" in\n*'\"op\":\"verify\"'*) printf '%s\\n' '" + verify + "' ;;\n*'\"op\":\"open\"'*) printf '%s\\n' '{\"ok\":true}' ;;\n*'\"op\":\"next\"'*) printf '%s\\n' '" + string(frame) + "' ;;\nesac\ndone\n"
			path := filepath.Join(t.TempDir(), "bridge")
			if err := os.WriteFile(path, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			c := New(config.Config{HistorySource: "adder", Public: config.Public{Network: "mainnet", NetworkMagic: 764824073}, OgmiosURL: server.URL, UTxORPCURL: "https://utxorpc.fixture", UTxORPCKeyHeader: "dmtr-api-key", AdderBridgePath: path, UTxORPCOriginalCBOR: true, UTxORPCMeteringVerified: true})
			source, err := NewConfiguredChainSource(c)
			if err != nil {
				t.Fatal(err)
			}
			cp := Checkpoint{Network: "mainnet", WatchHash: strings.Repeat("a", 64), SchemaVersion: evidence.SchemaVersion, Point: &Point{Slot: int64(b.SlotNumber()) - 1, Hash: b.PrevHash().String()}, Height: int64(b.BlockNumber()) - 1, CoveredSlot: 1, Fence: Fence{JobID: "fixture", Token: 1}}
			// This is a process/protocol test, not a five-second startup SLA.
			// Allow race-instrumented suite contention around the independent
			// proof and process launch; Open retains its production process bound.
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			stream, err := source.Open(ctx, cp)
			if stream != nil {
				t.Cleanup(func() {
					if err := stream.Close(); err != nil {
						t.Error("close native fixture stream:", err)
					}
				})
			}
			if kind != "valid" {
				if err == nil {
					t.Fatal("invalid/unavailable source admitted")
				}
				if kind == "wrong-network" && !errors.Is(err, ErrChainSourceEvidence) {
					t.Fatal("wrong network rejection:", err)
				}
				if kind == "wrong-intersection" && !errors.Is(err, ErrChainCheckpointContradiction) {
					t.Fatal(err)
				}
				if kind == "native-unavailable" && !errors.Is(err, ErrChainSourceUnavailable) {
					t.Fatal(err)
				}
				return
			}
			if err != nil {
				t.Fatalf("open valid native fixture: %v (context: %v)", err, ctx.Err())
			}
			if stream == nil {
				t.Fatal("open valid native fixture returned no stream")
			}
			event, err := stream.Next(ctx)
			if err != nil || event.Block == nil || event.Block.Point.Hash != b.Hash().String() {
				t.Fatal(event, err)
			}
			if err = stream.Close(); err != nil {
				t.Fatal(err)
			}
			select {
			case <-stream.(*adderStream).done:
			default:
				t.Fatal("physical process alive after close")
			}
			cp.Point = &event.Block.Point
			cp.Height = event.Block.Height
			cp.CoveredSlot = event.Block.Point.Slot
			if err = stream.Acknowledge(ctx, cp); err != nil {
				t.Fatal(err)
			}
			select {
			case <-proofClosed:
			case <-ctx.Done():
				t.Fatal("independent proof connection retained")
			}
		})
	}
}
