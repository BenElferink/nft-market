package transactions

import (
	"bytes"
	"context"
	"encoding/hex"
	"reflect"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/fxamacker/cbor/v2"
)

func TestForeignOfferReceiptTargetsFailBeforeSourceSelection(t *testing.T) {
	f := newFixture(t)
	f.service.Release.ServiceFeeVersion = "holder-v1"
	f.service.Release.FeeAuthorizationKeyHash = strings.Repeat("ab", 28)
	policy, err := cardano.LegacyFeeReceiptPolicy(f.service.Release.FeeAuthorizationKeyHash)
	if err != nil {
		t.Fatal(err)
	}
	u, order := foreignTestJPG(t, true)
	u.Datum = hex.EncodeToString(enc(t, constr(0, bytes.Repeat([]byte{0x11}, 28), []any{
		constr(0, foreignTestDatumAddress(0x11), map[cbor.ByteString]any{cbor.ByteString(string(decodeHex(t, policy))): constr(0, uint64(1), map[cbor.ByteString]any{})}),
		constr(0, foreignTestDatumAddress(0x33), map[cbor.ByteString]any{"": constr(0, uint64(0), map[cbor.ByteString]any{"": uint64(5_000_000)})}),
	})))
	f.provider.rows = append(f.provider.rows, u)
	// Preparation authenticates the offer before choosing a wallet or listed
	// source. Both source variants must reject the exact same receipt target.
	if _, _, err = resolveForeign(context.Background(), f.service, u.Ref, order.Profile.Venue, order.Profile.ID, u.Address, "accept-offer"); err == nil || !strings.Contains(err.Error(), "receipts cannot be traded") {
		t.Fatal("receipt offer was prepared", err)
	}
	c := &check{s: f.service, r: Request{Intent: Intent{Build: &Build{Action: "accept-offer", Offer: &Offer{MarketProfile: order.Profile.ID}}}}, inputs: map[string]cardano.UTxO{u.Ref.String(): u}, scriptInputs: map[string]bool{}}
	if _, _, err = c.foreignInput(context.Background(), u.Ref, order.Profile.Venue, order.Profile.ID, u.Address, "accept-offer"); err == nil || !strings.Contains(err.Error(), "receipts cannot be traded") {
		t.Fatal("receipt offer passed independent input validation", err)
	}
	// Existing receipt-bearing orders can still be recovered/cancelled.
	if _, _, err = resolveForeign(context.Background(), f.service, u.Ref, order.Profile.Venue, order.Profile.ID, u.Address, "cancel-offer"); err != nil {
		t.Fatal("receipt recovery was disabled", err)
	}
}

func TestMixedServicePolicyIsDerivedFromAllSources(t *testing.T) {
	for _, action := range []string{"buy", "unlist"} {
		for _, claim := range []bool{false, true} {
			b := &Build{Action: action, Listings: []Listing{{Venue: "jpg-v3"}, {Venue: "aggro"}}}
			required, err := serviceRequired(Request{Intent: Intent{Build: b, AggroService: claim}}, nil)
			if err != nil || !required {
				t.Fatal("mixed source evaded service policy", action, claim, err)
			}
		}
	}
	b := &Build{Action: "accept-offer", Offer: &Offer{Venue: "jpg-v2", MarketProfile: "jpg-v2-swap"}, Listing: &Listing{Venue: "jpg-v2", MarketProfile: "jpg-v2-swap"}}
	if required, err := serviceRequired(Request{Intent: Intent{Build: b, AggroService: true}}, nil); err != nil || required {
		t.Fatal("pair acquired fee authority", err)
	}
	b.Listing.Venue, b.Listing.MarketProfile = "aggro", ""
	if _, err := serviceRequired(Request{Intent: Intent{Build: b}}, nil); err == nil {
		t.Fatal("incompatible pair admitted")
	}
	b.Listing.Venue, b.Listing.MarketProfile, b.Action = "jpg-v2", "jpg-v2-swap", "cancel-offer"
	if _, err := serviceRequired(Request{Intent: Intent{Build: b}}, nil); err == nil {
		t.Fatal("cancellation gained paired-source authority")
	}
}

func TestAggroMixedPreparationAuthenticatesSourceAndFinancialComponents(t *testing.T) {
	f := newBuyFixture(t)
	l := f.request.Intent.Build.Listings[0]
	u, terms, shown, err := f.service.aggroPreparedTerms(context.Background(), l, "buy", f.request.Wallet)
	if err != nil {
		t.Fatal(err)
	}
	if terms.Escrow != u.Lovelace || terms.Deposit != u.Lovelace || terms.Seller != "50000000" || terms.Royalty != "0" || terms.NFTDeposit != "2000000" || len(shown) != 3 {
		t.Fatal("source deposit mixed with sale price", terms, shown)
	}
	for _, change := range []func(*Listing){func(l *Listing) { l.Seller = f.wallet }, func(l *Listing) { l.MarketProfile = "jpg-v3-ask" }, func(l *Listing) { l.Price = "99999999" }, func(l *Listing) { l.Asset.Unit = strings.Repeat("cc", 28) + "42" }} {
		bad := l
		change(&bad)
		if _, _, _, err := f.service.aggroPreparedTerms(context.Background(), bad, "buy", f.request.Wallet); err == nil {
			t.Fatal("forged Aggro source was prepared", bad)
		}
	}
}

func TestJPGV2PairRefundIsSeparateFromOfferSale(t *testing.T) {
	f := newFixture(t)
	askUTxO, ask := foreignTestJPG(t, false)
	offerUTxO, offer := foreignTestJPG(t, true)
	askUTxO.Ref = cardano.Ref{TxHash: strings.Repeat("bc", 32), Index: 1}
	// JPG V2 ask and offer share one deployed payment script, not V3 Ask.
	ask.Profile = offer.Profile
	ask.Owner, ask.Seller = strings.Repeat("cd", 28), f.wallet
	unit := ask.Policy + ask.Name
	plan, err := planJPGV2Source(askUTxO, ask, offerUTxO, offer, unit)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Outputs) != 1 || plan.Outputs[0].Address != ask.Seller || plan.Outputs[0].Coins.String() != askUTxO.Lovelace || plan.Outputs[0].Assets[unit] != nil || plan.Terms.Seller != "0" || plan.Terms.Royalty != "0" || plan.Terms.NFTDeposit != "0" || plan.Terms.Escrow != askUTxO.Lovelace {
		t.Fatal("source refund contaminated sale", plan)
	}
	if !reflect.DeepEqual(jpgV2SourcePresentation(plan), []Payout{{Address: ask.Seller, Lovelace: askUTxO.Lovelace, Label: "Source escrow returned to owner", Side: "info"}}) {
		t.Fatal("source refund claimed new seller proceeds")
	}
	for _, mutation := range []func(){func() { ask.Owner = offer.Owner }, func() { askUTxO.Ref = offerUTxO.Ref }, func() { ask.Policy = strings.Repeat("ee", 28) }} {
		mutation()
		if _, err := planJPGV2Source(askUTxO, ask, offerUTxO, offer, unit); err == nil {
			t.Fatal("invalid listed source admitted")
		}
		ask.Owner, askUTxO.Ref, ask.Policy = strings.Repeat("cd", 28), cardano.Ref{TxHash: strings.Repeat("bc", 32), Index: 1}, unit[:56]
	}
}

func TestJPGV2PairDoesNotAdmitUnprovenResidualTopUps(t *testing.T) {
	f := newFixture(t)
	u, offer := foreignTestJPG(t, true)
	unit := offer.Policy + "42"
	plan, err := planForeign(u, offer, "accept-offer", unit, f.wallet, f.provider.protocol)
	if err != nil {
		t.Fatal(err)
	}
	if err = exactJPGV2PairProceeds(plan); err != nil {
		t.Fatal("funded pair rejected", err)
	}
	u.Lovelace = "5000001"
	plan, err = planForeign(u, offer, "accept-offer", unit, f.wallet, f.provider.protocol)
	if err != nil {
		t.Fatal("underfunded fixture did not reach minimum normalization", err)
	}
	if plan.Terms.Seller == "1" {
		t.Fatal("fixture did not exercise a seller minimum top-up")
	}
	if err = exactJPGV2PairProceeds(plan); err == nil {
		t.Fatal("unproven listed offer minimum top-up was admitted")
	}
}
