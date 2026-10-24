package dingocompat_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io"
	"os"
	"testing"

	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger"
	"github.com/blinklabs-io/gouroboros/protocol/blockfetch"
)

// The receipt must come from qualify.py's actual pinned local Dingo process.
// This opt-in test is separate from deterministic public PR51 fixture checks.
func TestDingoProcessOriginalBytes(t *testing.T) {
	path := os.Getenv("DINGO_LOCAL_RECEIPT")
	if path == "" {
		t.Skip("run deploy/local/dingo/qualify.py and set DINGO_LOCAL_RECEIPT")
	}
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, 8_000_001))
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) > 8_000_000 {
		t.Fatal("receipt exceeds bound")
	}
	var receipt struct {
		SchemaVersion   int
		NetworkMagic    uint32
		Release, Commit string
		Tip             struct {
			Hash string
			Slot uint64
		}
		Blocks map[string]struct{ NativeBytes []byte }
		Utxos  map[string]struct {
			NativeBytes []byte
			TxoRef      struct {
				Hash  string
				Index uint32
			}
			Cardano struct {
				Address []byte
				Coin    struct{ Int string }
			}
		}
	}
	if err := json.Unmarshal(raw, &receipt); err != nil {
		t.Fatal(err)
	}
	if receipt.SchemaVersion != 1 || receipt.NetworkMagic != 42 || receipt.Release != "v0.87.1" || receipt.Commit != "8d3796436788d4d05f11abc3a27ad51bf4a15895" {
		t.Fatal("wrong receipt provenance/network")
	}
	if len(receipt.Blocks) != 2 || len(receipt.Utxos) != 2 {
		t.Fatal("incomplete API-version comparison")
	}
	for _, version := range []string{"v1alpha", "v1beta"} {
		wire := receipt.Blocks[version].NativeBytes
		if len(wire) == 0 {
			t.Fatal("missing block CBOR is unknown")
		}
		block, err := ledger.NewBlockFromCbor(ledger.BlockTypeConway, wire)
		if err != nil {
			t.Fatal(err)
		}
		if block.Hash().String() != receipt.Tip.Hash || block.SlotNumber() != receipt.Tip.Slot || !bytes.Equal(block.Cbor(), wire) {
			t.Fatal("Dingo original block/Blockfrost identity mismatch")
		}
		var wrapped blockfetch.WrappedBlock
		if _, err := cbor.Decode(wire, &wrapped); err == nil {
			t.Fatal("reassess producer-specific NativeBytes wrapping; pinned Dingo was unwrapped")
		}
		output := receipt.Utxos[version]
		decoded, err := ledger.NewTransactionOutputFromCbor(output.NativeBytes)
		if err != nil {
			t.Fatal(err)
		}
		address, err := decoded.Address().Bytes()
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(decoded.Cbor(), output.NativeBytes) || !bytes.Equal(address, output.Cardano.Address) || decoded.Amount().String() != "900000000000" || output.Cardano.Coin.Int != "900000000000" {
			t.Fatal("Dingo UTxO original/parsed Value mismatch")
		}
		// Genesis outputs are synthetic local allocations, not observed
		// transaction envelopes and not evidence for a mainnet historical sale.
		if hash, err := base64.StdEncoding.DecodeString(output.TxoRef.Hash); err != nil || len(hash) != 32 || output.TxoRef.Index != 0 {
			t.Fatal("invalid faucet outref")
		}
	}
	if !bytes.Equal(receipt.Blocks["v1alpha"].NativeBytes, receipt.Blocks["v1beta"].NativeBytes) {
		t.Fatal("block bytes differ between API versions")
	}
	if !bytes.Equal(receipt.Utxos["v1alpha"].NativeBytes, receipt.Utxos["v1beta"].NativeBytes) {
		t.Fatal("output bytes differ between API versions")
	}
}
