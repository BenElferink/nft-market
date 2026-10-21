package transactions

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"math/big"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/registry"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/fxamacker/cbor/v2"
)

func foreignTestAddress(t *testing.T, hash string) string {
	t.Helper()
	raw, _ := hex.DecodeString(hash)
	a, err := common.NewAddressFromParts(common.AddressTypeScriptNone, 1, raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	return a.String()
}
func foreignTestDatumAddress(key byte) any {
	return constr(0, constr(0, bytes.Repeat([]byte{key}, 28)), constr(1))
}
func foreignTestJPG(t *testing.T, offer bool) (cardano.UTxO, *cardano.ForeignOrder) {
	t.Helper()
	raw := constr(0, []any{constr(0, foreignTestDatumAddress(0x33), uint64(5_000_000)), constr(0, foreignTestDatumAddress(0x11), uint64(95_000_000))}, bytes.Repeat([]byte{0x11}, 28))
	hash := cardano.JPGV3ScriptHash
	assets := []cardano.Asset{{Unit: strings.Repeat("aa", 28) + "41", Quantity: "1"}}
	coins := "2000000"
	if offer {
		hash = cardano.JPGV2ScriptHash
		assets = nil
		coins = "100000000"
		raw = constr(0, bytes.Repeat([]byte{0x11}, 28), []any{constr(0, foreignTestDatumAddress(0x11), map[cbor.ByteString]any{cbor.ByteString(strings.Repeat("\xaa", 28)): constr(0, uint64(1), map[cbor.ByteString]any{})}), constr(0, foreignTestDatumAddress(0x33), map[cbor.ByteString]any{"": constr(0, uint64(0), map[cbor.ByteString]any{"": uint64(5_000_000)})})})
	}
	u := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("bb", 32), Index: 2}, Address: foreignTestAddress(t, hash), Lovelace: coins, Assets: assets, Datum: hex.EncodeToString(enc(t, raw)), DatumType: "inline"}
	order, err := cardano.DecodeForeignOrder(u, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	return u, order
}
func TestForeignProtocolMinimumIncludesFullInlineOutput(t *testing.T) {
	address := cardano.JPGMarketplaceAddress
	tag := bytes.Repeat([]byte{0x55}, 32)
	got, err := outputMinimum(address, big.NewInt(1), nil, tag, "4310")
	if err != nil {
		t.Fatal(err)
	}
	a, _ := common.NewAddress(address)
	rawAddress, _ := a.Bytes()
	wire := enc(t, map[uint64]any{0: rawAddress, 1: got.Uint64(), 2: []any{uint64(1), cbor.Tag{Number: 24, Content: enc(t, tag)}}})
	want := big.NewInt(int64(160+len(wire)) * 4310)
	if got.Cmp(want) != 0 {
		t.Fatalf("minimum %s want %s", got, want)
	}
	lower, _ := outputMinimum(address, big.NewInt(1), nil, nil, "4310")
	if got.Cmp(lower) <= 0 {
		t.Fatal("inline tag was omitted from minimum")
	}
}
func TestJPGForeignBuyPlanPreservesCompleteSettlementAndSourceEscrow(t *testing.T) {
	f := newFixture(t)
	u, order := foreignTestJPG(t, false)
	plan, err := planForeign(u, order, "buy", "", f.wallet, f.provider.protocol)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Outputs) != 5 || plan.Outputs[0].Label != "Venue fee" || plan.Outputs[3].Label != "Source escrow returned to owner" || plan.Outputs[4].Label != "ADA with your NFT" {
		t.Fatal("settlement layout changed", plan.Outputs)
	}
	if plan.Terms.Seller != "95000000" || plan.Terms.Royalty != "5000000" || plan.Terms.VenueFee != "2040816" || plan.Terms.Deposit != "2000000" || plan.Terms.Escrow != "2000000" || plan.Terms.NFTDeposit != "2000000" || planPrice(plan).String() != "102040816" {
		t.Fatal("incomplete canonical summary", plan.Terms)
	}
	tag, err := cardano.JPGV3PaymentTag(u.Ref)
	if err != nil || !bytes.Equal(plan.Outputs[0].Datum.([]byte), tag) {
		t.Fatal("wrong payment tag")
	}
	// The source-owner refund cannot silently increase the displayed seller sale.
	if plan.Outputs[3].Coins.String() != u.Lovelace || plan.Outputs[3].Address != order.Seller {
		t.Fatal("source escrow recipient changed")
	}
	unlist, err := planForeign(u, order, "unlist", "", f.wallet, f.provider.protocol)
	if err != nil {
		t.Fatal(err)
	}
	if planPrice(unlist).Cmp(order.Price) != 0 || unlist.Terms.Seller != "0" || unlist.Refund.String() != u.Lovelace {
		t.Fatal("refund changed ask price or charged seller proceeds", unlist)
	}
}
func TestJPGExistingOfferUsesWalletNFTAndPreservesSellerResidual(t *testing.T) {
	f := newFixture(t)
	u, order := foreignTestJPG(t, true)
	unit := strings.Repeat("aa", 28) + "42"
	plan, err := planForeign(u, order, "accept-offer", unit, f.wallet, f.provider.protocol)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Outputs) != 3 || plan.Outputs[0].Assets[unit].String() != "1" || plan.Outputs[0].Label != "ADA with the offeror's NFT" || plan.Terms.Seller != "95000000" || plan.Terms.Royalty != "5000000" || plan.Terms.NFTDeposit != "2000000" || plan.Terms.Escrow != u.Lovelace {
		t.Fatal("wrong offer obligations", plan)
	}
	if _, err = planForeign(u, order, "accept-offer", strings.Repeat("cc", 28)+"42", f.wallet, f.provider.protocol); err == nil {
		t.Fatal("foreign offer accepted wrong policy")
	}
	cancel, err := planForeign(u, order, "cancel-offer", "", f.wallet, f.provider.protocol)
	if err != nil || cancel.Refund.String() != u.Lovelace || len(cancel.Outputs) != 1 || len(cancel.Outputs[0].Assets) != 0 {
		t.Fatal("offer cancellation changed original escrow", cancel, err)
	}
}
func TestForeignServicePolicyAndAggroOnlyCreation(t *testing.T) {
	for _, action := range []string{"unlist", "cancel-offer", "accept-offer", "buy", "migrate"} {
		t.Run(action, func(t *testing.T) {
			b := &Build{Action: action}
			switch action {
			case "buy", "unlist":
				b.Listings = []Listing{{Venue: "jpg-v2"}}
			case "migrate":
				b.Listing = &Listing{Venue: "jpg-v2"}
			default:
				b.Offer = &Offer{Venue: "jpg-v2"}
			}
			for _, claimed := range []bool{true, false} {
				required, err := serviceRequired(Request{Intent: Intent{AggroService: claimed, Build: b}}, nil)
				if err != nil || required != (action == "buy" || action == "migrate") {
					t.Fatal("client fee flag changed policy", required, err)
				}
			}
		})
	}
	for _, action := range []string{"list", "offer"} {
		if _, err := serviceRequired(Request{Intent: Intent{Venue: "jpg-v2", Build: &Build{Action: action}}}, nil); err == nil {
			t.Fatal("new third-party creation metadata was accepted", action)
		}
	}
}
func TestPrepareDoesNotOverrideUnverifiedVenueActionGate(t *testing.T) {
	f := newFixture(t)
	u, order := foreignTestJPG(t, false)
	unverified, ok := registry.MarketProfileByID("tokhun-v1")
	if !ok || unverified.Allows("buy") {
		t.Fatal("fixture requires an unverified Tokhun deployment")
	}
	order.Profile = unverified
	u.Address = foreignTestAddress(t, unverified.PaymentHash)
	f.provider.rows = append(f.provider.rows, u)
	l := Listing{Venue: order.Profile.Venue, MarketProfile: order.Profile.ID, MarketAddress: u.Address, Chain: "cardano", UTxO: u.Ref, Asset: Asset{Unit: order.Policy + order.Name, PolicyID: order.Policy, Name: order.Name, Quantity: "1"}, PolicyID: order.Policy, Seller: order.Seller, Price: order.Price.String()}
	intent := Intent{Kind: "buy", AggroService: true, Build: &Build{Action: "buy", Listings: []Listing{l}}}
	_, err := f.service.Prepare(context.Background(), PrepareRequest{Intent: intent, Wallet: Wallet{ChangeAddress: f.wallet}})
	if err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Fatal("unverified action was prepared", err)
	}
	if f.provider.evaluations != 0 || f.provider.submissions != 0 {
		t.Fatal("preparation dispatched a transaction")
	}
}
func TestForeignSettlementRejectsWrongRecipientValueAndDatum(t *testing.T) {
	f := newFixture(t)
	u, order := foreignTestJPG(t, false)
	plan, err := planForeign(u, order, "buy", "", f.wallet, f.provider.protocol)
	if err != nil {
		t.Fatal(err)
	}
	for _, scenario := range []string{"valid", "recipient", "amount", "datum", "asset"} {
		t.Run(scenario, func(t *testing.T) {
			expected := plan.Outputs[0]
			address := expected.Address
			coins := expected.Coins.Uint64()
			datum := expected.Datum
			unit := ""
			if scenario == "recipient" {
				address = f.wallet
			}
			if scenario == "amount" {
				coins++
			}
			if scenario == "datum" {
				datum = bytes.Repeat([]byte{0}, 32)
			}
			if scenario == "asset" {
				unit = f.unit
			}
			f.outputs = []any{output(t, address, coins, unit, 1, datum)}
			f.refresh(t)
			tx, err := cardano.ParseTransaction(f.request.CBOR)
			if err != nil {
				t.Fatal(err)
			}
			c := &check{tx: tx, usedOutputs: map[int]bool{}}
			_, err = c.matchForeignOutput(expected)
			if (err == nil) != (scenario == "valid") {
				t.Fatal(scenario, err)
			}
		})
	}
}
func TestAtomicMigrationKeepsOwnerAndUsesCurrentRegistryCeiling(t *testing.T) {
	f := newFixture(t)
	u, order := foreignTestJPG(t, false)
	u.Assets[0].Unit = f.unit
	order.Policy = f.unit[:56]
	order.Name = f.unit[56:]
	_ = order
	// Use the wallet's actual key hash and the live authenticated royalty record.
	a, _ := common.NewAddress(f.wallet)
	order.Owner = a.PaymentKeyHash().String()
	order.Seller = f.wallet
	c := &check{s: f.service, r: Request{Wallet: Wallet{ChangeAddress: f.wallet}}, protocol: f.provider.protocol}
	plan, err := c.migrationPlan(context.Background(), u, order, Listing{Price: "100000000"})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Outputs) != 1 || plan.Outputs[0].Address != f.service.Release.Scripts["ask"].Address || plan.Terms.Escrow != u.Lovelace {
		t.Fatal("migration destination differs", plan)
	}
	ask, err := cardano.DecodeAsk(plan.Outputs[0].Datum)
	if err != nil || ask.Seller != order.Owner || ask.Policy != order.Policy || ask.MaxRoyaltyBPS.Sign() != 0 || ask.Continuation != nil {
		t.Fatal("migration did not create a fresh pinned Aggro ask", ask, err)
	}
}

func TestAggroEmptyNameAssetOfferAndBuyValidateEndToEnd(t *testing.T) {
	t.Run("new-asset-offer", func(t *testing.T) {
		f := newOfferFixture(t)
		policy := f.unit[:56]
		f.unit = policy
		key := cardano.KeyHash(f.key.Public().(ed25519.PublicKey))
		f.request.Intent.Build.Target = &Target{Kind: "asset", PolicyID: policy, Name: ""}
		f.outputs[0] = output(t, f.service.Release.Scripts["bid"].Address, 10_000_000, "", 0, constr(0, decodeHex(t, key), uint64(10_000_000), constr(0, decodeHex(t, policy), []byte{}), constr(1)))
		owner, _ := cardano.FromKeys(strings.Repeat("55", 28), "", "mainnet")
		f.provider.rows = append(f.provider.rows, cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("66", 32)}, Address: owner, Lovelace: "2000000", Assets: []cardano.Asset{{Unit: policy, Quantity: "1"}}})
		f.refresh(t)
		if _, err := f.service.Validate(context.Background(), f.request); err != nil {
			t.Fatal("empty-name asset offer rejected", err)
		}
	})
	t.Run("buy", func(t *testing.T) {
		f := newBuyFixture(t)
		policy := f.unit[:56]
		f.unit = policy
		ask := &f.provider.rows[1]
		ask.Assets = []cardano.Asset{{Unit: policy, Quantity: "1"}}
		ask.Datum = hex.EncodeToString(enc(t, constr(0, decodeHex(t, strings.Repeat("22", 28)), decodeHex(t, policy), []byte{}, uint64(50_000_000), constr(1), constr(1), uint64(2500))))
		listing := &f.request.Intent.Build.Listings[0]
		listing.Asset.Unit = policy
		listing.Asset.Name = ""
		f.outputs[1] = output(t, f.wallet, 2_000_000, policy, 1, payTag(t, ask.Ref, 3))
		f.refresh(t)
		if _, err := f.service.Validate(context.Background(), f.request); err != nil {
			t.Fatal("empty-name NFT buy rejected", err)
		}
	})
}

func TestForeignConfirmationBindsFundingDirectionAndRecipients(t *testing.T) {
	f := newFixture(t)
	u, order := foreignTestJPG(t, true)
	plan, err := planForeign(u, order, "accept-offer", strings.Repeat("aa", 28)+"41", f.wallet, f.provider.protocol)
	if err != nil {
		t.Fatal(err)
	}
	shown := foreignPresentation("accept-offer", f.wallet, plan)
	for _, scenario := range []string{"valid", "credit-to-debit", "hide-funding", "wrong-funding", "wrong-recipient", "add-fee-authority"} {
		t.Run(scenario, func(t *testing.T) {
			actual := append([]Payout(nil), shown...)
			switch scenario {
			case "credit-to-debit":
				actual[0].Side = "debit"
			case "hide-funding":
				actual = actual[:len(actual)-1]
			case "wrong-funding":
				actual[len(actual)-1].Lovelace = "0"
			case "wrong-recipient":
				actual[0].Address = f.wallet
			case "add-fee-authority":
				actual = append(actual, Payout{Address: f.service.Release.ServiceAddress, Lovelace: "0", Label: "Aggro service fee", Side: "debit"})
			}
			c := &check{s: f.service, r: Request{Intent: Intent{Payouts: actual}}}
			err := c.foreignConfirmation(shown, false)
			if (err == nil) != (scenario == "valid") {
				t.Fatal(scenario, err)
			}
		})
	}
}
func TestForeignOrderCountsFollowProfileAcceptanceLimit(t *testing.T) {
	_, order := foreignTestJPG(t, false)
	profile := order.Profile
	profile.MaxOrders = 2
	for count := 1; count <= 3; count++ {
		b := &Build{Action: "buy"}
		for i := 0; i < count; i++ {
			b.Listings = append(b.Listings, Listing{MarketProfile: profile.ID})
		}
		err := enforceForeignOrderCount(profile, b)
		if (err == nil) != (count <= 2) {
			t.Fatal(count, err)
		}
	}
}

func TestForeignOwnerRefundShowsProtocolMinimumTopupWithoutServiceFee(t *testing.T) {
	f := newFixture(t)
	u, order := foreignTestJPG(t, false)
	protocol := f.provider.protocol
	protocol.CoinsPerUtxoByte = "20000"
	for _, action := range []string{"unlist", "cancel-offer"} {
		t.Run(action, func(t *testing.T) {
			plan, err := planForeign(u, order, action, "", f.wallet, protocol)
			if err != nil {
				t.Fatal(err)
			}
			if plan.Refund.Cmp(mustAmount(u.Lovelace)) <= 0 {
				t.Fatal("fixture must require a wallet topup")
			}
			shown := foreignPresentation(action, f.wallet, plan)
			extra := new(big.Int).Sub(plan.Refund, mustAmount(u.Lovelace))
			if len(shown) != 2 || shown[0].Side != "info" || shown[1].Label != "Additional output funding" || shown[1].Side != "debit" || shown[1].Lovelace != extra.String() {
				t.Fatal("wallet minUTxO funding was hidden", shown)
			}
			c := &check{s: f.service, r: Request{Intent: Intent{Payouts: shown}}}
			if err = c.foreignConfirmation(shown, false); err != nil {
				t.Fatal(err)
			}
			c.r.Intent.Payouts = shown[:1]
			if err = c.foreignConfirmation(shown, false); err == nil {
				t.Fatal("hidden owner refund topup accepted")
			}
		})
	}
}
