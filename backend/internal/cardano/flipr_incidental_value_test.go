package cardano

import (
	"encoding/hex"
	"github.com/btcsuite/btcd/btcutil/bech32"
	"github.com/fxamacker/cbor/v2"
	"math/big"
	"reflect"
	"strings"
	"testing"
)

func TestFliprIncidentalADASourceKeepsOneMerchandiseUnit(t *testing.T) {
	for _, profile := range []string{"flipr-v1", "flipr-v2"} {
		t.Run(profile, func(t *testing.T) {
			_, source := fliprPurchaseFixture(t, profile, 100000001, 100, 0)
			source.Ref = Ref{TxHash: strings.Repeat("88", 32), Index: 1}
			source.Assets = append(source.Assets, Asset{Unit: strings.Repeat("00", 28), Quantity: "18446744073709551615"}, Asset{Unit: strings.Repeat("00", 28) + "41", Quantity: "7"})
			pure, err := PlanFliprPurchase(source, "mainnet")
			if err != nil {
				t.Fatal(err)
			}
			order, err := DecodeForeignOrder(source, "mainnet")
			if err != nil || order.RecoveryOnly || order.LegacyNamedValue == nil || order.Price.Cmp(pure.Price) != 0 {
				t.Fatal("complete source not recognized", order, err)
			}
			manifest := order.LegacyNamedValue
			if !reflect.DeepEqual(manifest.Offered, []Asset{source.Assets[0]}) || len(manifest.Source.Value.Assets) != 3 || manifest.Source.Value.Lovelace != source.Lovelace {
				t.Fatal("incidental escrow priced as merchandise", manifest)
			}
			listing, _, err := DecodeMarket("flipr", source, "mainnet", nil)
			if err != nil || listing["marketOrder"] == nil {
				t.Fatal("source review absent", listing, err)
			}
		})
	}
}

func TestFliprIncidentalNativeRefundIsAdditiveToSameUnitPrice(t *testing.T) {
	for _, paymentName := range []string{"", "bb"} {
		t.Run(paymentName, func(t *testing.T) {
			source, buyer := fliprNativeFixture(t, 9007199254740993, paymentName)
			source.Lovelace = "500000"
			payment := strings.Repeat("aa", 28) + paymentName
			source.Assets = append(source.Assets, Asset{Unit: payment, Quantity: "18446744073709551615"}, Asset{Unit: strings.Repeat("00", 28), Quantity: "7"})
			pure, err := PlanFliprNativePurchase(source, buyer, "mainnet")
			if err != nil {
				t.Fatal(err)
			}
			normalized, err := NormalizeFliprNativeBuy(pure, "4310", strings.Repeat("79", 28))
			if err != nil {
				t.Fatal(err)
			}
			refunded := false
			total := new(big.Int)
			for _, p := range normalized.Payouts {
				for _, a := range p.Assets {
					if a.Unit == payment {
						total.Add(total, mustFliprTestAmount(t, a.Quantity))
					}
				}
				if p.Label == "Source escrow returned to owner" {
					refunded = true
					if !reflect.DeepEqual(p.Assets, source.Assets[1:]) || p.Lovelace.Cmp(source.Quantity("lovelace")) <= 0 {
						t.Fatal("lost raw refund or current minimum", p)
					}
				}
			}
			if !refunded || total.Cmp(new(big.Int).Add(source.Quantity(payment), pure.Quantity)) != 0 {
				t.Fatal("source payment unit reused for price", total)
			}
			order, err := ParseForeignFliprNative(source, "mainnet")
			if err != nil || order.RecoveryOnly || order.LegacyNamedValue == nil {
				t.Fatal(order, err)
			}
			m := order.LegacyNamedValue
			if len(m.Source.Value.Assets) != 3 || !reflect.DeepEqual(m.Offered, []Asset{source.Assets[0]}) {
				t.Fatal("incorrect manifest membership", m)
			}
			price := new(big.Int)
			for _, row := range m.Obligations {
				if row.Exact.Lovelace != "0" {
					t.Fatal("output minimum became price")
				}
				for _, asset := range row.Exact.Assets {
					if asset.Unit != payment {
						t.Fatal("refund became consideration")
					}
					price.Add(price, mustFliprTestAmount(t, asset.Quantity))
				}
			}
			if price.Cmp(pure.Quantity) != 0 {
				t.Fatal("price counted more than once", price)
			}
			source.Assets[1].Quantity = "9"
			for _, p := range normalized.Payouts {
				if p.Label == "Source escrow returned to owner" && p.Assets[0].Quantity != "18446744073709551615" {
					t.Fatal("refund aliases source mutation")
				}
			}
			if m.Source.Value.Assets[2].Unit == payment && m.Source.Value.Assets[2].Quantity == "9" {
				t.Fatal("manifest aliases source mutation")
			}
		})
	}
}
func mustFliprTestAmount(t *testing.T, raw string) *big.Int {
	t.Helper()
	q, ok := new(big.Int).SetString(raw, 10)
	if !ok {
		t.Fatal(raw)
	}
	return q
}

func TestFliprIncidentalNativeRejectsNonCanonicalOrUnboundSource(t *testing.T) {
	source, buyer := fliprNativeFixture(t, 1001, "")
	source.Assets = append(source.Assets, Asset{Unit: strings.Repeat("aa", 28), Quantity: "7"})
	for _, scenario := range []string{"missing-nft", "two-nft", "zero-extra", "leading-zero", "overflow", "duplicate"} {
		t.Run(scenario, func(t *testing.T) {
			changed := source
			changed.Assets = append([]Asset{}, source.Assets...)
			switch scenario {
			case "missing-nft":
				changed.Assets = changed.Assets[1:]
			case "two-nft":
				changed.Assets[0].Quantity = "2"
			case "zero-extra":
				changed.Assets[1].Quantity = "0"
			case "leading-zero":
				changed.Assets[1].Quantity = "07"
			case "overflow":
				changed.Assets[1].Quantity = "18446744073709551616"
			case "duplicate":
				changed.Assets = append(changed.Assets, changed.Assets[1])
			}
			if _, err := PlanFliprNativePurchase(changed, buyer, "mainnet"); err == nil {
				t.Fatal("invalid complete source admitted", scenario)
			}
		})
	}
}

func TestFliprIncidentalMinimumUsesOriginalPointerBytes(t *testing.T) {
	raw, err := hex.DecodeString("41" + strings.Repeat("66", 28) + "8080808000808000808000")
	if err != nil {
		t.Fatal(err)
	}
	words, err := bech32.ConvertBits(raw, 8, 5, true)
	if err != nil {
		t.Fatal(err)
	}
	address, err := bech32.Encode("addr", words)
	if err != nil {
		t.Fatal(err)
	}
	source, _ := fliprNativeFixture(t, 1001, "")
	source.Assets = append(source.Assets, Asset{Unit: strings.Repeat("aa", 28), Quantity: "7"})
	pure, err := PlanFliprNativePurchase(source, address, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	normalized, err := NormalizeFliprNativeBuy(pure, "4310", strings.Repeat("79", 28))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range normalized.Payouts {
		if p.Label == "NFT delivery" {
			policies := map[any]any{}
			for _, a := range p.Assets {
				policy, _ := hex.DecodeString(a.Unit[:56])
				name, _ := hex.DecodeString(a.Unit[56:])
				key := cbor.ByteString(string(policy))
				names, ok := policies[key].(map[any]any)
				if !ok {
					names = map[any]any{}
					policies[key] = names
				}
				names[cbor.ByteString(string(name))] = mustFliprTestAmount(t, a.Quantity)
			}
			wire, err := Encode([]any{raw, []any{p.Lovelace.Uint64(), policies}})
			if err != nil {
				t.Fatal(err)
			}
			minimum := new(big.Int).Mul(big.NewInt(4310), big.NewInt(int64(160+len(wire))))
			if p.Lovelace.Cmp(minimum) != 0 {
				t.Fatal("pointer bytes omitted from physical minimum", p.Lovelace, minimum)
			}
		}
	}
}
