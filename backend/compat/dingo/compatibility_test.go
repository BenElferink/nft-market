// This module qualifies a separate pinned graph, never backend ingestion.
package dingocompat_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"strings"
	"testing"

	// Compile the actual Dingo chain/storage boundary; the runner separately
	// executes upstream real-storage, ledger and Connect regression cases.
	_ "github.com/blinklabs-io/dingo/chain"
	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger"
	"golang.org/x/crypto/blake2b"
)

type vector struct {
	File, Network, Hash, SHA256 string
	Slot                        uint64
	BlockType                   uint
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("../../internal/evidence/testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	b, err = hex.DecodeString(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func checkDigest(t *testing.T, raw []byte, want string) {
	t.Helper()
	h := sha256.Sum256(raw)
	if hex.EncodeToString(h[:]) != want {
		t.Fatal("original fixture SHA-256 changed")
	}
}

// Reuse PR51 originals. This is an offline codec comparison, not a claim that
// the Dingo process has ingested this public mainnet fixture into its devnet.
func TestPinnedPR51OriginalEvidence(t *testing.T) {
	b, err := os.ReadFile("../../internal/evidence/testdata/pr51.json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Blocks, Transactions []vector
		Datums               []struct{ CBOR, Canonical, Hash string }
	}
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	if len(f.Blocks) == 0 || len(f.Transactions) == 0 || len(f.Datums) == 0 {
		t.Fatal("missing PR51 fixtures")
	}
	for _, v := range f.Blocks {
		raw := fixture(t, v.File)
		checkDigest(t, raw, v.SHA256)
		block, err := ledger.NewBlockFromCbor(v.BlockType, raw)
		if err != nil {
			t.Fatal(err)
		}
		if block.Hash().String() != v.Hash || block.SlotNumber() != v.Slot || !bytes.Equal(raw, block.Cbor()) {
			t.Fatal("original block identity changed")
		}
		offsets, err := ledger.ExtractTransactionOffsets(raw)
		if err != nil {
			t.Fatal(err)
		}
		if len(offsets.Transactions) != len(block.Transactions()) {
			t.Fatal("transaction offsets incomplete")
		}
		for i, tx := range block.Transactions() {
			loc := offsets.Transactions[i]
			body := raw[loc.Body.Offset : loc.Body.Offset+loc.Body.Length]
			h := blake2b.Sum256(body)
			if hex.EncodeToString(h[:]) != tx.Hash().String() {
				t.Fatal("original body hash changed")
			}
			// A standalone envelope assembled from block components is not
			// a separately observed original transaction wire payload.
			var envelope []cbor.RawMessage
			if _, err := cbor.Decode(tx.Cbor(), &envelope); err != nil {
				t.Fatal(err)
			}
			if len(envelope) < 2 || !bytes.Equal(body, envelope[0]) {
				t.Fatal("body CBOR normalized")
			}
		}
	}
	for _, v := range f.Transactions {
		raw := fixture(t, v.File)
		checkDigest(t, raw, v.SHA256)
		tx, err := ledger.NewTransactionFromCbor(ledger.TxTypeConway, raw)
		if err != nil {
			t.Fatal(err)
		}
		if tx.Hash().String() != v.Hash || !bytes.Equal(raw, tx.Cbor()) {
			t.Fatal("standalone transaction identity changed")
		}
	}
	for _, v := range f.Datums {
		raw, err := hex.DecodeString(v.CBOR)
		if err != nil {
			t.Fatal(err)
		}
		h := blake2b.Sum256(raw)
		if hex.EncodeToString(h[:]) != v.Hash {
			t.Fatal("noncanonical original datum hash changed")
		}
		canonical, err := hex.DecodeString(v.Canonical)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Equal(raw, canonical) || blake2b.Sum256(canonical) == h {
			t.Fatal("datum fixture no longer checks normalization")
		}
	}
}
