package transactions

import (
	"context"
	"errors"
	"math/big"
	"reflect"
	"slices"
	"sort"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
)

type legacyJPGValuePlan struct {
	plan      *foreignPlan
	view      []Payout
	requested []cardano.Asset
}

func legacyJPGValueOperands(b *Build) (Listing, *Offer, bool) {
	if b == nil {
		return Listing{}, nil, false
	}
	if (b.Action == "buy" || b.Action == "unlist") && len(b.Listings) == 1 && b.Listings[0].MarketProfile == "jpg-legacy-offers" && b.Listings[0].MarketOrder != nil {
		return b.Listings[0], nil, true
	}
	if (b.Action == "accept-offer" || b.Action == "cancel-offer") && b.Offer != nil && b.Offer.MarketProfile == "jpg-legacy-offers" && b.Offer.MarketOrder != nil {
		return Listing{}, b.Offer, true
	}
	return Listing{}, nil, false
}
func legacyJPGValueMetadata(l Listing, o *Offer, order *cardano.ForeignOrder, manifest *cardano.MarketOrderManifest) error {
	if order.LegacyJPGValue == nil || manifest == nil {
		return errors.New("original legacy JPG complete source manifest missing")
	}
	given := *manifest
	given.SourceAllocations, given.WalletFunding = nil, nil
	if err := cardano.ValidateMarketOrderManifest(given); err != nil {
		return err
	}
	if !sameMarketOrder(&given, &order.LegacyJPGValue.Manifest) {
		return errors.New("original a55f source identity, datum or obligations changed")
	}
	if o != nil {
		if o.RecoveryOnly || len(o.AmountAssets) > 0 || o.Kind != order.Kind || o.PolicyID != order.Policy || o.Name != order.Name || o.Amount != order.Price.String() || o.Offeror != order.Seller {
			return errors.New("legacy JPG offer target or complete escrow changed")
		}
		return validateForeignMetadata(order, o.Venue, o.MarketProfile, o.MarketAddress)
	}
	if l.Price != order.Price.String() || l.RecoveryOnly || l.NativePrice != nil || l.Seller != order.Seller || l.MarketOwnerKey != order.Owner || l.Asset.Unit != l.Asset.PolicyID+l.Asset.Name || l.PolicyID != l.Asset.PolicyID {
		return errors.New("legacy JPG listing source or price changed")
	}
	found := false
	for _, a := range order.LegacyJPGValue.Manifest.Offered {
		found = found || a.Unit == l.Asset.Unit && a.Quantity == l.Asset.Quantity
	}
	if !found {
		return errors.New("focused asset absent from original a55f basket")
	}
	return validateForeignMetadata(order, l.Venue, l.MarketProfile, l.MarketAddress)
}
func makeLegacyJPGValuePlan(s Service, source cardano.UTxO, order *cardano.ForeignOrder, action, wallet string, protocol provider.Protocol, selections []cardano.MarketOrderPaymentSelection) (*legacyJPGValuePlan, error) {
	g := order.LegacyJPGValue
	if g == nil {
		return nil, errors.New("missing original a55f Value source")
	}
	actor, err := paymentKey(wallet, s.Network)
	if err != nil {
		return nil, err
	}
	cancel := action == "unlist" || action == "cancel-offer"
	if cancel && actor != order.Owner || !cancel && actor == order.Owner {
		return nil, errors.New("legacy JPG operation has conflicting owner/taker authority")
	}
	if action == "buy" && order.Kind != "ask" || action == "accept-offer" && order.Kind == "ask" || cancel && len(selections) > 0 {
		return nil, errors.New("legacy JPG source does not support the requested action/selection")
	}
	manifest := g.Manifest
	p := &foreignPlan{UTxO: source, Order: order, MarketOrder: &manifest, PriceAssets: []cardano.Asset{}, NFTDeposit: new(big.Int), Refund: new(big.Int), MinimumFunding: new(big.Int), Terms: &MarketTerms{Payouts: []Payout{}, Seller: "0", Royalty: "0", VenueFee: "0", Deposit: "0", Escrow: source.Lovelace, NFTDeposit: "0"}}
	result := &legacyJPGValuePlan{plan: p, view: []Payout{}, requested: []cardano.Asset{}}
	add := func(address string, raw *big.Int, assets []cardano.Asset, label string, terms bool) (*big.Int, error) {
		value := map[string]*big.Int{}
		for _, a := range assets {
			value[a.Unit] = mustAmount(a.Quantity)
		}
		coins, err := outputMinimum(address, raw, value, nil, protocol.CoinsPerUtxoByte)
		if err != nil || !coins.IsUint64() {
			return nil, errors.New("legacy JPG output exceeds executable ledger bounds")
		}
		p.Outputs = append(p.Outputs, foreignOutput{Address: address, Coins: coins, Assets: value, Label: label})
		if terms {
			p.Terms.Payouts = append(p.Terms.Payouts, Payout{Address: address, Lovelace: coins.String(), Assets: append([]cardano.Asset(nil), assets...), Label: label})
		}
		return coins, nil
	}
	if cancel {
		address := manifest.RefundAddress
		returned, err := add(address, source.Quantity("lovelace"), source.Assets, "Returned to you", false)
		if err != nil {
			return nil, err
		}
		p.Refund.Set(returned)
		p.Terms.Deposit = returned.String()
		p.MinimumFunding.Sub(returned, source.Quantity("lovelace"))
		result.view = append(result.view, Payout{Address: address, Lovelace: returned.String(), Assets: append([]cardano.Asset(nil), source.Assets...), Label: "Returned to you", Side: "info"})
		if action == "unlist" {
			result.view = append(result.view, Payout{Address: "", Lovelace: order.Price.String(), Label: "Ask", Side: "info"})
		}
	} else {
		payments, err := cardano.ResolveMarketOrderPayments(manifest, selections)
		if err != nil {
			return nil, err
		}
		p.GeneralPayments = payments
		requested := map[string]*big.Int{}
		if action == "buy" {
			if s.Release == nil || s.Release.ServiceFeeVersion != "holder-v1" || s.Release.FeeAuthorizationKeyHash == "" || actor == s.Release.FeeAuthorizationKeyHash {
				return nil, errors.New("legacy JPG buy requires pinned private fee authority")
			}
			manifest.SourceAllocations = []cardano.MarketOrderSourceAllocation{{Role: cardano.MarketOrderTaker, Address: wallet, Value: cardano.MarketOrderValue{Lovelace: "0", Assets: append([]cardano.Asset{}, manifest.Offered...)}}, {Role: cardano.MarketOrderMaker, Address: manifest.RefundAddress, Value: cardano.MarketOrderValue{Lovelace: source.Lovelace}}}
		} else {
			manifest.SourceAllocations = []cardano.MarketOrderSourceAllocation{}
			for _, pay := range payments {
				if mustAmount(pay.Value.Lovelace).Sign() > 0 {
					manifest.SourceAllocations = append(manifest.SourceAllocations, cardano.MarketOrderSourceAllocation{Role: cardano.MarketOrderProtocol, Address: pay.Address, Value: cardano.MarketOrderValue{Lovelace: pay.Value.Lovelace}})
				}
			}
			manifest.SourceAllocations = append(manifest.SourceAllocations, cardano.MarketOrderSourceAllocation{Role: cardano.MarketOrderTaker, Address: wallet, Value: cardano.MarketOrderValue{Lovelace: g.Residual.String()}})
		}
		if err = cardano.ValidateMarketOrderManifest(manifest); err != nil {
			return nil, err
		}
		for i, payment := range payments {
			key, _ := paymentKey(payment.Address, s.Network)
			if key == actor || s.Release != nil && (key == s.Release.FeeAuthorizationKeyHash || payment.Address == s.Release.ServiceAddress) {
				return nil, errors.New("legacy JPG recipient aliases taker or private authority")
			}
			for _, a := range payment.Value.Assets {
				if s.isFeeReceiptPolicy(a.Unit[:56]) {
					return nil, errors.New("fee receipt cannot satisfy a legacy JPG price/target")
				}
				if requested[a.Unit] == nil {
					requested[a.Unit] = new(big.Int)
				}
				requested[a.Unit].Add(requested[a.Unit], mustAmount(a.Quantity))
			}
			chunks, err := cardano.SplitMarketOrderPayment(payment)
			if err != nil {
				return nil, err
			}
			if len(p.Outputs)+len(chunks)+3 > 256 {
				return nil, errors.New("legacy JPG exceeds the physical output bound")
			}
			for _, chunk := range chunks {
				coins, err := add(chunk.Address, mustAmount(chunk.Value.Lovelace), chunk.Value.Assets, g.Labels[i], true)
				if err != nil {
					return nil, err
				}
				p.MinimumFunding.Add(p.MinimumFunding, new(big.Int).Sub(coins, mustAmount(chunk.Value.Lovelace)))
				if action == "accept-offer" && len(chunk.Value.Assets) > 0 {
					p.NFTDeposit.Add(p.NFTDeposit, coins)
				}
			}
			amount := mustAmount(payment.Value.Lovelace)
			switch g.Labels[i] {
			case "Seller":
				p.Terms.Seller = new(big.Int).Add(mustAmount(p.Terms.Seller), amount).String()
			case "Collection royalties":
				p.Terms.Royalty = new(big.Int).Add(mustAmount(p.Terms.Royalty), amount).String()
			case "Venue fee":
				p.Terms.VenueFee = new(big.Int).Add(mustAmount(p.Terms.VenueFee), amount).String()
			}
			side := "debit"
			if action == "accept-offer" {
				side = "info"
			}
			result.view = append(result.view, Payout{Address: payment.Address, Lovelace: payment.Value.Lovelace, Label: g.Labels[i], Side: side})
			if len(payment.Value.Assets) > 0 {
				result.view = append(result.view, Payout{Address: payment.Address, Lovelace: "0", Assets: append([]cardano.Asset{}, payment.Value.Assets...), Label: map[bool]string{true: "Requested assets delivered", false: g.Labels[i]}[action == "accept-offer"], Side: "debit"})
			}
		}
		for unit, q := range requested {
			result.requested = append(result.requested, cardano.Asset{Unit: unit, Quantity: q.String()})
		}
		sort.Slice(result.requested, func(i, j int) bool { return result.requested[i].Unit < result.requested[j].Unit })
		if action == "buy" {
			for _, a := range manifest.Offered {
				if s.isFeeReceiptPolicy(a.Unit[:56]) {
					return nil, errors.New("legacy JPG cannot trade fee receipt inventory")
				}
			}
			p.PriceAssets = append([]cardano.Asset{}, result.requested...)
			refund, err := add(manifest.RefundAddress, source.Quantity("lovelace"), nil, "Source escrow returned to owner", true)
			if err != nil {
				return nil, err
			}
			p.Refund.Set(refund)
			p.Terms.Deposit = refund.String()
			p.MinimumFunding.Add(p.MinimumFunding, new(big.Int).Sub(refund, source.Quantity("lovelace")))
			receipt, err := cardano.NewLegacyFeeReceipt(s.Release.FeeAuthorizationKeyHash, source.Ref)
			if err != nil {
				return nil, err
			}
			delivery := append(append([]cardano.Asset{}, manifest.Offered...), cardano.Asset{Unit: receipt.Unit, Quantity: "1"})
			sort.Slice(delivery, func(i, j int) bool { return delivery[i].Unit < delivery[j].Unit })
			deposit, err := add(wallet, twoADA, delivery, "Assets delivered to you", false)
			if err != nil {
				return nil, err
			}
			p.NFTDeposit.Set(deposit)
			result.view = append(result.view, Payout{Address: manifest.RefundAddress, Lovelace: refund.String(), Label: "Source escrow returned to owner", Side: "info"})
		} else {
			proceeds, err := add(wallet, g.Residual, nil, "Seller", true)
			if err != nil {
				return nil, err
			}
			p.MinimumFunding.Add(p.MinimumFunding, new(big.Int).Sub(proceeds, g.Residual))
			p.Terms.Seller = g.Residual.String()
			result.view = append(result.view, Payout{Address: wallet, Lovelace: g.Residual.String(), Label: "Seller", Side: "credit"}, Payout{Address: manifest.RefundAddress, Lovelace: p.NFTDeposit.String(), Label: "ADA with requested assets", Side: "info"})
		}
		p.Terms.NFTDeposit = p.NFTDeposit.String()
	}
	if p.MinimumFunding.Sign() > 0 {
		result.view = append(result.view, Payout{Address: wallet, Lovelace: p.MinimumFunding.String(), Label: "Additional output funding", Side: "debit"})
	}
	if action == "buy" {
		result.view = append(result.view, Payout{Address: wallet, Lovelace: p.NFTDeposit.String(), Label: "ADA with received assets", Side: "debit"}, Payout{Address: wallet, Lovelace: "0", Assets: append([]cardano.Asset{}, manifest.Offered...), Label: "Assets delivered to you", Side: "credit"})
	}
	if len(result.view) > 511 {
		return nil, errors.New("legacy JPG confirmation exceeds the bounded presentation capacity")
	}
	return result, nil
}

func legacyJPGValueIdentity(l Listing, o *Offer) (cardano.Ref, string, string, string, *cardano.MarketOrderManifest) {
	if o != nil {
		return o.UTxO, o.Venue, o.MarketProfile, o.MarketAddress, o.MarketOrder
	}
	return l.UTxO, l.Venue, l.MarketProfile, l.MarketAddress, l.MarketOrder
}
func (s Service) prepareLegacyJPGValue(ctx context.Context, r PrepareRequest, intent Intent, protocol provider.Protocol) (Intent, bool, error) {
	l, o, handled := legacyJPGValueOperands(intent.Build)
	if !handled {
		return intent, false, nil
	}
	b := *intent.Build
	b.Listings = append([]Listing(nil), b.Listings...)
	if o != nil {
		copy := *o
		o = &copy
		b.Offer = o
	}
	intent.Build = &b
	if b.Listing != nil {
		return intent, true, errors.New("original a55f requires one source and ordinary wallet funding")
	}
	id, venue, profile, address, manifest := legacyJPGValueIdentity(l, o)
	source, order, err := resolveForeign(ctx, s, id, venue, profile, address, b.Action)
	if err != nil {
		return intent, true, err
	}
	if order.LegacyJPGValue == nil {
		order, err = cardano.ForeignLegacyJPGValue(source, s.Network)
		if err != nil {
			return intent, true, err
		}
	}
	if err = legacyJPGValueMetadata(l, o, order, manifest); err != nil {
		return intent, true, err
	}
	if len(b.SelectedReceives) > 0 && !reflect.DeepEqual(b.SelectedReceives, order.LegacyJPGValue.Manifest.Offered) {
		return intent, true, errors.New("original a55f receives the complete reviewed source")
	}
	planned, err := makeLegacyJPGValuePlan(s, source, order, b.Action, r.Wallet.ChangeAddress, protocol, b.SelectedPayments)
	if err != nil {
		return intent, true, err
	}
	if o == nil {
		l.MarketTerms, l.MarketOrder, l.PriceAssets = planned.plan.Terms, planned.plan.MarketOrder, planned.plan.PriceAssets
		b.Listings[0] = l
	} else {
		o.MarketTerms, o.MarketOrder = planned.plan.Terms, planned.plan.MarketOrder
	}
	service := []Payout{}
	if b.Action == "buy" {
		for _, p := range intent.Payouts {
			if p.Label == "Aggro service fee" {
				service = append(service, p)
			}
		}
	}
	intent.Payouts = append(planned.view, service...)
	return intent, true, nil
}

// This hook derives the exception only from the actual resolved a55f source.
// A missing manifest cannot fall through into the legacy singleton planner.
func (c *check) bindLegacyJPGValue(ctx context.Context) (bool, error) {
	b := c.r.Intent.Build
	if b == nil {
		return false, nil
	}
	var id cardano.Ref
	if (b.Action == "buy" || b.Action == "unlist") && len(b.Listings) == 1 {
		id = b.Listings[0].UTxO
	} else if (b.Action == "accept-offer" || b.Action == "cancel-offer") && b.Offer != nil {
		id = b.Offer.UTxO
	} else {
		return false, nil
	}
	source, found := c.inputs[id.String()]
	if !found {
		return false, nil
	}
	profile, err := cardano.MarketProfileForAddress(source.Address, c.s.Network)
	if err != nil || profile.ID != "jpg-legacy-offers" {
		return false, nil
	}
	if source.Datum == nil && source.DatumHash != "" {
		source.Datum, err = c.s.Provider.Datum(ctx, source.DatumHash)
		if err != nil {
			return true, err
		}
	}
	order, err := cardano.DecodeForeignOrder(source, c.s.Network)
	if err != nil {
		return false, nil
	}
	l, o, handled := legacyJPGValueOperands(b)
	if order.LegacyJPGValue == nil && handled {
		order, err = cardano.ForeignLegacyJPGValue(source, c.s.Network)
		if err != nil {
			return true, err
		}
	}
	if order.LegacyJPGValue == nil {
		return false, nil
	}
	if !handled {
		return true, errors.New("complete a55f source requires its source-derived manifest")
	}
	_, _, _, _, manifest := legacyJPGValueIdentity(l, o)
	if err = legacyJPGValueMetadata(l, o, order, manifest); err != nil {
		return true, err
	}
	actor, err := paymentKey(c.r.Wallet.ChangeAddress, c.s.Network)
	if err != nil {
		return true, err
	}
	cancel := b.Action == "unlist" || b.Action == "cancel-offer"
	if cancel && actor != order.Owner || !cancel && c.walletKeys[order.Owner] {
		return true, errors.New("a55f actor cannot change maker/taker roles")
	}
	if b.Listing != nil {
		return true, errors.New("a55f cannot include another datum-bearing source")
	}
	c.legacySettlement = &legacySettlementContext{Source: source.Ref, Signer: actor}
	if b.Action == "buy" {
		if c.s.Release == nil || c.s.Release.ServiceFeeVersion != "holder-v1" || c.s.Loyalty == nil || c.r.FeeQuoteID == "" || c.serviceAmount == nil {
			return true, errors.New("a55f buy requires authoritative private fee quote")
		}
		receipt, err := cardano.NewLegacyFeeReceipt(c.s.Release.FeeAuthorizationKeyHash, source.Ref)
		if err != nil {
			return true, err
		}
		if err = cardano.ValidateLegacyFeeReceipt(c.tx, receipt); err != nil {
			return true, err
		}
		c.legacySettlement.Receipt = receipt
	} else if c.tx.Ledger.AssetMint() != nil || len(c.tx.Ledger.Witnesses().NativeScripts()) > 0 {
		return true, errors.New("service-free a55f actions cannot mint or use native policies")
	}
	c.inputs[source.Ref.String()] = source
	return true, c.legacyContext(source, order)
}

func (c *check) settleLegacyJPGValue(ctx context.Context, required bool) (bool, error) {
	l, o, handled := legacyJPGValueOperands(c.r.Intent.Build)
	if !handled {
		return false, nil
	}
	b := c.r.Intent.Build
	if b.Listing != nil {
		return true, errors.New("a55f complete Value requires a single source")
	}
	id, venue, profile, address, manifest := legacyJPGValueIdentity(l, o)
	source, order, err := c.foreignInput(ctx, id, venue, profile, address, b.Action)
	if err != nil {
		return true, err
	}
	if order.LegacyJPGValue == nil {
		order, err = cardano.ForeignLegacyJPGValue(source, c.s.Network)
		if err != nil {
			return true, err
		}
	}
	if err = legacyJPGValueMetadata(l, o, order, manifest); err != nil {
		return true, err
	}
	if c.legacySettlement == nil || c.legacySettlement.Source != source.Ref {
		return true, errors.New("a55f operation has no source-bound V1 authority context")
	}
	if len(b.SelectedReceives) > 0 && !reflect.DeepEqual(b.SelectedReceives, order.LegacyJPGValue.Manifest.Offered) {
		return true, errors.New("a55f complete receive manifest changed")
	}
	planned, err := makeLegacyJPGValuePlan(c.s, source, order, b.Action, c.r.Wallet.ChangeAddress, c.protocol, b.SelectedPayments)
	if err != nil {
		return true, err
	}
	p := planned.plan
	if !sameMarketOrder(manifest, p.MarketOrder) {
		return true, errors.New("a55f final source allocations changed")
	}
	terms := l.MarketTerms
	if o != nil {
		terms = o.MarketTerms
	}
	if !reflect.DeepEqual(terms, p.Terms) || o == nil && !slices.Equal(l.PriceAssets, p.PriceAssets) {
		return true, errors.New("a55f complete payouts, price or minimum funding changed")
	}
	actor, err := paymentKey(c.r.Wallet.ChangeAddress, c.s.Network)
	if err != nil {
		return true, err
	}
	if err = c.requireSigner(actor); err != nil {
		return true, err
	}
	for _, input := range c.inputs {
		if input.Ref == source.Ref {
			continue
		}
		key, err := paymentKey(input.Address, c.s.Network)
		if err != nil || !c.walletKeys[key] || input.DatumType == "inline" || input.DatumHash != "" || input.Datum != nil && input.Datum != "" || input.ReferenceScript != nil {
			return true, errors.New("a55f funding must remain ordinary connected-wallet Value")
		}
	}
	cancel := b.Action == "unlist" || b.Action == "cancel-offer"
	if !cancel {
		for _, row := range order.LegacyJPGValue.Manifest.Obligations {
			if key, err := paymentKey(row.Address, c.s.Network); err == nil && (c.walletKeys[key] || c.s.Release != nil && key == c.s.Release.FeeAuthorizationKeyHash) {
				return true, errors.New("a55f payout aliases connected wallet or private authority")
			}
		}
	}
	for i, output := range p.Outputs {
		index, err := c.matchForeignOutput(output)
		if err != nil {
			return true, err
		}
		if index != i {
			return true, errors.New("a55f complete output plan changed")
		}
	}
	if err = c.foreignRedeemer(source, order, b.Action, 0); err != nil {
		return true, err
	}
	if err = c.foreignConfirmation(planned.view, required); err != nil {
		return true, err
	}
	c.summary.EscrowContribution.Set(source.Quantity("lovelace"))
	if o == nil {
		c.summary.Ask.Set(order.Price)
	} else {
		c.summary.Bid.Set(order.Price)
		if cancel {
			c.summary.Bid.Set(p.Refund)
		}
	}
	if !cancel {
		c.summary.Seller.Set(mustAmount(p.Terms.Seller))
		c.summary.Royalty.Set(mustAmount(p.Terms.Royalty))
		c.summary.VenueFee.Set(mustAmount(p.Terms.VenueFee))
		c.summary.NFTDeposit.Set(p.NFTDeposit)
	}
	if required {
		return true, c.transactionService(serviceFee(1))
	}
	return true, c.transactionService(new(big.Int))
}

// Keep the current singleton native-mint, signer, hash-datum, and global
// conservation checks; new basket shapes add no mint or authorizer exception.
