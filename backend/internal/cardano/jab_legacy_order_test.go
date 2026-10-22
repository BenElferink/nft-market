package cardano

import (
	"strings"
	"testing"
)

func TestJabLegacyRuntimeOrderUsesAuthenticPurchaseOrRecoveryOnlyMetadata(t *testing.T) {
	seller := jabLegacyTestAddress(t, strings.Repeat("11", 28), strings.Repeat("22", 28))
	source := jabLegacyTestSource(t, jabLegacyTestDatum(t, 100_000_000, nil, seller, ""))
	order, err := ParseJabLegacyOrder(source, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	terms := JabLegacyOrderTerms(order)
	if order.RecoveryOnly || order.Owner != strings.Repeat("11", 28) || order.Seller != seller || order.Price.String() != "100000000" || terms["sellerLovelace"] != "98000000" || terms["venueFeeLovelace"] != "2000000" || terms["depositLovelace"] != "2000000" {
		t.Fatal("incorrect authenticated legacy display/settlement metadata", order, terms)
	}
	nonstandard := jabLegacyTestSource(t, jabLegacyTestDatum(t, -1, nil, seller, ""))
	nonstandard.Assets = append(nonstandard.Assets, Asset{Unit: strings.Repeat("55", 28) + "aa", Quantity: "17"})
	recovery, err := ParseJabLegacyOrder(nonstandard, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	if !recovery.RecoveryOnly || recovery.Price.Sign() != 0 || recovery.Legacy.Sale != nil || recovery.Policy+recovery.Name != source.Assets[0].Unit || recovery.Owner != order.Owner || len(recovery.Payouts) != 0 {
		t.Fatal("nonstandard source acquired purchase semantics", recovery)
	}
	nonstandard.DatumHash = strings.Repeat("00", 32)
	if _, err = ParseJabLegacyOrder(nonstandard, "mainnet"); err == nil {
		t.Fatal("unauthenticated recovery admitted")
	}
}
