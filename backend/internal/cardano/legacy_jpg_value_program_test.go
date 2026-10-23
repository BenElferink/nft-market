package cardano

import (
	"bytes"
	"math/big"
	"strings"
	"testing"

	"github.com/fxamacker/cbor/v2"
)

// These tests establish positive a55f behavior directly from the original V1
// bytecode. Its published source revision remains unavailable; no V2 control
// flow, signer exception or datum-input rule is inherited by assumption.
func TestLegacyJPGValueOriginalProgramForms(t *testing.T) {
	var original UTxO
	for _, w := range legacyWitnesses(t) {
		if w.Profile == "jpg-legacy-offers" {
			original = w.Source
		}
	}
	if original.Address == "" {
		t.Fatal("missing original a55f source")
	}
	owner := bytes.Repeat([]byte{0x11}, 28)
	maker, _ := FromKeys(strings.Repeat("11", 28), strings.Repeat("33", 28), "mainnet")
	taker, _ := FromKeys(strings.Repeat("22", 28), strings.Repeat("44", 28), "mainnet")
	fee, _ := FromKeys(strings.Repeat("55", 28), "", "mainnet")
	makerData := marketAddr(0x11, false, false)
	feeData := marketC(0, marketC(0, bytes.Repeat([]byte{0x55}, 28)), marketC(1))
	policy := strings.Repeat("aa", 28)
	unit := policy
	expected := func(named *big.Int, wildcard uint64) any {
		tokens := map[any]any{}
		if named != nil {
			tokens[cbor.ByteString("")] = named
		}
		return map[any]any{cbor.ByteString(strings.Repeat("\xaa", 28)): marketC(0, wildcard, tokens)}
	}
	sourceAssets := []Asset{{Unit: strings.Repeat("33", 28), Quantity: "7"}, {Unit: strings.Repeat("33", 28) + "44", Quantity: "1"}, {Unit: strings.Repeat("44", 28) + "55", Quantity: "9007199254740993"}, {Unit: strings.Repeat("66", 28) + "77", Quantity: "18446744073709551615"}}
	evaluate := legacyPurchaseEvaluator(t, "jpg-legacy-offers")
	for _, name := range []string{"ada-basket", "native-empty-name", "native-mixed", "exact-plus-wildcard", "aggregate-over-word64", "multi-target-offer"} {
		t.Run(name, func(t *testing.T) {
			q := big.NewInt(9007199254740993)
			wildcard := uint64(0)
			if name == "exact-plus-wildcard" {
				q = big.NewInt(2)
				wildcard = 3
			}
			if name == "aggregate-over-word64" {
				q = new(big.Int).SetUint64(^uint64(0))
				wildcard = 1
			}
			wanted := expected(q, wildcard)
			if name == "ada-basket" {
				wanted = legacyPurchaseADAMap(49000000)
			}
			if name == "native-mixed" {
				wanted.(map[any]any)[cbor.ByteString("")] = marketC(0, uint64(0), map[any]any{cbor.ByteString(""): uint64(7000000)})
			}
			payouts := []any{marketC(0, makerData, wanted)}
			if name == "multi-target-offer" {
				payouts = append(payouts, marketC(0, feeData, map[any]any{cbor.ByteString(strings.Repeat("\xbb", 28)): marketC(0, uint64(2), map[any]any{})}))
			}
			assets := append([]Asset{}, sourceAssets...)
			coins := "2000000"
			receipt := true
			if name == "multi-target-offer" {
				assets = nil
				coins = "60000000"
				receipt = false
			}
			source := legacyPurchaseRebindDatum(t, original, marketC(0, owner, payouts), coins, assets)
			outputs := []UTxO{}
			if name == "ada-basket" {
				outputs = append(outputs, UTxO{Address: maker, Lovelace: "49000000"})
			} else {
				total := new(big.Int).Add(new(big.Int).Set(q), new(big.Int).SetUint64(wildcard))
				chunk := new(big.Int).Set(total)
				if !chunk.IsUint64() {
					chunk.SetUint64(^uint64(0))
				}
				outputs = append(outputs, UTxO{Address: maker, Lovelace: "2000000", Assets: []Asset{{Unit: unit, Quantity: chunk.String()}}})
				if total.Cmp(chunk) > 0 {
					outputs = append(outputs, UTxO{Address: maker, Lovelace: "2000000", Assets: []Asset{{Unit: unit, Quantity: new(big.Int).Sub(total, chunk).String()}}})
				}
				if name == "native-mixed" {
					outputs[0].Lovelace = "7000000"
				}
			}
			if name == "multi-target-offer" {
				outputs = append(outputs, UTxO{Address: fee, Lovelace: "2000000", Assets: []Asset{{Unit: strings.Repeat("bb", 28) + "01", Quantity: "2"}}}, UTxO{Address: taker, Lovelace: "60000000"})
			} else {
				outputs = append(outputs, UTxO{Address: maker, Lovelace: coins}, UTxO{Address: taker, Lovelace: "3000000", Assets: append(append([]Asset{}, assets...), Asset{Unit: legacyPurchaseReceipt(t), Quantity: "1"})})
			}
			if err := evaluate(source, marketC(1), outputs, []string{strings.Repeat("22", 28)}, receipt, false); err != nil {
				t.Fatal("valid original V1 Value form rejected", err)
			}
			if err := evaluate(source, marketC(1), outputs, []string{strings.Repeat("22", 28), strings.Repeat("77", 28)}, receipt, false); err == nil {
				t.Fatal("Value form bypassed singleton body signer")
			}
			if err := evaluate(source, marketC(1), outputs, []string{strings.Repeat("22", 28)}, receipt, true); err == nil {
				t.Fatal("Value form bypassed single datum-input rule")
			}
		})
	}
}
