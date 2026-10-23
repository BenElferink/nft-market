package cardano

import (
	"bytes"
	"math/big"
	"strings"
	"testing"

	"github.com/fxamacker/cbor/v2"
)

func legacyJPGValueModelFixture(t *testing.T, offer bool) UTxO {
	t.Helper()
	var source UTxO
	for _, witness := range legacyWitnesses(t) {
		if witness.Profile == "jpg-legacy-offers" {
			source = witness.Source
		}
	}
	expected := map[any]any{cbor.ByteString(""): marketC(0, uint64(0), map[any]any{cbor.ByteString(""): uint64(4000000)}), cbor.ByteString(strings.Repeat("\xaa", 28)): marketC(0, uint64(2), map[any]any{cbor.ByteString(""): uint64(9007199254740993)})}
	assets := []Asset{{Unit: strings.Repeat("33", 28), Quantity: "7"}, {Unit: strings.Repeat("33", 28) + "44", Quantity: "1"}, {Unit: strings.Repeat("44", 28), Quantity: "18446744073709551615"}}
	coins := "2000000"
	if offer {
		assets, coins = nil, "60000000"
	}
	return legacyPurchaseRebindDatum(t, source, marketC(0, bytes.Repeat([]byte{0x11}, 28), []any{marketC(0, marketAddr(0x11, false, false), expected)}), coins, assets)
}

func TestLegacyJPGValueModelCompleteIdentityAndEconomics(t *testing.T) {
	for _, offer := range []bool{false, true} {
		source := legacyJPGValueModelFixture(t, offer)
		model, err := ParseLegacyJPGValueOrder(source, "mainnet")
		if err != nil {
			t.Fatal(err)
		}
		if model.Manifest.OrderID != "jpg-legacy-offers:"+source.Ref.String() || model.Manifest.Source.DatumHash != source.DatumHash || model.Manifest.Source.Address != source.Address || len(model.Manifest.Offered) != len(source.Assets) || model.Manifest.Obligations[0].Exact.Assets[0].Quantity != "9007199254740993" || model.Manifest.Obligations[0].Wildcards[0].Quantity != "2" {
			t.Fatal("complete source, empty name or raw quantity lost", model)
		}
		if offer {
			if model.Kind != "collection" || model.Price.String() != "60000000" || model.Residual.String() != "56000000" || model.Manifest.Obligations[0].Exact.Lovelace != "4000000" {
				t.Fatal("gross offer escrow was copied from seller residual", model)
			}
		} else if model.Kind != "ask" || model.Price.String() != "4000000" || model.Manifest.Offered[2].Quantity != "18446744073709551615" {
			t.Fatal("basket price or Word64 source changed", model)
		}
		selection := []MarketOrderPaymentSelection{{PayoutIndex: 0, PolicyID: strings.Repeat("aa", 28), Assets: []Asset{{Unit: strings.Repeat("aa", 28), Quantity: "2"}}}}
		payments, err := ResolveMarketOrderPayments(model.Manifest, selection)
		if err != nil || payments[0].Value.Assets[0].Quantity != "9007199254740995" {
			t.Fatal("exact and wildcard obligations were not additive", payments, err)
		}
		payments[0].Value.Assets[0].Quantity = "1"
		if model.Manifest.Obligations[0].Exact.Assets[0].Quantity != "9007199254740993" {
			t.Fatal("resolved selection mutated authenticated source")
		}
	}
}

func TestLegacyJPGValueModelRejectsUnauthenticatedAndInvalidValues(t *testing.T) {
	for _, name := range []string{"datum-hash", "inline", "network", "zero-source", "source-overflow", "duplicate-source", "empty-payouts", "invalid-owner", "nonpositive-escrow", "negative-request"} {
		t.Run(name, func(t *testing.T) {
			source := legacyJPGValueModelFixture(t, false)
			network := "mainnet"
			switch name {
			case "datum-hash":
				source.DatumHash = strings.Repeat("ff", 32)
			case "inline":
				source.DatumType = "inline"
			case "network":
				network = "preprod"
			case "zero-source":
				source.Assets[0].Quantity = "0"
			case "source-overflow":
				source.Assets[0].Quantity = "18446744073709551616"
			case "duplicate-source":
				source.Assets = append(source.Assets, source.Assets[0])
			case "empty-payouts":
				source = legacyPurchaseRebindDatum(t, source, marketC(0, bytes.Repeat([]byte{0x11}, 28), []any{}), source.Lovelace, source.Assets)
			case "invalid-owner":
				source = legacyPurchaseRebindDatum(t, source, marketC(0, bytes.Repeat([]byte{0x11}, 27), []any{}), source.Lovelace, source.Assets)
			case "nonpositive-escrow":
				source = legacyJPGValueModelFixture(t, true)
				source.Lovelace = "4000000"
			case "negative-request":
				wanted := map[any]any{cbor.ByteString(strings.Repeat("\xaa", 28)): marketC(0, uint64(0), map[any]any{cbor.ByteString(""): big.NewInt(-1)})}
				source = legacyPurchaseRebindDatum(t, source, marketC(0, bytes.Repeat([]byte{0x11}, 28), []any{marketC(0, marketAddr(0x11, false, false), wanted)}), source.Lovelace, source.Assets)
			}
			if _, err := ParseLegacyJPGValueOrder(source, network); err == nil {
				t.Fatal("invalid original Value admitted", name)
			}
		})
	}
}
