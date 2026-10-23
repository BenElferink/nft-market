package cardano

import (
	"bytes"
	"encoding/hex"
	"math/big"
	"reflect"
	"strings"
	"testing"

	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
)

func jpgV3BasketFixture(t *testing.T) UTxO {
	t.Helper()
	source := foreignFixture(t, "v3")
	source.Assets = []Asset{{Unit: strings.Repeat("aa", 28), Quantity: "18446744073709551615"}, {Unit: strings.Repeat("aa", 28) + "44", Quantity: "7"}, {Unit: strings.Repeat("bb", 28) + "55", Quantity: "1"}, {Unit: strings.Repeat("cc", 28) + "66", Quantity: "9007199254740993"}}
	raw, _ := hex.DecodeString(source.Datum.(string))
	sum := blake2b.Sum256(raw)
	source.DatumType, source.DatumHash = "hash", hex.EncodeToString(sum[:])
	return source
}
func TestJPGV3BasketPreservesCompleteValueAndOrderedADA(t *testing.T) {
	source := jpgV3BasketFixture(t)
	basket, err := ParseJPGV3Basket(source, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(basket.Manifest.Offered, source.Assets) || basket.Price.String() != "102040816" || basket.Fee.String() != "2040816" || len(basket.Manifest.Obligations) != 2 || basket.Manifest.Obligations[0].Exact.Lovelace != "5000000" {
		t.Fatal("V3 source or ordered economics changed", basket)
	}
	order, err := DecodeForeignOrder(source, "mainnet")
	if err != nil || order.JPGV3Basket == nil || order.RecoveryOnly || len(order.Payouts) != 3 || order.Payouts[0].Label != "Venue fee" {
		t.Fatal("V3 basket was not a priced source", order, err)
	}
	listing, offer, err := DecodeMarket("jpg-v3", source, "mainnet", nil)
	if err != nil || offer != nil {
		t.Fatal(err)
	}
	manifest, ok := listing["marketOrder"].(MarketOrderManifest)
	if !ok || manifest.OrderID != "jpg-v3-ask:"+source.Ref.String() || manifest.Source.Value.Assets[0].Quantity != "18446744073709551615" {
		t.Fatal("lost aggregate identity", listing)
	}
	basket.Manifest.Offered[0].Quantity = "1"
	if source.Assets[0].Quantity != "18446744073709551615" {
		t.Fatal("manifest aliases source asset slice")
	}
}
func TestJPGV3BasketPositiveABIAndOwnerFallback(t *testing.T) {
	for _, amount := range []uint64{1, 49, 18446744073709551615} {
		source := jpgV3BasketFixture(t)
		raw, err := PlutusDataCBOR(marketC(0, []any{marketC(0, marketAddr(0x44, false, true), amount)}, bytes.Repeat([]byte{0x11}, 28)))
		if err != nil {
			t.Fatal(err)
		}
		hash := blake2b.Sum256(raw)
		source.Datum, source.DatumHash = hex.EncodeToString(raw), hex.EncodeToString(hash[:])
		order, err := ParseJPGV3Basket(source, "mainnet")
		if err != nil {
			t.Fatal(amount, err)
		}
		refund, _ := FromKeys(strings.Repeat("11", 28), "", "mainnet")
		want := new(big.Int).SetUint64(amount)
		fee := new(big.Int).Mul(want, big.NewInt(50))
		fee.Quo(fee, big.NewInt(49)).Quo(fee, big.NewInt(50))
		if order.Manifest.RefundAddress != refund || order.Fee.Cmp(fee) != 0 || order.Price.Cmp(new(big.Int).Add(new(big.Int).Set(want), fee)) != 0 {
			t.Fatal("positive V3 fee or enterprise fallback changed")
		}
	}
	for _, name := range []string{"network", "profile", "zero-source", "overflow-source", "duplicate-unit", "datum-hash", "reference-script", "zero-payout", "negative-payout", "overflow-payout", "native-value-payout", "empty-payouts"} {
		t.Run(name, func(t *testing.T) {
			source := jpgV3BasketFixture(t)
			network := "mainnet"
			switch name {
			case "network":
				network = "preprod"
			case "profile":
				source.Address = marketScriptAddress(t, JPGV2ScriptHash)
			case "zero-source":
				source.Assets[0].Quantity = "0"
			case "overflow-source":
				source.Assets[0].Quantity = "18446744073709551616"
			case "duplicate-unit":
				source.Assets = append(source.Assets, source.Assets[0])
			case "datum-hash":
				source.DatumHash = strings.Repeat("00", 32)
			case "reference-script":
				source.ReferenceScript = &Script{Language: "PlutusV2", CBOR: "00"}
			default:
				var amount any = uint64(1)
				rows := []any{}
				if name == "zero-payout" {
					amount = uint64(0)
				}
				if name == "negative-payout" {
					amount = int64(-1)
				}
				if name == "overflow-payout" {
					amount = new(big.Int).Add(new(big.Int).SetUint64(^uint64(0)), big.NewInt(1))
				}
				if name == "native-value-payout" {
					amount = map[any]any{cbor.ByteString("native"): uint64(1)}
				}
				if name != "empty-payouts" {
					rows = []any{marketC(0, marketAddr(0x11, false, false), amount)}
				}
				raw, err := PlutusDataCBOR(marketC(0, rows, bytes.Repeat([]byte{0x11}, 28)))
				if err != nil {
					t.Fatal(err)
				}
				hash := blake2b.Sum256(raw)
				source.Datum, source.DatumHash = hex.EncodeToString(raw), hex.EncodeToString(hash[:])
			}
			if _, err := ParseJPGV3Basket(source, network); err == nil {
				t.Fatal("accepted malformed V3 basket")
			}
		})
	}
}
