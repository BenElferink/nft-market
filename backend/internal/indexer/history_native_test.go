package indexer

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/evidence"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
	"golang.org/x/crypto/blake2b"
)

func nativeFixture(t testing.TB, era string, typ uint) (provider.OriginalBlock, Block) {
	t.Helper()
	file := "testdata/native/" + era + "_block.hex"
	if era == "conway" {
		file = "../evidence/testdata/conway_block.hex"
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	n, err := ledger.NewBlockFromCbor(typ, wire)
	if err != nil {
		t.Fatal(err)
	}
	p, err := evidence.Capture(evidence.Key{Network: "mainnet", Kind: evidence.Block, Hash: n.Hash().String()}, wire, evidence.Provenance{Source: "adder-utxorpc", BlockHash: n.Hash().String()})
	if err != nil {
		t.Fatal(err)
	}
	o := provider.OriginalBlock{BlockType: typ, Height: int64(n.BlockNumber()), Point: provider.Point{Slot: int64(n.SlotNumber()), Hash: n.Hash().String()}, Ancestor: n.PrevHash().String(), Original: p}
	b, err := DecodeOriginalBlock(o, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	return o, b
}

func TestNativeMultiEraOriginalProjection(t *testing.T) {
	for _, v := range []struct {
		era string
		typ uint
	}{{"byron", ledger.BlockTypeByronMain}, {"shelley", ledger.BlockTypeShelley}, {"allegra", ledger.BlockTypeAllegra}, {"mary", ledger.BlockTypeMary}, {"alonzo", ledger.BlockTypeAlonzo}, {"babbage", ledger.BlockTypeBabbage}, {"conway", ledger.BlockTypeConway}} {
		t.Run(v.era, func(t *testing.T) {
			o, b := nativeFixture(t, v.era, v.typ)
			if b.Hash != o.Point.Hash || b.Slot != o.Point.Slot || len(b.Transactions) == 0 {
				t.Fatal("lost block identity/transactions", b)
			}
			for _, d := range b.Transactions {
				got, err := decodeHistoryTransaction(d, b, "mainnet")
				if err != nil {
					t.Fatal(err)
				}
				if got.RequiredExtraSignatories == nil || got.References == nil || got.ValidityInterval == nil || got.MintingRedeemers == nil {
					t.Fatal("known-empty evidence became unknown", got)
				}
				// The native projection traverses the exact same wire/decoder path
				// as Ogmios JSON; UseNumber prevents quantity precision loss.
				wire := store.JSON(d)
				decoder := json.NewDecoder(bytes.NewReader(wire))
				decoder.UseNumber()
				var ogmios store.Document
				if err = decoder.Decode(&ogmios); err != nil {
					t.Fatal(err)
				}
				want, err := decodeHistoryTransaction(ogmios, b, "mainnet")
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatal("native/JSON projection differs")
				}
				if v.typ >= ledger.BlockTypeShelley {
					parts := b.OriginalEvidence[got.ID]
					if len(parts) < 2 {
						t.Fatal("original body/witness evidence missing")
					}
					for _, part := range parts {
						if err = part.Verify(); err != nil || !bytes.Contains(o.Original.CBOR, part.CBOR) {
							t.Fatal("original component changed", err)
						}
					}
				}
			}
		})
	}
}

type nativeFixtureStream struct {
	events   []provider.ChainEvent
	terminal error
	calls    int
}

func (s *nativeFixtureStream) Next(context.Context) (provider.ChainEvent, error) {
	if s.calls >= len(s.events) {
		return provider.ChainEvent{}, s.terminal
	}
	e := s.events[s.calls]
	s.calls++
	return e, nil
}
func (s *nativeFixtureStream) Acknowledge(context.Context, provider.Checkpoint) error { return nil }
func (s *nativeFixtureStream) Close() error                                           { return nil }

func TestNativePullStablePrefixDuplicateRollbackAndFailure(t *testing.T) {
	o, b := nativeFixture(t, "conway", ledger.BlockTypeConway)
	cp := provider.Checkpoint{Network: "mainnet", Height: b.Height - 1, Point: &provider.Point{Slot: b.Slot - 1, Hash: b.Ancestor}}
	forward := provider.ChainEvent{Direction: provider.ChainForward, Block: &o, Tip: o.Point}
	for _, kind := range []string{"yield", "disconnect", "invalid", "shallow-reset", "deep-reset", "unstable", "duplicate"} {
		t.Run(kind, func(t *testing.T) {
			s := &nativeFixtureStream{events: []provider.ChainEvent{forward}, terminal: provider.ErrChainSourceYield}
			start := cp
			switch kind {
			case "disconnect":
				s.terminal = provider.ErrChainSourceUnavailable
			case "invalid":
				s.terminal = provider.ErrChainSourceEvidence
			case "shallow-reset":
				s.events = append(s.events, provider.ChainEvent{Direction: provider.ChainBackward, RollbackTo: cp.Point, Tip: forward.Tip})
			case "deep-reset":
				s.events = append(s.events, provider.ChainEvent{Direction: provider.ChainBackward, RollbackTo: &provider.Point{Slot: 1, Hash: strings.Repeat("f", 64)}, Tip: forward.Tip})
			case "unstable":
				// The independent confirmation head, not the event cursor, is short.
			case "duplicate":
				start.Height = b.Height
				start.Point = &o.Point
			}
			pull, err := pullNativeHistory(context.Background(), s, start, nil, 48)
			if err == nil {
				head := provider.Point{Slot: b.Slot + StabilitySlots, Hash: strings.Repeat("d", 64)}
				if kind == "unstable" {
					head.Slot--
				}
				pull, err = selectStableNative(pull, start, head)
			}
			switch kind {
			case "invalid":
				if !errors.Is(err, provider.ErrChainSourceEvidence) || len(pull.blocks) != 0 {
					t.Fatal(pull, err)
				}
			case "deep-reset":
				if !errors.Is(err, errHistoryRollback) || len(pull.blocks) != 0 {
					t.Fatal(pull, err)
				}
			case "shallow-reset", "duplicate":
				if !errors.Is(err, provider.ErrChainSourceYield) || len(pull.blocks) != 0 {
					t.Fatal(pull, err)
				}
			case "unstable":
				if err != nil || !pull.atTip || len(pull.blocks) != 0 || pull.stableThrough != b.Slot-1 {
					t.Fatal(pull, err)
				}
			default:
				if err != nil || len(pull.blocks) != 1 || pull.blocks[0].Hash != b.Hash {
					t.Fatal(pull, err)
				}
			}
		})
	}
}

func TestNativeOriginalRejectsNetworkIdentityEraAndBodyCorruption(t *testing.T) {
	o, _ := nativeFixture(t, "conway", ledger.BlockTypeConway)
	for _, variant := range []string{"network", "hash", "height", "slot", "ancestor", "era", "corrupt"} {
		t.Run(variant, func(t *testing.T) {
			bad := o
			bad.Original.CBOR = bytes.Clone(o.Original.CBOR)
			switch variant {
			case "network":
				bad.Original.Key.Network = "preview"
			case "hash":
				bad.Point.Hash = strings.Repeat("f", 64)
			case "height":
				bad.Height++
			case "slot":
				bad.Point.Slot++
			case "ancestor":
				bad.Ancestor = strings.Repeat("f", 64)
			case "era":
				bad.BlockType = ledger.BlockTypeConway + 1
			case "corrupt":
				bad.Original.CBOR[len(bad.Original.CBOR)-10] ^= 1
				var err error
				bad.Original, err = evidence.Capture(bad.Original.Key, bad.Original.CBOR, bad.Original.Provenance)
				if err != nil {
					t.Fatal(err)
				}
			}
			if _, err := DecodeOriginalBlock(bad, "mainnet"); err == nil {
				t.Fatal("invalid original block accepted")
			}
		})
	}
}

// This constructed ledger fixture covers the PR51 fields absent in many public
// blocks. Its original bytes are the fixture bytes, never a claim of a real
// mainnet block. The expected Ogmios document is built independently below.
func syntheticNativeFixture(t testing.TB, failed bool) (provider.OriginalBlock, Block, store.Document) {
	t.Helper()
	return syntheticNativeFixtureFor(t, failed, ledger.BlockTypeConway, nil)
}

// syntheticNativeFixtureFor builds the synthetic block in the given era (Babbage
// and Conway share this body layout). mutate may edit the body map before
// encoding, e.g. to repeat a set member on the wire.
func syntheticNativeFixtureFor(t testing.TB, failed bool, blockType uint, mutate func(map[uint]any), decodeErr ...*error) (provider.OriginalBlock, Block, store.Document) {
	t.Helper()
	template, _ := nativeFixture(t, "conway", ledger.BlockTypeConway)
	encode := func(v any) cbor.RawMessage {
		raw, err := cbor.Encode(v)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	a, b, c, d := bytes.Repeat([]byte{0x11}, 32), bytes.Repeat([]byte{0x22}, 32), bytes.Repeat([]byte{0x33}, 32), bytes.Repeat([]byte{0x44}, 32)
	policy := bytes.Repeat([]byte{0xee}, 28)
	signer := bytes.Repeat([]byte{0x55}, 28)
	addrBytes := append([]byte{0x61}, bytes.Repeat([]byte{0x66}, 28)...)
	addr, err := common.NewAddressFromBytes(addrBytes)
	if err != nil {
		t.Fatal(err)
	}
	datum := []byte{0xd8, 0x79, 0x9f, 0x18, 0x01, 0xff}
	sum := blake2b.Sum256(datum)
	dh := hex.EncodeToString(sum[:])
	value := []any{uint64(9007199254740993), map[cbor.ByteString]any{cbor.NewByteString(policy): map[cbor.ByteString]any{cbor.NewByteString([]byte("A")): uint64(9007199254740993)}}}
	out := map[uint]any{0: addrBytes, 1: value, 2: []any{uint64(1), cbor.Tag{Number: 24, Content: datum}}}
	aux := encode(cbor.Tag{Number: 259, Content: map[uint]any{0: map[uint]any{721: map[cbor.ByteString]any{cbor.NewByteString(policy): map[cbor.ByteString]any{cbor.NewByteString([]byte("A")): map[string]any{"name": "native-evidence"}}}}}})
	auxHash := blake2b.Sum256(aux)
	fields := map[uint]any{0: []any{[]any{b, uint64(2)}, []any{a, uint64(1)}}, 1: []any{out}, 2: uint64(18446744073709551615), 3: uint64(9007199254740995), 7: auxHash[:], 8: uint64(9007199254740993), 9: map[cbor.ByteString]any{cbor.NewByteString(policy): map[cbor.ByteString]any{cbor.NewByteString([]byte("A")): int64(7), cbor.NewByteString([]byte("B")): int64(-1)}}, 13: []any{[]any{b, uint64(0)}}, 14: []any{signer, bytes.Repeat([]byte{0x44}, 28)}, 16: out, 17: uint64(42), 18: []any{[]any{d, uint64(2)}, []any{c, uint64(1)}}}
	if mutate != nil {
		mutate(fields)
	}
	body := encode(fields)
	witness := encode(map[uint]any{4: []any{cbor.RawMessage(datum)}, 5: []any{[]any{uint64(0), uint64(0), cbor.RawMessage{0xd8, 0x79, 0x80}, []any{uint64(1), uint64(2)}}, []any{uint64(1), uint64(0), cbor.RawMessage{0xd8, 0x7a, 0x80}, []any{uint64(1), uint64(2)}}}})
	var parts []cbor.RawMessage
	if _, err = cbor.Decode(template.Original.CBOR, &parts); err != nil {
		t.Fatal(err)
	}
	parts[1], parts[2], parts[3] = encode([]cbor.RawMessage{body}), encode([]cbor.RawMessage{witness}), encode(map[uint]cbor.RawMessage{0: aux})
	invalid := []uint{}
	if failed {
		invalid = []uint{0}
	}
	parts[4] = encode(invalid)
	var hashes []byte
	for _, part := range parts[1:] {
		h := blake2b.Sum256(part)
		hashes = append(hashes, h[:]...)
	}
	bodyHash := blake2b.Sum256(hashes)
	var header, headerBody []cbor.RawMessage
	if _, err = cbor.Decode(parts[0], &header); err != nil {
		t.Fatal(err)
	}
	if _, err = cbor.Decode(header[0], &headerBody); err != nil {
		t.Fatal(err)
	}
	headerBody[7] = encode(bodyHash[:])
	header[0] = encode(headerBody)
	parts[0] = encode(header)
	wire := encode(parts)
	native, err := ledger.NewBlockFromCbor(blockType, wire)
	if err != nil {
		t.Fatal(err)
	}
	p, err := evidence.Capture(evidence.Key{Network: "mainnet", Kind: evidence.Block, Hash: native.Hash().String()}, wire, evidence.Provenance{Source: "synthetic-native-fixture", BlockHash: native.Hash().String()})
	if err != nil {
		t.Fatal(err)
	}
	original := provider.OriginalBlock{BlockType: blockType, Height: int64(native.BlockNumber()), Point: provider.Point{Slot: int64(native.SlotNumber()), Hash: native.Hash().String()}, Ancestor: native.PrevHash().String(), Original: p}
	block, err := DecodeOriginalBlock(original, "mainnet")
	if err != nil {
		if len(decodeErr) == 1 {
			*decodeErr[0] = err
			return original, block, nil
		}
		t.Fatal(err)
	}
	output := historyRawOutput(addr.String(), "9007199254740993", hex.EncodeToString(policy)+"41", "9007199254740993", "")
	output["datum"], output["datumHash"] = hex.EncodeToString(datum), dh
	expected := historyRawTx(native.Transactions()[0].Hash().String(), []any{store.Document{"transaction": store.Document{"id": hex.EncodeToString(a)}, "index": int64(1)}, store.Document{"transaction": store.Document{"id": hex.EncodeToString(b)}, "index": int64(2)}}, []any{output}, store.Document{hex.EncodeToString(policy): store.Document{"41": "7", "42": "-1"}})
	expected["references"] = []any{store.Document{"transaction": store.Document{"id": hex.EncodeToString(c)}, "index": int64(1)}, store.Document{"transaction": store.Document{"id": hex.EncodeToString(d)}, "index": int64(2)}}
	expected["requiredExtraSignatories"] = []any{strings.Repeat("44", 28), hex.EncodeToString(signer)}
	expected["fee"] = store.Document{"ada": store.Document{"lovelace": json.Number("18446744073709551615")}}
	expected["datums"] = store.Document{dh: hex.EncodeToString(datum)}
	expected["redeemers"] = []any{store.Document{"validator": store.Document{"purpose": "spend", "index": int64(0)}, "redeemer": "d87980"}, store.Document{"validator": store.Document{"purpose": "mint", "index": int64(0)}, "redeemer": "d87a80"}}
	expected["validityInterval"] = store.Document{"invalidBefore": uint64(9007199254740993), "invalidAfter": uint64(9007199254740995)}
	expected["metadata"] = store.Document{"labels": store.Document{"721": store.Document{"json": store.Document{hex.EncodeToString(policy): store.Document{"A": store.Document{"name": "native-evidence"}}}}}}
	if failed {
		expected["spends"] = "collaterals"
		expected["collaterals"] = []any{store.Document{"transaction": store.Document{"id": hex.EncodeToString(b)}, "index": int64(0)}}
		expected["collateralReturn"] = output
	}
	return original, block, expected
}

func TestNativePR51ProjectionParityAndExactDatum(t *testing.T) {
	for _, failed := range []bool{false, true} {
		_, b, expected := syntheticNativeFixture(t, failed)
		got, err := decodeHistoryTransaction(b.Transactions[0], b, "mainnet")
		if err != nil {
			t.Fatal(err)
		}
		want, err := decodeHistoryTransaction(expected, b, "mainnet")
		if err != nil {
			t.Fatal(err)
		}
		// Metadata byte-key identity is deliberately richer than Ogmios JSON;
		// compare the contextual CIP25 lookup separately rather than collapsing.
		gotMD, wantMD := got.Metadata, want.Metadata
		got.Metadata, want.Metadata = nil, nil
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("PR51 native parity differs\ngot %#v\nwant %#v", got, want)
		}
		if !failed && store.String(CIP25(gotMD, strings.Repeat("ee", 28)+"41"), "name") != store.String(CIP25(wantMD, strings.Repeat("ee", 28)+"41"), "name") {
			t.Fatal("metadata byte identity lost")
		}
		if len(got.Outputs) != 1 || got.Outputs[0].Datum != "d8799f1801ff" {
			t.Fatal("datum normalized", got.Outputs)
		}
		if failed && (got.Outputs[0].Index != 1 || len(got.Mints) != 0 || len(got.Redeemers) != 0 || got.Fee != nil) {
			t.Fatal("phase2 failure applied ordinary effects", got)
		}
	}
}

func TestNativeByronBoundaryNeverInventsOrdinaryCheckpoint(t *testing.T) {
	previous := bytes.Repeat([]byte{0x11}, 32)
	// A small valid boundary wire fixture keeps the dropped body as an
	// indefinite list, as required by the pinned Byron decoder.
	wire, err := cbor.Encode([]any{[]any{int32(764824073), previous, make([]byte, 32), []any{uint64(1), []any{uint64(100)}}, []any{map[uint]any{}}}, cbor.RawMessage{0x9f, 0xff}, []any{map[uint]any{}}})
	if err != nil {
		t.Fatal(err)
	}
	native, err := ledger.NewBlockFromCbor(ledger.BlockTypeByronEbb, wire)
	if err != nil {
		t.Fatal(err)
	}
	p, err := evidence.Capture(evidence.Key{Network: "mainnet", Kind: evidence.Block, Hash: native.Hash().String()}, wire, evidence.Provenance{Source: "synthetic-ebb", BlockHash: native.Hash().String()})
	if err != nil {
		t.Fatal(err)
	}
	o := provider.OriginalBlock{BlockType: ledger.BlockTypeByronEbb, Height: int64(native.BlockNumber()), Point: provider.Point{Slot: int64(native.SlotNumber()), Hash: native.Hash().String()}, Ancestor: native.PrevHash().String(), Original: p}
	b, err := DecodeOriginalBlock(o, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	if !b.EpochBoundary || b.Slot != -1 || len(b.Transactions) != 0 || b.Height != 100 {
		t.Fatal("boundary became an ordinary block", b)
	}
	cp := provider.Checkpoint{Network: "mainnet", Height: 100, Point: &provider.Point{Slot: 21599, Hash: hex.EncodeToString(previous)}}
	s := &nativeFixtureStream{events: []provider.ChainEvent{{Direction: provider.ChainForward, Block: &o, Tip: provider.Point{Slot: 30000, Hash: b.Hash}}}, terminal: provider.ErrChainSourceYield}
	pull, err := pullNativeHistory(context.Background(), s, cp, nil, 48)
	if !errors.Is(err, provider.ErrChainSourceYield) || len(pull.blocks) != 0 {
		t.Fatal("boundary checkpoint would be committed", pull, err)
	}
	stream := &recordingNativeStream{nativeFixtureStream: nativeFixtureStream{events: s.events, terminal: provider.ErrChainSourceYield}}
	e := &Engine{Provider: &provider.Client{}, ChainSource: &recordingNativeSource{stream: stream}}
	calls := installNativeStabilityPeer(t, e, o.Point, stream)
	if p, handle, err := e.pullChainSource(context.Background(), cp, nil); !errors.Is(err, provider.ErrChainSourceYield) || handle != nil || len(p.blocks) != 0 || p.atTip || calls.Load() != 0 {
		t.Fatal("EBB-only tail supplied a proof endpoint", p, err, calls.Load())
	}
}

func TestNativeCapturedOgmiosMaryTransactionParity(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/parity/mainnet-mary-history.json")
	if err != nil {
		t.Fatal(err)
	}
	var captured store.Document
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err = decoder.Decode(&captured); err != nil {
		t.Fatal(err)
	}
	block, err := ParseBlock(captured)
	if err != nil {
		t.Fatal(err)
	}
	for _, ogmios := range block.Transactions {
		wire, err := hex.DecodeString(store.String(ogmios, "cbor"))
		if err != nil {
			t.Fatal(err)
		}
		tx, err := ledger.NewTransactionFromCbor(ledger.TxTypeMary, wire)
		if err != nil {
			t.Fatal(err)
		}
		var parts []cbor.RawMessage
		if _, err = cbor.Decode(wire, &parts); err != nil || len(parts) < 2 {
			t.Fatal("original transaction components unavailable", err)
		}
		projection, err := nativeHistoryTransaction(tx, parts[0])
		if err != nil {
			t.Fatal(err)
		}
		got, err := decodeHistoryTransaction(projection, block, "mainnet")
		if err != nil {
			t.Fatal(err)
		}
		want, err := decodeHistoryTransaction(ogmios, block, "mainnet")
		if err != nil {
			t.Fatal(err)
		}
		// The original body proves the required-signers field is absent in this
		// era. This is stronger than the old JSON omission's unknown evidence.
		if got.RequiredExtraSignatories == nil || len(got.RequiredExtraSignatories) != 0 || want.RequiredExtraSignatories != nil {
			t.Fatal("unexpected captured signer evidence")
		}
		got.RequiredExtraSignatories = nil
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("captured Ogmios/native transaction projection differs for %s\ngot %#v\nwant %#v", got.ID, got, want)
		}
	}
}

// Pre-Conway set-typed body fields are plain CBOR arrays that the ledger
// decodes into Sets, so exact wire duplicates are legal and collapse. The
// fixture is hand-built (no mainnet block with this shape was available). This
// end-to-end path exercises the required-signer dedupe: gouroboros already
// collapses duplicate inputs, reference inputs and collateral before the
// adapter sees them (nativeHistoryRefs is pinned directly below).
func TestNativePreConwayDuplicateSetMembersCollapse(t *testing.T) {
	signer := bytes.Repeat([]byte{0x55}, 28)
	other := bytes.Repeat([]byte{0x44}, 28)
	a, b := bytes.Repeat([]byte{0x11}, 32), bytes.Repeat([]byte{0x22}, 32)
	c, d := bytes.Repeat([]byte{0x33}, 32), bytes.Repeat([]byte{0x44}, 32)
	// gouroboros Conway rejects duplicate set members in both tagged and untagged
	// encodings, so Babbage is the era under test.
	for _, era := range []struct {
		name string
		typ  uint
	}{{"babbage", ledger.BlockTypeBabbage}} {
		for _, failed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/failed=%t", era.name, failed), func(t *testing.T) {
				// Reference: each member listed once (the Ogmios view of the set).
				_, refBlock, expected := syntheticNativeFixtureFor(t, failed, era.typ, nil)
				want, err := decodeHistoryTransaction(expected, refBlock, "mainnet")
				if err != nil {
					t.Fatal(err)
				}
				_, block, _ := syntheticNativeFixtureFor(t, failed, era.typ, func(f map[uint]any) {
					f[14] = []any{signer, other, signer, other}
					f[0] = []any{[]any{b, uint64(2)}, []any{a, uint64(1)}, []any{b, uint64(2)}}
					f[18] = []any{[]any{d, uint64(2)}, []any{c, uint64(1)}, []any{c, uint64(1)}}
					f[13] = []any{[]any{b, uint64(0)}, []any{b, uint64(0)}}
				})
				got, err := decodeHistoryTransaction(block.Transactions[0], block, "mainnet")
				if err != nil {
					t.Fatal(err)
				}
				// Expected differs only by the transaction hash (body bytes changed).
				got.ID, want.ID = "", ""
				for i := range got.Outputs {
					got.Outputs[i].TxHash, got.Outputs[i].Created = "", nil
				}
				for i := range want.Outputs {
					want.Outputs[i].TxHash, want.Outputs[i].Created = "", nil
				}
				got.Metadata, want.Metadata = nil, nil
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("duplicate-set projection differs from deduplicated Ogmios projection\ngot %#v\nwant %#v", got, want)
				}
				if !failed && (len(got.RequiredExtraSignatories) != 2 || len(got.Inputs) != 2 || len(got.References) != 2) {
					t.Fatalf("sets not collapsed: %#v", got)
				}
			})
		}
	}
}

// A reference input that is also a spent input is ledger-legal at PV7-8 and
// PV11+; native history must accept it and project the same facts as Ogmios.
func TestNativeOverlappingSpendAndReferenceInputs(t *testing.T) {
	a, c := bytes.Repeat([]byte{0x11}, 32), bytes.Repeat([]byte{0x33}, 32)
	for _, era := range []struct {
		name string
		typ  uint
	}{{"babbage", ledger.BlockTypeBabbage}, {"conway", ledger.BlockTypeConway}} {
		for _, failed := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/failed=%t", era.name, failed), func(t *testing.T) {
				// Input a#1 is also referenced.
				_, block, expected := syntheticNativeFixtureFor(t, failed, era.typ, func(f map[uint]any) {
					f[18] = []any{[]any{a, uint64(1)}, []any{c, uint64(1)}}
				})
				expected["references"] = []any{store.Document{"transaction": store.Document{"id": hex.EncodeToString(a)}, "index": int64(1)}, store.Document{"transaction": store.Document{"id": hex.EncodeToString(c)}, "index": int64(1)}}
				got, err := decodeHistoryTransaction(block.Transactions[0], block, "mainnet")
				if err != nil {
					t.Fatal(err)
				}
				want, err := decodeHistoryTransaction(expected, block, "mainnet")
				if err != nil {
					t.Fatal(err)
				}
				for _, d := range []*historyTransaction{&got, &want} {
					for i := range d.Outputs {
						d.Outputs[i].TxHash, d.Outputs[i].Created = "", nil
					}
					d.Metadata = nil
				}
				got.ID, want.ID = "", ""
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("native overlap projection differs from Ogmios projection\ngot %#v\nwant %#v", got, want)
				}
				if failed {
					if len(got.References) != 0 {
						t.Fatalf("failed transaction kept references: %#v", got)
					}
					return
				}
				overlap := cardano.Ref{TxHash: hex.EncodeToString(a), Index: 1}
				if len(got.References) != 2 || !slices.Contains(got.References, overlap) || !slices.Contains(got.Inputs, overlap) {
					t.Fatalf("overlap not retained in both sets: %#v", got)
				}
			})
		}
	}
}

// A single repeated key must project to the same one-key set as the key listed
// once, so fill-actor evidence (history.go persists this exact slice) is equal.
func TestNativeRepeatedSingleRequiredSignerEqualsOnce(t *testing.T) {
	key := bytes.Repeat([]byte{0x55}, 28)
	project := func(keys ...[]byte) []string {
		_, block, _ := syntheticNativeFixtureFor(t, false, ledger.BlockTypeBabbage, func(f map[uint]any) {
			list := make([]any, 0, len(keys))
			for _, k := range keys {
				list = append(list, k)
			}
			f[14] = list
		})
		got, err := decodeHistoryTransaction(block.Transactions[0], block, "mainnet")
		if err != nil {
			t.Fatal(err)
		}
		return got.RequiredExtraSignatories
	}
	once, twice := project(key), project(key, key)
	if len(once) != 1 || !reflect.DeepEqual(once, twice) || once[0] != hex.EncodeToString(key) {
		t.Fatalf("once %v twice %v", once, twice)
	}
}

func TestNativeHistoryRefsDedupesAndUsesNumericIndexOrder(t *testing.T) {
	h0f, ha0, hf0 := strings.Repeat("0f", 32), strings.Repeat("a0", 32), strings.Repeat("f0", 32)
	in := []common.TransactionInput{
		shelley.NewShelleyTransactionInput(hf0, 1), shelley.NewShelleyTransactionInput(h0f, 10), shelley.NewShelleyTransactionInput(h0f, 2),
		shelley.NewShelleyTransactionInput(hf0, 1), shelley.NewShelleyTransactionInput(h0f, 10), shelley.NewShelleyTransactionInput(h0f, 9),
		shelley.NewShelleyTransactionInput(ha0, 0),
	}
	got := nativeHistoryRefs(in)
	want := [][2]any{{h0f, int64(2)}, {h0f, int64(9)}, {h0f, int64(10)}, {ha0, int64(0)}, {hf0, int64(1)}}
	if len(got) != len(want) {
		t.Fatalf("got %d refs, want %d: %v", len(got), len(want), got)
	}
	for i, w := range want {
		d := got[i].(store.Document)
		if store.String(d["transaction"].(store.Document), "id") != w[0] || d["index"] != w[1] {
			t.Fatalf("ref %d = %v, want %v", i, d, w)
		}
	}
	if len(in) != 7 {
		t.Fatal("input slice mutated")
	}
}

func TestNativeDecodeErrorNamesTransactionAndBlock(t *testing.T) {
	var decodeErr error
	// An era-independent strict-validator failure: the history network is mainnet
	// but this output address carries the testnet network nibble.
	o, _, _ := syntheticNativeFixtureFor(t, false, ledger.BlockTypeBabbage, func(f map[uint]any) {
		f[1] = []any{map[uint]any{0: append([]byte{0x60}, bytes.Repeat([]byte{0x66}, 28)...), 1: uint64(5)}}
		delete(f, 16)
	}, &decodeErr)
	if decodeErr == nil {
		t.Fatal("expected strict validation rejection")
	}
	native, err := ledger.NewBlockFromCbor(o.BlockType, o.Original.CBOR)
	if err != nil {
		t.Fatal(err)
	}
	want := "invalid native history transaction " + native.Transactions()[0].Hash().String() + " in block " + strconv.FormatInt(o.Point.Slot, 10) + "/" + o.Point.Hash + ": "
	if !strings.HasPrefix(decodeErr.Error(), want) {
		t.Fatalf("got %q want prefix %q", decodeErr, want)
	}
}

func TestMetadataRepairDecodeErrorNamesTransactionAndBlock(t *testing.T) {
	_, b, raw := syntheticNativeFixture(t, false)
	id := store.String(raw, "id")
	for name, doc := range map[string]store.Document{"named": {"id": id, "outputs": 1}, "unnamed": {"id": "nope", "outputs": 1}} {
		t.Run(name, func(t *testing.T) {
			_, innerErr := decodeHistoryTransaction(doc, b, "mainnet")
			if innerErr == nil {
				t.Fatal("expected malformed transaction rejection")
			}
			_, err := decodeRepairTransaction(doc, b, "mainnet")
			want := "invalid history transaction " + id + " in block "
			if name == "unnamed" {
				want = "invalid history transaction <unknown> in block "
			}
			want += strconv.FormatInt(b.Slot, 10) + "/" + b.Hash + ": "
			if err == nil || !strings.HasPrefix(err.Error(), want) {
				t.Fatalf("got %v want prefix %q", err, want)
			}
			if errors.Unwrap(err) == nil || errors.Unwrap(err).Error() != innerErr.Error() {
				t.Fatalf("inner error lost: %v", err)
			}
		})
	}
}
