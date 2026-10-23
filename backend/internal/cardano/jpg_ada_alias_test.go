package cardano

import (
	"encoding/hex"
	"math/big"
	"strings"
	"testing"

	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
)

func jpgADAOnlyAliasSource(t *testing.T, nativeAlias bool) UTxO {
	t.Helper()
	source := jpgValueOfferFixture(t, true)
	raw, err := AuthenticatedDatum(source)
	if err != nil {
		t.Fatal(err)
	}
	_, f, _ := Constr(raw)
	rows := f[1].([]any)
	for index, amount := range []uint64{3000000, 4000000} {
		rows = append(rows, marketC(0, marketAddr(0x77, false, index == 1), map[any]any{cbor.ByteString(""): marketC(0, uint64(0), map[any]any{cbor.ByteString(""): amount})}))
	}
	if nativeAlias {
		_, payout, _ := Constr(rows[0])
		rows[0] = marketC(0, marketAddr(0x77, false, false), payout[1])
	}
	raw = marketC(0, f[0], rows)
	wire, err := PlutusDataCBOR(raw)
	if err != nil {
		t.Fatal(err)
	}
	digest := blake2b.Sum256(wire)
	source.Datum, source.DatumHash = hex.EncodeToString(wire), hex.EncodeToString(digest[:])
	return source
}

func TestJPGADAOnlyTakerAliasesPreserveOriginalProgramAndAllocations(t *testing.T) {
	source := jpgADAOnlyAliasSource(t, false)
	actor, _ := FromKeys(strings.Repeat("77", 28), strings.Repeat("66", 28), "mainnet")
	selected := []MarketOrderPaymentSelection{{PayoutIndex: 0, PolicyID: strings.Repeat("aa", 28), Assets: []Asset{{Unit: strings.Repeat("aa", 28), Quantity: "3"}}}}
	order, manifest, payments, err := PlanJPGValueOffer(source, "mainnet", "accept-offer", actor, selected)
	if err != nil {
		t.Fatal(err)
	}
	if order.Price.String() != "100000000" || order.Seller.String() != "85000000" || len(manifest.SourceAllocations) != 5 {
		t.Fatal("ADA role changed source economics", order, manifest)
	}
	outputs := []UTxO{}
	for _, payment := range payments {
		chunks, err := SplitMarketOrderPayment(payment)
		if err != nil {
			t.Fatal(err)
		}
		for _, chunk := range chunks {
			coins := mustJPGValueOfferAmount(chunk.Value.Lovelace)
			if coins.Cmp(big.NewInt(2000000)) < 0 {
				coins.SetInt64(2000000)
			}
			outputs = append(outputs, UTxO{Address: chunk.Address, Lovelace: coins.String(), Assets: chunk.Value.Assets})
		}
	}
	outputs = append(outputs, UTxO{Address: actor, Lovelace: order.Seller.String()})
	if err = recoveryV2ProgramEvaluator(t, "jpg-v2-swap")(source, marketC(1), outputs, strings.Repeat("77", 28)); err != nil {
		t.Fatal("original program rejected ADA-only taker payout", err)
	}
	if payments[2].Address == payments[3].Address || payments[2].Address == actor || payments[3].Address == actor {
		t.Fatal("full stake recipients were normalized")
	}
	paired, err := PlanJPGPairedValue(jpgPairedAskFixture(t), source, "mainnet", actor, selected)
	if err != nil || paired.Offer.Seller.String() != "85000000" || paired.AskManifest.SourceAllocations[len(paired.AskManifest.SourceAllocations)-1].Value.Lovelace != "4000000" {
		t.Fatal("paired ADA aliases changed owner refund or residual", paired, err)
	}
}

func TestJPGADAOnlyAliasDoesNotPermitNativeRecipientOrMakerAliases(t *testing.T) {
	actor, _ := FromKeys(strings.Repeat("77", 28), "", "mainnet")
	selected := []MarketOrderPaymentSelection{{PayoutIndex: 0, PolicyID: strings.Repeat("aa", 28), Assets: []Asset{{Unit: strings.Repeat("aa", 28), Quantity: "3"}}}}
	if _, _, _, err := PlanJPGValueOffer(jpgADAOnlyAliasSource(t, true), "mainnet", "accept-offer", actor, selected); err == nil {
		t.Fatal("native acquisition aliases taker")
	}
	source := jpgADAOnlyAliasSource(t, false)
	owner, _ := FromKeys(strings.Repeat("11", 28), "", "mainnet")
	if _, _, _, err := PlanJPGValueOffer(source, "mainnet", "accept-offer", owner, selected); err == nil {
		t.Fatal("maker accepted own offer")
	}
	if _, _, _, err := PlanJPGValueOffer(source, "mainnet", "accept-offer", actor, nil); err == nil {
		t.Fatal("wildcard payment became implicit")
	}
}
