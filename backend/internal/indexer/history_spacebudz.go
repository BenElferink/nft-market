package indexer

import (
	"encoding/hex"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
	"golang.org/x/crypto/blake2b"
)

// SpaceBudz.io order transactions publish each hash-only datum in metadata
// label 405 (output index -> datum CBOR bytes); their witness set carries none.
// A preimage is admitted only when its blake2b-256 equals the datum hash of the
// output at that index, and only for an authenticated SpaceBudz script output.
// Malformed or absent metadata never fails the block: it reveals nothing.
func historySpaceBudzDatums(t *historyTransaction, labels store.Document, network string) {
	label := mapOf(labels["405"])
	if label == nil {
		return
	}
	encoded, supported, err := historyLabelBytes(label)
	if err != nil || !supported || encoded == nil {
		return
	}
	var value any
	if cardano.Decode(encoded, &value) != nil {
		return
	}
	entries, ok := value.(map[any]any)
	if !ok || len(entries) > len(t.Outputs) {
		return
	}
	for key, raw := range entries {
		index, ok := key.(uint64)
		datum, isBytes := raw.([]byte)
		if !ok || !isBytes || index >= uint64(len(t.Outputs)) || len(datum) == 0 {
			continue
		}
		out := t.Outputs[index]
		if out.DatumHash == "" || out.DatumType == "inline" {
			continue
		}
		if _, known := cardano.SpaceBudzProfileForAddress(out.Address, network); !known {
			continue
		}
		sum := blake2b.Sum256(datum)
		if !strings.EqualFold(hex.EncodeToString(sum[:]), out.DatumHash) {
			continue
		}
		t.Datums[out.DatumHash] = hex.EncodeToString(datum)
	}
}
