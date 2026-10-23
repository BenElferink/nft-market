package cardano

import (
	"encoding/hex"
	"math/big"
	"reflect"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/btcsuite/btcd/btcutil/bech32"
	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
)

func jpgValueAskFixture(t *testing.T, mixed bool) UTxO {
	t.Helper()
	value := func(native uint64, ada uint64) any {
		m := map[any]any{cbor.ByteString(strings.Repeat("\xaa", 28)): marketC(0, uint64(0), map[any]any{cbor.ByteString(""): native})}
		if ada > 0 {
			m[cbor.ByteString("")] = marketC(0, uint64(0), map[any]any{cbor.ByteString(""): ada})
		}
		return m
	}
	ada := uint64(0)
	if mixed {
		ada = 7_000_000
	}
	raw, err := PlutusDataCBOR(marketC(0, legacyPurchaseHex(t, strings.Repeat("11", 28)), []any{marketC(0, marketAddr(0x11, false, false), value(9007199254740993, ada)), marketC(0, marketAddr(0x22, false, true), value(7, 0))}))
	if err != nil {
		t.Fatal(err)
	}
	hash := blake2b.Sum256(raw)
	return UTxO{Ref: Ref{TxHash: strings.Repeat("88", 32), Index: 1}, Address: marketScriptAddress(t, JPGV2ScriptHash), Lovelace: "500000", Assets: []Asset{{Unit: strings.Repeat("33", 28) + "44", Quantity: "1"}}, DatumType: "hash", Datum: hex.EncodeToString(raw), DatumHash: hex.EncodeToString(hash[:])}
}

func TestJPGValueAskExactNativeAndMixedProgram(t *testing.T) {
	evaluate := recoveryV2ProgramEvaluator(t, "jpg-v2-swap")
	for _, mixed := range []bool{false, true} {
		u := jpgValueAskFixture(t, mixed)
		ask, err := ParseJPGValueAsk(u, "mainnet")
		if err != nil {
			t.Fatal(err)
		}
		if ask.PriceAssets[0].Quantity != "9007199254741000" || ask.RefundAddress == "" || (ask.NativePrice != nil) == mixed {
			t.Fatal("lost exact consideration", ask)
		}
		buyer, _ := FromKeys(strings.Repeat("77", 28), strings.Repeat("66", 28), "mainnet")
		pure, err := PlanJPGValueAsk(u, "mainnet", buyer)
		if err != nil {
			t.Fatal(err)
		}
		plan, err := NormalizeJPGValueAsk(pure, "4310")
		if err != nil {
			t.Fatal(err)
		}
		if plan.MinimumFundingLovelace.Sign() <= 0 || plan.Outputs[2].Lovelace.Cmp(ask.SourceLovelace) < 0 || plan.Outputs[3].Assets[0].Unit != ask.Unit {
			t.Fatal("source refund or minimum accounting changed", plan)
		}
		if plan.FundingLovelace.Cmp(new(big.Int).Add(ask.Price, new(big.Int).Add(plan.MinimumFundingLovelace, plan.NFTDepositLovelace))) != 0 {
			t.Fatal("economic price became minimum ADA")
		}
		outputs := []UTxO{}
		for _, out := range plan.Outputs {
			outputs = append(outputs, UTxO{Address: out.Address, Lovelace: out.Lovelace.String(), Assets: out.Assets})
		}
		if err = evaluate(u, marketC(1), outputs, plan.RequiredSigner); err != nil {
			t.Fatal("pinned JPG Accept rejected exact native ask", err)
		}
		changed := append([]UTxO(nil), outputs...)
		changed[0].Assets = append([]Asset(nil), changed[0].Assets...)
		changed[0].Assets[0].Quantity = "9007199254740992"
		if err = evaluate(u, marketC(1), changed, plan.RequiredSigner); err == nil {
			t.Fatal("pinned program accepted native underpayment")
		}
		if !reflect.DeepEqual(pure.Outputs[0].Assets, ask.Payouts[0].Assets) || pure.Outputs[0].Lovelace.String() != ask.Payouts[0].Lovelace.String() {
			t.Fatal("normalization mutated economic obligations")
		}
	}
}

func TestJPGValueAskRejectsSourceAndDatumAmbiguity(t *testing.T) {
	for _, name := range []string{"network", "profile", "ref", "index", "ref-script", "datum-hash", "inline-hash", "bundle", "quantity", "invalid-ada", "wildcard", "no-owner", "negative", "same-nft", "empty-value", "out-of-range-pointer-payout", "out-of-range-pointer-source"} {
		t.Run(name, func(t *testing.T) {
			u := jpgValueAskFixture(t, false)
			network := "mainnet"
			switch name {
			case "network":
				network = "preprod"
			case "profile":
				u.Address = marketScriptAddress(t, JPGV3ScriptHash)
			case "ref":
				u.TxHash = "wrong"
			case "index":
				u.Index = 65536
			case "ref-script":
				u.ReferenceScript = &Script{Language: "PlutusV2", CBOR: "00"}
			case "datum-hash":
				u.DatumHash = strings.Repeat("00", 32)
			case "inline-hash":
				u.DatumType = "inline"
				u.DatumHash = strings.Repeat("00", 32)
			case "bundle":
				u.Assets = append(u.Assets, Asset{Unit: strings.Repeat("bb", 28), Quantity: "1"})
			case "quantity":
				u.Assets[0].Quantity = "2"
			case "out-of-range-pointer-source":
				raw := append([]byte{0x51}, legacyPurchaseHex(t, JPGV2ScriptHash)...)
				raw = append(raw, []byte{0x90, 0x80, 0x80, 0x80, 0, 0, 0}...)
				words, _ := bech32.ConvertBits(raw, 8, 5, true)
				u.Address, _ = bech32.Encode("addr", words)
			case "invalid-ada":
				u.Lovelace = "01"
			default:
				d, _ := AuthenticatedDatum(u)
				_, f, _ := Constr(d)
				row := f[1].([]any)[0]
				_, p, _ := Constr(row)
				m, _ := dataMap(p[1])
				for policy, tuple := range m {
					_, expected, _ := Constr(tuple)
					if name == "wildcard" {
						expected[0] = uint64(1)
					}
					if name == "negative" {
						tokens, _ := dataMap(expected[1])
						for key := range tokens {
							tokens[key] = int64(-1)
						}
					}
					if name == "same-nft" {
						delete(m, policy)
						m[cbor.ByteString(legacyPurchaseHex(t, u.Assets[0].Unit[:56]))] = marketC(0, uint64(0), map[any]any{cbor.ByteString(legacyPurchaseHex(t, u.Assets[0].Unit[56:])): uint64(1)})
					}
				}
				if name == "no-owner" {
					p[0] = marketAddr(0x22, false, false)
				}
				if name == "out-of-range-pointer-payout" {
					p[0] = marketC(0, marketC(0, legacyPurchaseHex(t, strings.Repeat("11", 28))), marketC(0, marketC(1, uint64(0x100000000), uint64(2), uint64(3))))
				}
				if name == "empty-value" {
					p[1] = map[any]any{}
				}
				raw, _ := PlutusDataCBOR(d)
				h := blake2b.Sum256(raw)
				u.Datum = hex.EncodeToString(raw)
				u.DatumHash = hex.EncodeToString(h[:])
			}
			if _, err := ParseJPGValueAsk(u, network); err == nil {
				t.Fatal("invalid source admitted", name)
			}
		})
	}
}

func TestJPGValueAskProjectionOmitsAbsentNativeAssets(t *testing.T) {
	ask := &JPGValueAsk{SourceLovelace: big.NewInt(2_000_000), Payouts: []JPGValuePayout{{Address: "payout", Label: "Seller", Lovelace: big.NewInt(7)}}}
	rows := JPGValueAskTerms(ask)["payouts"].([]store.Document)
	if _, exists := rows[0]["assets"]; exists {
		t.Fatal("optional native assets must be absent, not null")
	}
	u := jpgValueAskFixture(t, false)
	a, err := common.NewAddressFromParts(common.AddressTypeKeyPointer, 1, legacyPurchaseHex(t, strings.Repeat("77", 28)), []byte{1, 2, 3})
	if err != nil {
		t.Fatal(err)
	}
	if plan, err := PlanJPGValueAsk(u, "mainnet", a.String()); err != nil || plan.BuyerAddress != a.String() {
		t.Fatal("bounded pointer buyer identity must remain exact", err)
	}
}

func jpgValueAskQuantityFixture(t *testing.T, quantity, second *big.Int) UTxO {
	t.Helper()
	u := jpgValueAskFixture(t, false)
	value := func(q *big.Int) any {
		return map[any]any{cbor.ByteString(strings.Repeat("\xaa", 28)): marketC(0, uint64(0), map[any]any{cbor.ByteString(""): q})}
	}
	rows := []any{marketC(0, marketAddr(0x11, false, false), value(quantity))}
	if second != nil {
		rows = append(rows, marketC(0, marketAddr(0x22, false, false), value(second)))
	}
	raw, err := PlutusDataCBOR(marketC(0, legacyPurchaseHex(t, strings.Repeat("11", 28)), rows))
	if err != nil {
		t.Fatal(err)
	}
	hash := blake2b.Sum256(raw)
	u.Datum, u.DatumHash = hex.EncodeToString(raw), hex.EncodeToString(hash[:])
	return u
}

func TestJPGValueAskQuantityBoundsKeepNativeAskIdentity(t *testing.T) {
	evaluate := recoveryV2ProgramEvaluator(t, "jpg-v2-swap")
	for _, rawQuantity := range []string{"1", "9223372036854775808", "18446744073709551615"} {
		t.Run(rawQuantity, func(t *testing.T) {
			quantity, _ := new(big.Int).SetString(rawQuantity, 10)
			u := jpgValueAskQuantityFixture(t, quantity, nil)
			order, err := DecodeForeignOrder(u, "mainnet")
			if err != nil || order.JPGValueAsk == nil || order.Kind != "ask" || order.RecoveryOnly || order.Price.Sign() != 0 || order.JPGValueAsk.PriceAssets[0].Quantity != rawQuantity || order.JPGValueAsk.NativePrice.Quantity != rawQuantity {
				t.Fatal("native quantity was misclassified as an ADA offer or recovery source", order, err)
			}
			listing, offer, err := DecodeMarket("jpg-v2", u, "mainnet", nil)
			if err != nil || offer != nil || listing["priceLovelace"] != "0" || listing["recoveryOnly"] != nil || !reflect.DeepEqual(listing["priceAssets"], order.JPGValueAsk.PriceAssets) {
				t.Fatal("public native listing identity or exact quantity lost", listing, offer, err)
			}
			buyer, _ := FromKeys(strings.Repeat("77", 28), "", "mainnet")
			pure, err := PlanJPGValueAsk(u, "mainnet", buyer)
			if err != nil {
				t.Fatal(err)
			}
			plan, err := NormalizeJPGValueAsk(pure, "4310")
			if err != nil {
				t.Fatal(err)
			}
			outputs := []UTxO{}
			for _, out := range plan.Outputs {
				outputs = append(outputs, UTxO{Address: out.Address, Lovelace: out.Lovelace.String(), Assets: out.Assets})
			}
			if err := evaluate(u, marketC(1), outputs, plan.RequiredSigner); err != nil {
				t.Fatal("pinned native quantity boundary rejected", err)
			}
			outputs[0].Assets = nil
			if err := evaluate(u, marketC(1), outputs, plan.RequiredSigner); err == nil {
				t.Fatal("pinned program accepted missing boundary payment")
			}
		})
	}
	maximum, _ := new(big.Int).SetString("18446744073709551615", 10)
	for _, u := range []UTxO{jpgValueAskQuantityFixture(t, new(big.Int).Add(maximum, big.NewInt(1)), nil), jpgValueAskQuantityFixture(t, maximum, big.NewInt(1))} {
		if _, err := ParseJPGValueAsk(u, "mainnet"); err == nil {
			t.Fatal("unsigned exact or aggregate consideration overflow admitted")
		}
		order, err := DecodeForeignOrder(u, "mainnet")
		if err != nil || order.JPGGeneralValue == nil || order.RecoveryOnly {
			t.Fatal("valid aggregate consideration lost the complete-Value split adapter", order, err)
		}
	}
}

func TestJPGValueAskPointerSourcePayoutAndBuyer(t *testing.T) {
	u := jpgValueAskFixture(t, false)
	source, _ := common.NewAddressFromParts(common.AddressTypeScriptPointer, 1, legacyPurchaseHex(t, JPGV2ScriptHash), []byte{0, 0, 0})
	u.Address = source.String()
	d, _ := AuthenticatedDatum(u)
	_, f, _ := Constr(d)
	_, payout, _ := Constr(f[1].([]any)[0])
	payout[0] = marketC(0, marketC(0, legacyPurchaseHex(t, strings.Repeat("11", 28))), marketC(0, marketC(1, uint64(0xffffffff), uint64(0xffff), uint64(0xffff))))
	raw, _ := PlutusDataCBOR(d)
	hash := blake2b.Sum256(raw)
	u.Datum, u.DatumHash = hex.EncodeToString(raw), hex.EncodeToString(hash[:])
	ask, err := ParseJPGValueAsk(u, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	address, err := Address(ask.RefundAddress, "mainnet", true)
	if err != nil || address.Type() != common.AddressTypeKeyPointer {
		t.Fatal("pointer seller lost identity", err)
	}
	buyer, _ := common.NewAddressFromParts(common.AddressTypeKeyPointer, 1, legacyPurchaseHex(t, strings.Repeat("77", 28)), []byte{0, 0, 0})
	plan, err := PlanJPGValueAsk(u, "mainnet", buyer.String())
	if err != nil || plan.BuyerAddress != buyer.String() || plan.Outputs[len(plan.Outputs)-1].Address != buyer.String() {
		t.Fatal("pointer buyer lost identity", err)
	}
}

func TestJPGValueAskRejectsPayoutPointerComponentOverflowBeforeNormalization(t *testing.T) {
	for _, tc := range []struct {
		field int
		value any
	}{{0, uint64(0x100000000)}, {1, uint64(0x10000)}, {2, uint64(0x10000)}, {0, int64(-1)}, {1, int64(-1)}, {2, int64(-1)}} {
		u := jpgValueAskFixture(t, false)
		d, _ := AuthenticatedDatum(u)
		_, fields, _ := Constr(d)
		_, payout, _ := Constr(fields[1].([]any)[0])
		pointer := []any{uint64(0), uint64(0), uint64(0)}
		pointer[tc.field] = tc.value
		payout[0] = marketC(0, marketC(0, legacyPurchaseHex(t, strings.Repeat("11", 28))), marketC(0, marketC(1, pointer...)))
		raw, _ := PlutusDataCBOR(d)
		hash := blake2b.Sum256(raw)
		u.Datum, u.DatumHash = hex.EncodeToString(raw), hex.EncodeToString(hash[:])
		if _, err := ParseJPGValueAsk(u, "mainnet"); err == nil {
			t.Fatal("out-of-range pointer must not be normalized into a different payout", tc.field, tc.value)
		}
	}
}
