package transactions

import (
	"context"
	"errors"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"math/big"
	"reflect"
)

type venueValuePrivatePlan struct {
	pure *cardano.VenueValuePlan
	plan *foreignPlan
	view []Payout
}

func venueValueProfile(profile string) bool {
	return profile == "jab-instant-buy" || profile == "jab-offer" || profile == "wayup-ask"
}
func venueValueOperands(b *Build) (Listing, *Offer, bool) {
	if b == nil {
		return Listing{}, nil, false
	}
	if (b.Action == "buy" || b.Action == "unlist") && len(b.Listings) == 1 && b.Listings[0].MarketOrder != nil && venueValueProfile(b.Listings[0].MarketProfile) {
		return b.Listings[0], nil, true
	}
	if (b.Action == "accept-offer" || b.Action == "cancel-offer") && b.Offer != nil && b.Offer.MarketOrder != nil && venueValueProfile(b.Offer.MarketProfile) {
		return Listing{}, b.Offer, true
	}
	return Listing{}, nil, false
}
func venueValueMetadata(l Listing, o *Offer, live *cardano.ForeignOrder, manifest *cardano.MarketOrderManifest, action string) error {
	if live.VenueValue == nil || manifest == nil {
		return errors.New("complete venue Value manifest missing")
	}
	expected := live.VenueValue.Manifest
	given := *manifest
	// Prepared exits move the whole source to the authenticated active wallet.
	// The final planner compares the complete allocation and owner signer again.
	given.SourceAllocations = nil
	if action == "unlist" || action == "cancel-offer" {
		given.Offered = expected.Offered
		given.RefundAddress = expected.RefundAddress
	}
	if !sameMarketOrder(&given, &expected) {
		return errors.New("complete source identity, datum or obligations differ")
	}
	if o != nil {
		if o.RecoveryOnly || len(o.AmountAssets) > 0 || o.Offeror != live.Seller || o.Kind != live.Kind || o.PolicyID != live.Policy || o.Name != live.Name || o.Amount != live.Price.String() {
			return errors.New("JOB offer economics or target differ")
		}
		return validateForeignMetadata(live, o.Venue, o.MarketProfile, o.MarketAddress)
	}
	if l.Price != live.Price.String() || l.RecoveryOnly || l.NativePrice != nil || len(l.PriceAssets) > 0 || l.Seller != live.Seller || l.MarketOwnerKey != live.Owner || l.Asset.Unit != l.Asset.PolicyID+l.Asset.Name || l.PolicyID != l.Asset.PolicyID {
		return errors.New("complete venue listing metadata differs")
	}
	found := false
	for _, a := range expected.Offered {
		found = found || a.Unit == l.Asset.Unit && a.Quantity == l.Asset.Quantity
	}
	if !found {
		return errors.New("focused asset absent from complete basket")
	}
	return validateForeignMetadata(live, l.Venue, l.MarketProfile, l.MarketAddress)
}
func makeVenueValuePlan(s Service, u cardano.UTxO, order *cardano.ForeignOrder, action, wallet, unit string, protocol provider.Protocol) (*venueValuePrivatePlan, error) {
	pure, e := cardano.PlanVenueValue(u, s.Network, action, wallet, unit)
	if e != nil {
		return nil, e
	}
	for _, a := range u.Assets {
		if action != "buy" {
			continue
		}
		if s.isFeeReceiptPolicy(a.Unit[:56]) {
			return nil, errors.New("fee receipts cannot become traded/refunded venue inventory")
		}
	}
	if action == "accept-offer" && s.isFeeReceiptPolicy(unit[:56]) {
		return nil, errors.New("fee receipts cannot fill a venue offer")
	}
	result := &venueValuePrivatePlan{pure: pure, plan: &foreignPlan{UTxO: u, Order: order, MarketOrder: &pure.Manifest, PriceAssets: []cardano.Asset{}, NFTDeposit: new(big.Int), Refund: new(big.Int).Set(pure.Refund), Terms: &MarketTerms{Payouts: []Payout{}, Seller: "0", Royalty: "0", VenueFee: "0", Deposit: pure.Refund.String(), Escrow: u.Lovelace, NFTDeposit: "0"}}}
	p := result.plan
	cancel := action == "unlist" || action == "cancel-offer"
	minimum := new(big.Int)
	for i, raw := range pure.Outputs {
		value := map[string]*big.Int{}
		for _, a := range raw.Assets {
			value[a.Unit] = mustAmount(a.Quantity)
		}
		coins, e := outputMinimum(raw.Address, raw.Lovelace, value, raw.Datum, protocol.CoinsPerUtxoByte)
		if e != nil {
			return nil, e
		}
		if raw.Address == s.Release.ServiceAddress {
			return nil, errors.New("protocol output aliases Aggro service")
		}
		out := foreignOutput{Address: raw.Address, Coins: coins, Assets: value, Datum: raw.Datum, Label: raw.Label}
		p.Outputs = append(p.Outputs, out)
		p.Terms.Payouts = append(p.Terms.Payouts, Payout{Address: raw.Address, Lovelace: coins.String(), Assets: payoutAssetRows(value), Label: raw.Label})
		if action == "buy" && i == len(pure.Outputs)-1 {
			p.NFTDeposit.Set(coins)
		} else {
			minimum.Add(minimum, new(big.Int).Sub(coins, raw.Lovelace))
		}
		if action == "accept-offer" && raw.Label == "ADA with the offeror's NFT" {
			p.NFTDeposit.Set(coins)
		}
	}
	p.Terms.NFTDeposit = p.NFTDeposit.String()
	v := pure.Order
	if !cancel {
		p.Terms.Seller = v.Seller.String()
		p.Terms.Royalty = v.Royalty.String()
		p.Terms.VenueFee = v.Fee.String()
	}
	if cancel {
		result.view = append(result.view, Payout{Address: wallet, Lovelace: p.Outputs[0].Coins.String(), Assets: cardano.VenueValueAssets(u.Assets), Label: "Returned to you", Side: "info"})
	}
	if action == "buy" {
		for _, pay := range v.Payments {
			result.view = append(result.view, venueValueViewPayment(pay, "debit")...)
		}
		result.view = append(result.view, Payout{Address: v.Manifest.RefundAddress, Lovelace: u.Lovelace, Label: "Source escrow returned to owner", Side: "info"})
	}
	if action == "accept-offer" {
		result.view = append(result.view, Payout{Address: wallet, Lovelace: v.Seller.String(), Label: "Seller", Side: "credit"})
		for _, pay := range v.Payments {
			result.view = append(result.view, venueValueViewPayment(pay, "info")...)
		}
		result.view = append(result.view, Payout{Address: v.Manifest.RefundAddress, Lovelace: "0", Assets: []cardano.Asset{{Unit: unit, Quantity: "1"}}, Label: "Asset delivered to offeror", Side: "debit"}, Payout{Address: v.Manifest.RefundAddress, Lovelace: pure.Refund.String(), Label: "Source escrow returned to owner", Side: "info"}, Payout{Address: v.Manifest.RefundAddress, Lovelace: p.NFTDeposit.String(), Label: "ADA with the offeror's NFT", Side: "info"}, Payout{Address: v.Manifest.RefundAddress, Lovelace: "0", Assets: cardano.VenueValueAssets(u.Assets), Label: "Native escrow returned to maker", Side: "info"})
	}
	if minimum.Sign() > 0 {
		result.view = append(result.view, Payout{Address: wallet, Lovelace: minimum.String(), Label: "Additional output funding", Side: "debit"})
	}
	if action == "buy" {
		result.view = append(result.view, Payout{Address: wallet, Lovelace: p.NFTDeposit.String(), Label: "ADA with received assets", Side: "debit"}, Payout{Address: wallet, Lovelace: "0", Assets: append([]cardano.Asset{}, v.Manifest.Offered...), Label: "Assets delivered to you", Side: "credit"})
	}
	return result, nil
}
func venueValueViewPayment(pay cardano.VenueValueOutput, side string) []Payout {
	rows := []Payout{}
	if pay.Fee != nil && pay.Royalty != nil {
		if pay.Fee.Sign() > 0 {
			rows = append(rows, Payout{Address: pay.Address, Lovelace: pay.Fee.String(), Label: "Venue fee", Side: side})
		}
		if pay.Royalty.Sign() > 0 {
			rows = append(rows, Payout{Address: pay.Address, Lovelace: pay.Royalty.String(), Label: "Collection royalties", Side: side})
		}
		return rows
	}
	return []Payout{{Address: pay.Address, Lovelace: pay.Lovelace.String(), Label: pay.Label, Side: side}}
}

func (s Service) prepareVenueValue(ctx context.Context, r PrepareRequest, intent Intent, protocol provider.Protocol) (Intent, bool, error) {
	l, o, handled := venueValueOperands(intent.Build)
	if !handled {
		return intent, false, nil
	}
	b := intent.Build
	if b.Listing != nil || len(b.SelectedPayments) > 0 {
		return intent, true, errors.New("JOB/Wayup Value actions require one source and no foreign NFT source")
	}
	ref, venue, profile, address := l.UTxO, l.Venue, l.MarketProfile, l.MarketAddress
	manifest := l.MarketOrder
	if o != nil {
		ref, venue, profile, address = o.UTxO, o.Venue, o.MarketProfile, o.MarketAddress
		manifest = o.MarketOrder
	}
	u, order, e := resolveForeign(ctx, s, ref, venue, profile, address, b.Action)
	if e != nil {
		return intent, true, e
	}
	if order.VenueValue == nil {
		order, e = cardano.ForeignVenueValueOrder(u, s.Network)
		if e != nil {
			return intent, true, e
		}
	}
	if e = venueValueMetadata(l, o, order, manifest, b.Action); e != nil {
		return intent, true, e
	}
	if len(b.SelectedReceives) > 0 && !reflect.DeepEqual(b.SelectedReceives, order.VenueValue.Manifest.Offered) {
		return intent, true, errors.New("source basket must be received in full")
	}
	unit := b.AssetUnit
	if o != nil && order.Kind == "asset" {
		unit = order.Policy + order.Name
	}
	plan, e := makeVenueValuePlan(s, u, order, b.Action, r.Wallet.ChangeAddress, unit, protocol)
	if e != nil {
		return intent, true, e
	}
	if o == nil {
		l.MarketTerms, l.MarketOrder, l.Price = plan.plan.Terms, plan.plan.MarketOrder, order.Price.String()
		b.Listings[0] = l
	} else {
		o.MarketTerms, o.MarketOrder = plan.plan.Terms, plan.plan.MarketOrder
	}
	service := []Payout{}
	for _, p := range intent.Payouts {
		if p.Label == "Aggro service fee" {
			service = append(service, p)
		}
	}
	intent.Payouts = append(service, plan.view...)
	return intent, true, nil
}
func (c *check) venueValueSettlement(ctx context.Context, required bool) (bool, error) {
	l, o, handled := venueValueOperands(c.r.Intent.Build)
	if !handled {
		return false, nil
	}
	b := c.r.Intent.Build
	if b.Listing != nil || len(b.SelectedPayments) > 0 {
		return true, errors.New("venue Value settlement requires one exact source")
	}
	ref, venue, profile, address := l.UTxO, l.Venue, l.MarketProfile, l.MarketAddress
	manifest := l.MarketOrder
	if o != nil {
		ref, venue, profile, address = o.UTxO, o.Venue, o.MarketProfile, o.MarketAddress
		manifest = o.MarketOrder
	}
	u, order, e := c.foreignInput(ctx, ref, venue, profile, address, b.Action)
	if e != nil {
		return true, e
	}
	if order.VenueValue == nil {
		order, e = cardano.ForeignVenueValueOrder(u, c.s.Network)
		if e != nil {
			return true, e
		}
	}
	if e = venueValueMetadata(l, o, order, manifest, b.Action); e != nil {
		return true, e
	}
	if len(b.SelectedReceives) > 0 && !reflect.DeepEqual(b.SelectedReceives, order.VenueValue.Manifest.Offered) {
		return true, errors.New("source receive selection changed")
	}
	unit := b.AssetUnit
	if o != nil && order.Kind == "asset" {
		unit = order.Policy + order.Name
	}
	cancel := b.Action == "unlist" || b.Action == "cancel-offer"
	if cancel {
		if e = c.requireForeignOwner(order); e != nil {
			return true, e
		}
	} else if c.walletControlsForeignOwner(order) {
		return true, errors.New("maker cannot fill own Value source")
	}
	if b.Action == "accept-offer" {
		nft, e := c.walletNFT(unit)
		if e != nil {
			return true, e
		}
		key, _ := paymentKey(nft.Address, c.s.Network)
		if e = c.requireSigner(key); e != nil {
			return true, e
		}
	}
	plan, e := makeVenueValuePlan(c.s, u, order, b.Action, c.r.Wallet.ChangeAddress, unit, c.protocol)
	if e != nil {
		return true, e
	}
	if !sameMarketOrder(manifest, plan.plan.MarketOrder) {
		return true, errors.New("complete source allocations changed after confirmation")
	}
	terms := l.MarketTerms
	if o != nil {
		terms = o.MarketTerms
	}
	if !reflect.DeepEqual(terms, plan.plan.Terms) {
		return true, errors.New("complete Value output minima or payouts changed")
	}
	// InstantBuy C1 owner recovery permits inline key funding without changing
	// the complete source/manifest or any trading and offer funding boundary.
	ownerInlineFunding := b.Action == "unlist" && order.Profile.ID == "jab-instant-buy"
	for _, input := range c.inputs {
		if input.Ref == u.Ref {
			continue
		}
		key, e := paymentKey(input.Address, c.s.Network)
		inline := ownerInlineFunding && input.DatumType == "inline"
		if e != nil || !c.walletKeys[key] || input.DatumHash != "" || !inline && (input.Datum != nil && input.Datum != "" || input.DatumType == "inline") || input.ReferenceScript != nil {
			return true, errors.New("venue funding must be connected-wallet Value allowed by this action")
		}
		if inline {
			if _, e = cardano.AuthenticatedDatum(input); e != nil {
				return true, errors.New("inline owner funding datum is unavailable or malformed")
			}
		}
	}
	for _, a := range append([]string{c.r.Wallet.ChangeAddress}, c.r.Wallet.Addresses...) {
		for _, p := range order.VenueValue.Payments {
			if key, e := paymentKey(p.Address, c.s.Network); e == nil {
				actor, _ := paymentKey(a, c.s.Network)
				if !cancel && (key == actor || key == c.s.Release.FeeAuthorizationKeyHash) {
					return true, errors.New("venue payout aliases actor/private authority")
				}
			}
		}
	}
	if !cancel {
		if e = c.requireSigner(plan.pure.Signer); e != nil {
			return true, e
		}
	}
	for i, out := range plan.plan.Outputs {
		found, e := c.matchForeignOutput(out)
		if e != nil {
			return true, e
		}
		if found != i {
			return true, errors.New("venue Value ordered output changed")
		}
	}
	if e = c.foreignRedeemer(u, order, b.Action, 0); e != nil {
		return true, e
	}
	if e = c.foreignConfirmation(plan.view, required); e != nil {
		return true, e
	}
	c.summary.EscrowContribution.Set(mustAmount(u.Lovelace))
	if b.Action == "buy" {
		c.summary.Ask.Set(order.Price)
	} else if o != nil {
		c.summary.Bid.Set(order.Price)
		if cancel {
			c.summary.Bid.Set(plan.plan.Outputs[0].Coins)
		}
	}
	if !cancel {
		c.summary.Seller.Set(order.VenueValue.Seller)
		c.summary.Royalty.Set(order.VenueValue.Royalty)
		c.summary.VenueFee.Set(order.VenueValue.Fee)
		c.summary.NFTDeposit.Set(plan.plan.NFTDeposit)
	}
	if required {
		return true, c.transactionService(serviceFee(1))
	}
	return true, nil
}
