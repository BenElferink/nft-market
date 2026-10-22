package transactions

import (
	"encoding/hex"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/fxamacker/cbor/v2"
)

func TestConservationAccountsForCompleteAndPartialProtocolBurns(t *testing.T) {
	f := newFixture(t)
	unit := strings.Repeat("aa", 28) + "01"
	for _, tc := range []struct {
		name     string
		burn     int64
		returned uint64
		ok       bool
	}{
		{"complete burn", -3, 0, true},
		{"partial burn", -2, 1, true},
		{"unbacked burn", -4, 0, false},
		{"missing residual", -2, 0, false},
		{"unburned residual", -3, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("cc", 32)}, Address: f.wallet, Lovelace: "3000000", Assets: []cardano.Asset{{Unit: unit, Quantity: "3"}}}
			outputUnit := unit
			if tc.returned == 0 {
				outputUnit = ""
			}
			mint := map[cbor.ByteString]any{cbor.ByteString(string(decodeHex(t, unit[:56]))): map[cbor.ByteString]any{cbor.ByteString(string(decodeHex(t, unit[56:]))): tc.burn}}
			body := map[uint64]any{0: []any{txInput(t, source.Ref)}, 1: []any{output(t, f.wallet, 2_800_000, outputUnit, tc.returned, nil)}, 2: uint64(200_000), 3: uint64(1000), 8: uint64(800), 9: mint}
			tx, err := cardano.ParseTransaction(hex.EncodeToString(enc(t, []any{body, map[uint64]any{}, true, nil})))
			if err != nil {
				t.Fatal(err)
			}
			c := &check{tx: tx, inputs: map[string]cardano.UTxO{source.Ref.String(): source}}
			if err = c.conserve(); (err == nil) != tc.ok {
				t.Fatal("wrong full-Value conservation decision", err)
			}
		})
	}
}
