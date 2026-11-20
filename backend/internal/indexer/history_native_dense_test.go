package indexer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/evidence"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger"
)

// nativeRehead re-headers a synthetic block to the given height, slot and
// ancestor, as nativeRepairSuccessor does; the body is untouched.
func nativeRehead(t *testing.T, o provider.OriginalBlock, height, slot int64, ancestor string) provider.OriginalBlock {
	t.Helper()
	encode := func(v any) cbor.RawMessage {
		raw, err := cbor.Encode(v)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	var parts, header, body []cbor.RawMessage
	if _, err := cbor.Decode(o.Original.CBOR, &parts); err != nil {
		t.Fatal(err)
	}
	if _, err := cbor.Decode(parts[0], &header); err != nil {
		t.Fatal(err)
	}
	if _, err := cbor.Decode(header[0], &body); err != nil {
		t.Fatal(err)
	}
	prev, err := hex.DecodeString(ancestor)
	if err != nil {
		t.Fatal(err)
	}
	body[0], body[1], body[2] = encode(uint64(height)), encode(uint64(slot)), encode(prev)
	header[0] = encode(body)
	parts[0] = encode(header)
	raw := encode(parts)
	n, err := ledger.NewBlockFromCbor(o.BlockType, raw)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := evidence.Capture(evidence.Key{Network: "mainnet", Kind: evidence.Block, Hash: n.Hash().String()}, raw, evidence.Provenance{Source: "synthetic-native-dense", BlockHash: n.Hash().String()})
	if err != nil {
		t.Fatal(err)
	}
	out := provider.OriginalBlock{BlockType: o.BlockType, Height: height, Point: provider.Point{Slot: slot, Hash: n.Hash().String()}, Ancestor: ancestor, Original: payload}
	if _, err = DecodeOriginalBlock(out, "mainnet"); err != nil {
		t.Fatal(err)
	}
	return out
}

// denseNativeChain builds a contiguous synthetic native chain where every block
// mints unitsPerBlock distinct units (one shared policy, unique asset names) and
// spends unique inputs so that no two transactions collide. Block i has slot
// first.Slot+i. units[i] lists block i's minted units.
func denseNativeChain(t *testing.T, blocks, unitsPerBlock int) ([]provider.OriginalBlock, []Block, [][]string) {
	t.Helper()
	policy := bytes.Repeat([]byte{0xee}, 28)
	unique := func(block, tag int) []byte {
		h := sha256.Sum256([]byte(fmt.Sprintf("dense-native/%d/%d", block, tag)))
		return h[:]
	}
	var originals []provider.OriginalBlock
	var decoded []Block
	var units [][]string
	for i := 0; i < blocks; i++ {
		names := map[cbor.ByteString]any{}
		var blockUnits []string
		for k := 0; k < unitsPerBlock; k++ {
			name := make([]byte, 4)
			binary.BigEndian.PutUint32(name, uint32(i*unitsPerBlock+k))
			names[cbor.NewByteString(name)] = int64(1)
			blockUnits = append(blockUnits, hex.EncodeToString(policy)+hex.EncodeToString(name))
		}
		o, _, _ := syntheticNativeFixtureFor(t, false, ledger.BlockTypeConway, func(fields map[uint]any) {
			fields[0] = []any{[]any{unique(i, 0), uint64(1)}}
			fields[13] = []any{[]any{unique(i, 1), uint64(0)}}
			fields[18] = []any{[]any{unique(i, 2), uint64(1)}}
			fields[9] = map[cbor.ByteString]any{cbor.NewByteString(policy): names}
		})
		if i > 0 {
			o = nativeRehead(t, o, originals[0].Height+int64(i), originals[0].Point.Slot+int64(i), originals[i-1].Point.Hash)
		}
		b, err := DecodeOriginalBlock(o, "mainnet")
		if err != nil {
			t.Fatal(err)
		}
		if m, err := MintUnits(b); err != nil || len(m) != unitsPerBlock {
			t.Fatal("fixture did not mint distinct units", len(m), err)
		}
		originals, decoded, units = append(originals, o), append(decoded, b), append(units, blockUnits)
	}
	return originals, decoded, units
}

// Native discovery commits a dense segment, a whole block past the 250-unit
// bound, in one transaction, and a late SQL failure leaves nothing behind.
func TestNativeDiscoveryDenseSegmentCommitsAtomically(t *testing.T) {
	const blocks, perBlock = 20, 15
	// 16 blocks hold 240 units, below the bound; block 17 reaches 255.
	const wantBlocks, wantUnits = 17, 255
	for _, kind := range []string{"success", "sql-failure"} {
		t.Run(kind, func(t *testing.T) {
			e := integrationEngine(t)
			e.Provider.Config.HistorySource = "adder"
			originals, decoded, units := denseNativeChain(t, blocks, perBlock)
			seedNativeCursor(t, e, decoded[0])
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			last := originals[wantBlocks-1]
			events := make([]provider.ChainEvent, len(originals))
			for i := range originals {
				events[i] = provider.ChainEvent{Direction: provider.ChainForward, Block: &originals[i], Tip: originals[len(originals)-1].Point}
			}
			stream := &recordingNativeStream{nativeFixtureStream: nativeFixtureStream{events: events, terminal: provider.ErrChainSourceYield}}
			source := &recordingNativeSource{stream: stream}
			e.ChainSource = source
			installNativeStabilityPeer(t, e, last.Point, stream)
			if kind == "sql-failure" {
				// Raise on the 200th history asset row, well inside the commit.
				if _, err := e.DB.Pool.Exec(ctx, `CREATE SEQUENCE public.fail_dense_seq;CREATE FUNCTION public.fail_dense_asset() RETURNS trigger LANGUAGE plpgsql AS $$BEGIN IF nextval('public.fail_dense_seq')=200 THEN RAISE EXCEPTION 'fixture SQL rejection'; END IF; RETURN NEW; END$$;CREATE TRIGGER fail_dense_asset BEFORE INSERT ON chain_history_assets FOR EACH ROW EXECUTE FUNCTION public.fail_dense_asset()`); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					e.DB.Pool.Exec(context.Background(), `DROP TRIGGER IF EXISTS fail_dense_asset ON chain_history_assets;DROP FUNCTION IF EXISTS public.fail_dense_asset();DROP SEQUENCE IF EXISTS public.fail_dense_seq`)
				})
			}
			job := claimWork(t, e, Work{Kind: "chain-discover"})
			err := e.Process(ctx, job)
			var height, slot int64
			var hash string
			var historyAssets, assets, successors int
			var finished bool
			if qerr := e.DB.Pool.QueryRow(context.Background(), `SELECT c.height,c.slot,c.block_hash,(SELECT count(*) FROM chain_history_assets),(SELECT count(*) FROM assets),(SELECT count(*) FROM indexer_jobs WHERE idempotency_key=$2),(SELECT finished_at IS NOT NULL FROM indexer_jobs WHERE id=$1::uuid) FROM chain_history_cursor c`, job.ID, "discover-next:"+job.ID).Scan(&height, &slot, &hash, &historyAssets, &assets, &successors, &finished); qerr != nil {
				t.Fatal(qerr)
			}
			if kind == "sql-failure" {
				if err == nil || len(stream.acks) != 0 || height != decoded[0].Height-1 || historyAssets != 0 || assets != 0 || successors != 0 || finished {
					t.Fatal("failed dense commit left progress", err, stream.acks, height, historyAssets, assets, successors, finished)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if stream.calls != wantBlocks || height != last.Height || slot != last.Point.Slot || hash != last.Point.Hash {
				t.Fatal("pull did not stop after the block crossing the bound", stream.calls, height, slot, hash)
			}
			if historyAssets != wantUnits || assets != wantUnits || successors != 1 || !finished {
				t.Fatal("dense commit incomplete", historyAssets, assets, successors, finished)
			}
			if len(stream.acks) != 1 || stream.acks[0].Height != height || stream.acks[0].Point == nil || *stream.acks[0].Point != (provider.Point{Slot: slot, Hash: hash}) {
				t.Fatal("ACK differs from durable cursor", stream.acks)
			}
			for i := 0; i < wantBlocks; i++ {
				for _, unit := range units[i] {
					var first int64
					if err := e.DB.Pool.QueryRow(ctx, `SELECT first_slot FROM chain_history_assets WHERE unit=$1`, unit).Scan(&first); err != nil || first != originals[i].Point.Slot {
						t.Fatal("unit first slot", unit, first, originals[i].Point.Slot, err)
					}
				}
			}
		})
	}
}
