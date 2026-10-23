package evidence_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/evidence"
	"github.com/benelferink/nft-market/backend/migrations"
	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger"
	"golang.org/x/crypto/blake2b"
)

type vector struct {
	File, Network, Hash, SHA256 string
	Slot                        uint64
	BlockType                   uint
}
type contract struct {
	Blocks, Transactions []vector
	Datums               []struct{ CBOR, Canonical, Hash string }
	MigrationSHA256      map[string]string
}

func vectors(t *testing.T) contract {
	t.Helper()
	raw, err := os.ReadFile("testdata/pr51.json")
	if err != nil {
		t.Fatal(err)
	}
	var f contract
	if err = json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	return f
}
func wire(t *testing.T, file string) []byte {
	t.Helper()
	s, err := os.ReadFile("testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}
	b, err := hex.DecodeString(strings.TrimSpace(string(s)))
	if err != nil {
		t.Fatal(err)
	}
	return b
}
func roundtrip(t *testing.T, p evidence.Payload) evidence.Payload {
	t.Helper()
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var out evidence.Payload
	if err = json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if err = out.Verify(); err != nil || out.Key != p.Key || !bytes.Equal(p.CBOR, out.CBOR) {
		t.Fatal("original bytes changed", err)
	}
	return out
}

func TestPR51OriginalBlockAndTransactionBytes(t *testing.T) {
	f := vectors(t)
	for _, v := range f.Blocks {
		raw := wire(t, v.File)
		p, err := evidence.Capture(evidence.Key{Network: v.Network, Kind: evidence.Block, Hash: v.Hash}, raw, evidence.Provenance{Source: "gouroboros-fixture", BlockHash: v.Hash})
		if err != nil {
			t.Fatal(err)
		}
		p = roundtrip(t, p)
		if p.SHA256 != v.SHA256 {
			t.Fatal("block fixture digest changed")
		}
		b, err := ledger.NewBlockFromCbor(v.BlockType, p.CBOR)
		if err != nil {
			t.Fatal(err)
		}
		if b.Hash().String() != v.Hash || b.SlotNumber() != v.Slot || !bytes.Equal(b.Cbor(), raw) {
			t.Fatal("block identity changed")
		}
		offsets, err := ledger.ExtractTransactionOffsets(raw)
		if err != nil {
			t.Fatal(err)
		}
		if len(offsets.Transactions) != len(b.Transactions()) {
			t.Fatal("incomplete transaction offsets")
		}
		for i, tx := range b.Transactions() {
			// A block stores components, not a standalone transaction envelope.
			// Extract original slices; never authenticate tx.Cbor() as a new envelope.
			n := uint32(i)
			loc := offsets.Transactions[i]
			body := raw[loc.Body.Offset : loc.Body.Offset+loc.Body.Length]
			sum := blake2b.Sum256(body)
			if hex.EncodeToString(sum[:]) != tx.Hash().String() {
				t.Fatal("original body hash changed")
			}
			part, err := evidence.Capture(evidence.Key{Network: v.Network, Kind: evidence.TransactionBody, Hash: tx.Hash().String()}, body, evidence.Provenance{Source: "gouroboros-fixture", BlockHash: v.Hash, TransactionIndex: &n})
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(roundtrip(t, part).CBOR, body) {
				t.Fatal("body normalized")
			}
			for _, component := range []struct {
				kind           evidence.Kind
				offset, length uint32
			}{
				{evidence.WitnessSet, loc.Witness.Offset, loc.Witness.Length},
				{evidence.AuxiliaryData, loc.Metadata.Offset, loc.Metadata.Length},
			} {
				// Missing auxiliary data has no original slice. Never manufacture
				// a CBOR null item and label it as captured evidence.
				if component.length == 0 {
					continue
				}
				original := raw[component.offset : component.offset+component.length]
				payload, err := evidence.Capture(evidence.Key{Network: v.Network, Kind: component.kind, Hash: tx.Hash().String()}, original, evidence.Provenance{Source: "gouroboros-fixture", BlockHash: v.Hash, TransactionIndex: &n})
				if err != nil || !bytes.Equal(roundtrip(t, payload).CBOR, original) {
					t.Fatal("component bytes changed", err)
				}
			}

		}
	}
	for _, v := range f.Transactions {
		raw := wire(t, v.File)
		p, err := evidence.Capture(evidence.Key{Network: v.Network, Kind: evidence.Transaction, Hash: v.Hash}, raw, evidence.Provenance{Source: "gouroboros-fixture"})
		if err != nil {
			t.Fatal(err)
		}
		p = roundtrip(t, p)
		if p.SHA256 != v.SHA256 {
			t.Fatal("transaction digest changed")
		}
		tx, err := ledger.NewTransactionFromCbor(ledger.TxTypeConway, p.CBOR)
		if err != nil {
			t.Fatal(err)
		}
		if tx.Hash().String() != v.Hash || !bytes.Equal(tx.Cbor(), raw) {
			t.Fatal("original transaction changed")
		}
	}
}

func TestNoncanonicalPreimageRemainsOriginal(t *testing.T) {
	for _, v := range vectors(t).Datums {
		raw, _ := hex.DecodeString(v.CBOR)
		canonical, _ := hex.DecodeString(v.Canonical)
		var a, b any
		if _, err := cbor.Decode(raw, &a); err != nil {
			t.Fatal(err)
		}
		if _, err := cbor.Decode(canonical, &b); err != nil {
			t.Fatal(err)
		}
		sum := blake2b.Sum256(raw)
		other := blake2b.Sum256(canonical)
		if hex.EncodeToString(sum[:]) != v.Hash || sum == other {
			t.Fatal("preimage hash collapsed")
		}
		p, err := evidence.Capture(evidence.Key{Network: "mainnet", Kind: evidence.Datum, Hash: v.Hash}, raw, evidence.Provenance{Source: "synthetic-vector"})
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(roundtrip(t, p).CBOR, raw) {
			t.Fatal("preimage normalized")
		}
	}
}

func TestPayloadOwnershipCorruptionBoundsAndUnknown(t *testing.T) {
	key := evidence.Key{Network: "mainnet", Kind: evidence.Datum, Hash: strings.Repeat("a", 64)}
	raw := []byte{0xd8, 0x79, 0x80}
	p, err := evidence.Capture(key, raw, evidence.Provenance{Source: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	raw[0] = 0
	if p.CBOR[0] != 0xd8 {
		t.Fatal("caller can mutate captured bytes")
	}
	for _, bad := range [][]byte{nil, {}, make([]byte, evidence.MaxPayloadBytes+1)} {
		if _, err = evidence.Capture(key, bad, evidence.Provenance{Source: "fixture"}); err == nil {
			t.Fatal("empty/oversize bytes admitted")
		}
	}
	p.CBOR[0] ^= 1
	if p.Verify() == nil {
		t.Fatal("corruption admitted")
	}
	if _, err = evidence.Capture(key, raw, evidence.Provenance{Source: "https://secret.invalid"}); err == nil {
		t.Fatal("endpoint admitted as provenance")
	}
	p, err = evidence.Capture(key, []byte{0}, evidence.Provenance{Source: "fixture"})
	if err != nil {
		t.Fatal(err)
	}
	p.SchemaVersion++
	if p.Verify() == nil {
		t.Fatal("unsupported schema admitted")
	}
	for _, bad := range []evidence.Key{
		{Network: "other", Kind: evidence.Datum, Hash: key.Hash},
		{Network: "mainnet", Kind: evidence.Kind("json"), Hash: key.Hash},
		{Network: "mainnet", Kind: evidence.Datum, Hash: strings.Repeat("A", 64)},
	} {
		if bad.Validate() == nil {
			t.Fatal("ambiguous key admitted", bad)
		}
	}
	index := uint32(0)
	componentKey := evidence.Key{Network: "mainnet", Kind: evidence.TransactionBody, Hash: key.Hash}
	if _, err = evidence.Capture(componentKey, []byte{0xa0}, evidence.Provenance{Source: "fixture"}); err == nil {
		t.Fatal("component without ledger position admitted")
	}
	component, err := evidence.Capture(componentKey, []byte{0xa0}, evidence.Provenance{Source: "fixture", BlockHash: strings.Repeat("b", 64), TransactionIndex: &index})
	if err != nil {
		t.Fatal(err)
	}
	index = 7
	if *component.Provenance.TransactionIndex != 0 {
		t.Fatal("caller can mutate component provenance")
	}

}

func TestPR51MigrationsRemainImmutable(t *testing.T) {
	for path, want := range vectors(t).MigrationSHA256 {
		b, err := migrations.Files.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(b)
		if hex.EncodeToString(sum[:]) != want {
			t.Fatalf("applied migration changed: %s", path)
		}
	}
}
