package indexer

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/evidence"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/protocol/blockfetch"
)

// Captured originals and post-action tips stay unchanged. The independent
// confirmation peer is explicitly synthetic; this test is offline regression
// evidence, not native confirmation proof or permission to ingest.
func TestCapturedNativeCursorTipDoesNotEstablishStableCompletion(t *testing.T) {
	if StabilitySlots != 2160 {
		t.Fatal("regression must preserve the existing confirmation rule")
	}
	for _, fixture := range []struct {
		name, wrappedSHA, rawSHA, hash, ancestor string
		typ                                      uint
		height, slot, anchorSlot                 int64
	}{
		{"mary", "ef369bf1e9bc571e8ce9a1507a792d20da49fc2a09ca0c6bd9ce18e1e01dbc14", "27c0a0ee543690d2037a24e447fedd725933dd7f7a0caa2c67eeaf15c6b8aa85", "a650a3f398ba4a9427ec8c293e9f7156d81fd2f7ca849014d8d2c1156c359b3a", "69c44ac1dda2ec74646e4223bc804d9126f719b1c245dadc2ad65e8de1b276d7", 4, 5406747, 23068800, 23068793},
		{"oct31", "e9d28b7d2487930bd90939c6bf317ad33deaea731904b82099165186bb2f268a", "bb9093e62ce4d7316c3fc1af235ab0a3a0c274dca5a89d4b98218477ba3ff28f", "68e00023e718b508d411f60e03053038d85dcda7bd83b0c75c0b630df9b87e78", "0eeba446071574ec04a8eb02cf6b11a5000fdd95b0dbd9abadc5c334a3aa10fa", 7, 14140516, 201899069, 201899038},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			wire, err := os.ReadFile("testdata/native/captured/" + fixture.name + "-apply.cbor")
			if err != nil || fmt.Sprintf("%x", sha256.Sum256(wire)) != fixture.wrappedSHA {
				t.Fatal("captured wrapped bytes changed", err)
			}
			var wrapped blockfetch.WrappedBlock
			if n, err := cbor.Decode(wire, &wrapped); err != nil || n != len(wire) || wrapped.Type != fixture.typ || fmt.Sprintf("%x", sha256.Sum256(wrapped.RawBlock)) != fixture.rawSHA {
				t.Fatal("captured wrapper/raw bytes changed", err)
			}
			payload, err := evidence.Capture(evidence.Key{Network: "mainnet", Kind: evidence.Block, Hash: fixture.hash}, wrapped.RawBlock, evidence.Provenance{Source: "adder-utxorpc", BlockHash: fixture.hash})
			if err != nil {
				t.Fatal(err)
			}
			point := provider.Point{Slot: fixture.slot, Hash: fixture.hash}
			original := provider.OriginalBlock{BlockType: wrapped.Type, Height: fixture.height, Point: point, Ancestor: fixture.ancestor, Original: payload}
			// Exercise the actual backend decoder, including original header/body
			// identity and retained transaction components, before the pull path.
			decoded, err := DecodeOriginalBlock(original, "mainnet")
			if err != nil || decoded.Hash != fixture.hash || decoded.Ancestor != fixture.ancestor || decoded.Slot != fixture.slot || decoded.Height != fixture.height || len(decoded.Transactions) == 0 {
				t.Fatal("captured block did not validate", err)
			}
			cp := provider.Checkpoint{Network: "mainnet", Height: fixture.height - 1, Point: &provider.Point{Slot: fixture.anchorSlot, Hash: fixture.ancestor}, CoveredSlot: fixture.anchorSlot}
			for attempt := 1; attempt <= 2; attempt++ {
				stream := &recordingNativeStream{nativeFixtureStream: nativeFixtureStream{events: []provider.ChainEvent{
					{Direction: provider.ChainForward, Block: &original, Tip: point},
				}, terminal: provider.ErrChainSourceYield}}
				e := &Engine{Provider: provider.New(config.Config{Public: config.Public{Network: "mainnet"}}), ChainSource: &recordingNativeSource{stream: stream}, WorkerStatus: &WorkerStatus{}}
				calls := installNativeStabilityPeer(t, e, point, stream)
				pull, _, err := e.pullChainSource(context.Background(), cp, nil)
				if err != nil || len(pull.blocks) != 1 || pull.blocks[0].Hash != fixture.hash || pull.atTip || !stream.closed || calls.Load() != 2 {
					t.Fatal("authenticated stable candidate did not progress", pull, err, calls.Load())
				}
				observed := e.WorkerStatus.chainTip.Load()
				if observed == nil || observed.Slot != point.Slot+StabilitySlots || observed.BlockHash != strings.Repeat("c", 64) || time.Since(observed.ObservedAt) > time.Second {
					t.Fatal("diagnostics did not retain the independent current node head", observed)
				}
				if stream.events[0].Tip != point {
					t.Fatal("source cursor was replaced by confirmation head")
				}
			}
		})
	}
}
