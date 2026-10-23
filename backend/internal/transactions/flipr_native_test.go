package transactions

import (
	"encoding/hex"
	"math/big"
	"reflect"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"golang.org/x/crypto/blake2b"
)

func fliprNativeRuntimeSource(t *testing.T, owner string, recovery bool) cardano.UTxO {
	t.Helper()
	var quantity any = uint64(9007199254740993)
	var royalty any = uint64(100)
	if recovery {
		quantity, royalty = int64(-7), int64(-1)
	}
	raw := enc(t, constr(0, decodeHex(t, owner), quantity, decodeHex(t, strings.Repeat("33", 28)), []byte{0x44}, decodeHex(t, strings.Repeat("22", 28)), royalty, decodeHex(t, strings.Repeat("aa", 28)), []byte{}, decodeHex(t, strings.Repeat("55", 28)), uint64(5)))
	hash := blake2b.Sum256(raw)
	source := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("88", 32)}, Address: foreignTestAddress(t, cardano.LegacyFliprV2Hash), Lovelace: "7000000", Assets: []cardano.Asset{{Unit: strings.Repeat("33", 28) + "44", Quantity: "1"}}, DatumType: "hash", DatumHash: hex.EncodeToString(hash[:]), Datum: hex.EncodeToString(raw)}
	if recovery {
		source.Assets = append(source.Assets, cardano.Asset{Unit: strings.Repeat("bb", 28) + "01", Quantity: "17"})
	}
	return source
}

func TestFliprNativePrivatePlanMatchesNormalizedValue(t *testing.T) {
	f := newFixture(t)
	f.service.Release.ServiceFeeVersion, f.service.Release.FeeAuthorizationKeyHash = "holder-v1", strings.Repeat("79", 28)
	u := fliprNativeRuntimeSource(t, strings.Repeat("11", 28), false)
	order, err := cardano.ParseForeignFliprNative(u, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	pure, err := cardano.PlanFliprNativePurchase(u, f.wallet, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	want, err := cardano.NormalizeFliprNativeBuy(pure, f.provider.protocol.CoinsPerUtxoByte, f.service.Release.FeeAuthorizationKeyHash)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := planForeignForService(f.service, u, order, "buy", "", f.wallet, f.provider.protocol)
	if err != nil || len(plan.Outputs) != len(want.Payouts) || planPrice(plan).String() != want.PriceLovelace.String() || plan.Terms.Escrow != u.Lovelace || plan.NFTDeposit.String() != want.NFTDepositLovelace.String() {
		t.Fatal("private native plan differs from current exact Value", plan, err)
	}
	for i, output := range plan.Outputs {
		expected := want.Payouts[i]
		value := map[string]*big.Int{}
		for _, asset := range expected.Assets {
			value[asset.Unit] = mustAmount(asset.Quantity)
		}
		if output.Address != expected.Address || output.Coins.Cmp(expected.Lovelace) != 0 || !equalAssets(output.Assets, value) {
			t.Fatal("private output changed raw native terms", output, expected)
		}
	}
	shown := foreignPresentation("buy", f.wallet, plan)
	for _, p := range shown {
		if p.Label == "Source escrow returned to owner" && p.Side != "info" {
			t.Fatal("escrow charged to buyer as additional price", shown)
		}
	}
	listing := Listing{NativePrice: cardano.FliprNativePrice(order.FliprNative), PriceAssets: []cardano.Asset{{Unit: strings.Repeat("aa", 28), Quantity: "9007199254740993"}}}
	if err = checkFliprNativeListing(listing, order); err != nil {
		t.Fatal(err)
	}
	listing.PriceAssets[0].Quantity = "9007199254740992"
	if err = checkFliprNativeListing(listing, order); err == nil {
		t.Fatal("stale native amount accepted")
	}
}

func TestFliprNativePrivateTypedCancellationAndRejection(t *testing.T) {
	f := newFixture(t)
	owner, _ := paymentKey(f.wallet, "mainnet")
	u := fliprNativeRuntimeSource(t, owner, true)
	order, err := cardano.ParseForeignFliprNative(u, "mainnet")
	if err != nil || !order.RecoveryOnly {
		t.Fatal("typed cancellation fixture missing", order, err)
	}
	order.RecoveryAddress = f.wallet
	plan, err := planForeignForService(f.service, u, order, "unlist", "", f.wallet, f.provider.protocol)
	if err != nil || len(plan.Outputs) != 1 || !equalAssets(plan.Outputs[0].Assets, inputAssets(u)) || plan.Outputs[0].Coins.String() != u.Lovelace || planPrice(plan).Sign() != 0 {
		t.Fatal("native recovery lost source Value or invented ADA price", plan, err)
	}
	shown := foreignPresentation("unlist", f.wallet, plan)
	if len(shown) != 1 || shown[0].Side != "info" || !reflect.DeepEqual(shown[0].Assets, payoutAssetRows(inputAssets(u))) {
		t.Fatal("recovery confirmation omitted source assets", shown)
	}
	for _, action := range []string{"buy", "accept-offer", "cancel-offer", "migrate"} {
		if _, err = planForeignForService(f.service, u, order, action, "", f.wallet, f.provider.protocol); err == nil {
			t.Fatal("native recovery acquired unsupported action", action)
		}
	}
	wrong := u
	wrong.DatumHash = strings.Repeat("00", 32)
	if _, err = planForeignForService(f.service, wrong, order, "unlist", "", f.wallet, f.provider.protocol); err == nil {
		t.Fatal("changed source datum accepted")
	}
}
