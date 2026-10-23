package cardano

import (
	"encoding/hex"
	"fmt"
	"math/big"
	"reflect"
	"strings"
	"testing"

	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
)

func fliprNativeOrderRewrite(t *testing.T, source UTxO, change func([]any)) UTxO {
	t.Helper()
	v, err := Datum(source.Datum)
	if err != nil {
		t.Fatal(err)
	}
	_, fields, ok := Constr(v)
	if !ok {
		t.Fatal("typed native fixture missing")
	}
	change(fields)
	raw, err := PlutusDataCBOR(cbor.Tag{Number: 121, Content: fields})
	if err != nil {
		t.Fatal(err)
	}
	hash := blake2b.Sum256(raw)
	source.Datum, source.DatumHash = hex.EncodeToString(raw), hex.EncodeToString(hash[:])
	return source
}

func TestFliprNativeTypedOwnerRecoveryExecutesFullValue(t *testing.T) {
	evaluate := legacyPurchaseEvaluator(t, "flipr-v2")
	for _, scenario := range []string{"native", "zero-price", "negative-price", "negative-royalty", "negative-extra", "large-royalty", "large-extra", "bundle", "wide-value", "fungible-source", "different-datum-nft"} {
		t.Run(scenario, func(t *testing.T) {
			u, _ := fliprNativeFixture(t, 100000001, "")
			u = fliprNativeOrderRewrite(t, u, func(f []any) {
				switch scenario {
				case "zero-price":
					f[1] = int64(0)
				case "negative-price":
					f[1] = int64(-7)
				case "negative-royalty":
					f[5] = int64(-1)
				case "negative-extra":
					f[9] = int64(-1)
				case "large-royalty":
					f[5] = uint64(1001)
				case "large-extra":
					f[9] = uint64(1001)
				case "different-datum-nft":
					f[2] = legacyPurchaseHex(t, strings.Repeat("a1", 28))
				}
			})
			if scenario == "bundle" {
				u.Assets = append(u.Assets, Asset{Unit: strings.Repeat("bb", 28) + "01", Quantity: "17"})
			}
			if scenario == "wide-value" {
				for i := range 65 {
					u.Assets = append(u.Assets, Asset{Unit: strings.Repeat("bb", 28) + fmt.Sprintf("%04x", i), Quantity: "17"})
				}
			}
			if scenario == "fungible-source" {
				u.Assets[0].Quantity = "5"
			}
			d, err := AuthenticateFliprNativeRecovery(u, "mainnet")
			if err != nil {
				t.Fatal(err)
			}
			owner, _ := FromKeys(d.Owner, strings.Repeat("77", 28), "mainnet")
			plan, err := PlanFliprNativeRecovery(u, "mainnet", owner)
			if err != nil || !reflect.DeepEqual(plan.InputAssets, u.Assets) || plan.InputLovelace.String() != u.Lovelace || plan.RefundAddress != owner {
				t.Fatal("native recovery lost original Value", plan, err)
			}
			outputs := []UTxO{{Address: plan.RefundAddress, Lovelace: plan.InputLovelace.String(), Assets: plan.InputAssets}}
			if err = evaluate(u, plan.Redeemer, outputs, []string{d.Owner}, false, false); err != nil {
				t.Fatal("exact deployed C1 rejected typed recovery", err)
			}
			if err = evaluate(u, plan.Redeemer, outputs, []string{strings.Repeat("99", 28)}, false, false); err == nil {
				t.Fatal("non-owner C1 recovery accepted")
			}
			wrong, _ := FromKeys(strings.Repeat("99", 28), "", "mainnet")
			if _, err = PlanFliprNativeRecovery(u, "mainnet", wrong); err == nil {
				t.Fatal("wrong owner plan accepted")
			}
			order, err := ParseForeignFliprNative(u, "mainnet")
			if err != nil || order.Price.Sign() != 0 || order.Kind != "ask" || order.RecoveryOnly != (scenario != "native" && scenario != "bundle") {
				t.Fatal("typed buy/recovery form classification changed", order, err)
			}
			listing := FliprNativeListingDocument(u, order)
			if order.RecoveryOnly && (listing["nativePrice"] != nil || listing["priceAssets"] != nil || listing["recoveryOnly"] != true) {
				t.Fatal("recovery economics advertised as a purchasable price", listing)
			}
		})
	}
}

func TestFliprNativeTypedRecoveryRejectsMalformedABIAndIdentity(t *testing.T) {
	u, _ := fliprNativeFixture(t, 1001, "bb")
	for _, index := range []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9} {
		t.Run(big.NewInt(int64(index)).String(), func(t *testing.T) {
			changed := fliprNativeOrderRewrite(t, u, func(f []any) {
				if index == 1 || index == 5 || index == 9 {
					f[index] = []byte{0}
				} else {
					f[index] = int64(0)
				}
			})
			if _, err := AuthenticateFliprNativeRecovery(changed, "mainnet"); err == nil {
				t.Fatal("malformed typed field accepted", index)
			}
		})
	}
	for _, scenario := range []string{"wrong-datum-hash", "reference-script", "inline-source", "wrong-ref", "duplicate-value", "wrong-network"} {
		t.Run(scenario, func(t *testing.T) {
			changed, network := u, "mainnet"
			switch scenario {
			case "wrong-datum-hash":
				changed.DatumHash = strings.Repeat("00", 32)
			case "reference-script":
				changed.ReferenceScript = &Script{Language: "PlutusV1", CBOR: "00"}
			case "inline-source":
				changed.DatumType = "inline"
			case "wrong-ref":
				changed.Index = 65536
			case "duplicate-value":
				changed.Assets = append(append([]Asset(nil), changed.Assets...), changed.Assets[0])
			case "wrong-network":
				network = "preprod"
			}
			if _, err := ParseForeignFliprNative(changed, network); err == nil {
				t.Fatal("unauthenticated native source projected", scenario)
			}
		})
	}
}
