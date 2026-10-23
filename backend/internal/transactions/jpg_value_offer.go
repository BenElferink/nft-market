package transactions

import (
	"context"
	"errors"
	"math/big"
	"reflect"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
)

type jpgValueOfferPlan struct {
	plan *foreignPlan
	view []Payout
}

func jpgValueOfferOperand(b *Build) (*Offer, bool) {
	if b == nil || b.Action != "accept-offer" && b.Action != "cancel-offer" || b.Offer == nil || b.Offer.MarketProfile != "jpg-v2-swap" || b.Offer.MarketOrder == nil || b.Offer.MarketOrder.Profile != "jpg-v2-swap" {
		return nil, false
	}
	return b.Offer, true
}

func checkJPGValueOfferMetadata(o *Offer, live *cardano.ForeignOrder, action string) error {
	if o == nil || o.MarketOrder == nil || live.JPGValueOffer == nil {
		return errors.New("JPG Value offer requires its authenticated manifest")
	}
	expected, given := live.JPGValueOffer.Manifest, *o.MarketOrder
	given.SourceAllocations = nil
	if action == "cancel-offer" {
		given.RefundAddress = expected.RefundAddress
	}
	if !sameMarketOrder(&given, &expected) || o.RecoveryOnly || len(o.AmountAssets) > 0 || o.Amount != live.Price.String() || o.Offeror != live.Seller || o.Kind != live.Kind || o.PolicyID != live.Policy || o.Name != live.Name || o.TargetListing != nil {
		return errors.New("JPG Value offer source, obligations, target or gross ADA escrow differ")
	}
	return validateForeignMetadata(live, o.Venue, o.MarketProfile, o.MarketAddress)
}

func planJPGValueOffer(s Service, source cardano.UTxO, order *cardano.ForeignOrder, action, wallet string, protocol provider.Protocol, selected []cardano.MarketOrderPaymentSelection, walletAddresses ...string) (*jpgValueOfferPlan, error) {
	o, manifest, payments, err := cardano.PlanJPGValueOffer(source, s.Network, action, wallet, selected)
	if err != nil {
		return nil, err
	}
	key, _ := paymentKey(wallet, s.Network)
	if s.Release == nil || key == s.Release.FeeAuthorizationKeyHash {
		return nil, errors.New("JPG offer actor conflicts with private authority")
	}
	walletKeys := map[string]bool{key: true}
	for _, address := range walletAddresses {
		connected, err := paymentKey(address, s.Network)
		if err != nil {
			return nil, err
		}
		walletKeys[connected] = true
	}
	if action == "accept-offer" && (walletKeys[o.Manifest.MakerAuthority] || walletKeys[s.Release.FeeAuthorizationKeyHash]) {
		return nil, errors.New("JPG offer maker/private authority conflicts with connected wallet")
	}
	p := &foreignPlan{UTxO: source, Order: order, MarketOrder: &manifest, NFTDeposit: new(big.Int), Refund: new(big.Int), MinimumFunding: new(big.Int), Terms: &MarketTerms{Payouts: []Payout{}, Seller: "0", Royalty: "0", VenueFee: "0", Deposit: "0", Escrow: source.Lovelace, NFTDeposit: "0"}}
	result := &jpgValueOfferPlan{plan: p}
	add := func(address, label string, economic *big.Int, assets []cardano.Asset) error {
		value := map[string]*big.Int{}
		for _, a := range assets {
			if s.isFeeReceiptPolicy(a.Unit[:56]) {
				return errors.New("fee authorization receipts cannot fulfill a JPG Value offer")
			}
			value[a.Unit] = mustAmount(a.Quantity)
		}
		if address == s.Release.ServiceAddress {
			return errors.New("JPG offer recipient aliases Aggro service")
		}
		coins, err := outputMinimum(address, economic, value, nil, protocol.CoinsPerUtxoByte)
		if err != nil {
			return err
		}
		p.MinimumFunding.Add(p.MinimumFunding, new(big.Int).Sub(coins, economic))
		p.Outputs = append(p.Outputs, foreignOutput{Address: address, Coins: coins, Assets: value, Label: label})
		p.Terms.Payouts = append(p.Terms.Payouts, Payout{Address: address, Lovelace: coins.String(), Assets: payoutAssetRows(value), Label: label})
		if len(assets) > 0 {
			p.NFTDeposit.Add(p.NFTDeposit, coins)
		}
		return nil
	}
	if action == "cancel-offer" {
		if err = add(wallet, "Returned to you", mustAmount(source.Lovelace), nil); err != nil {
			return nil, err
		}
		p.Refund.Set(p.Outputs[0].Coins)
		p.Terms.Deposit = p.Refund.String()
		result.view = append(result.view, Payout{Address: wallet, Lovelace: p.Refund.String(), Label: "Returned to you", Side: "info"})
	} else {
		for index, payment := range payments {
			recipient, _ := paymentKey(payment.Address, s.Network)
			if len(payment.Value.Assets) > 0 && walletKeys[recipient] || recipient == s.Release.FeeAuthorizationKeyHash {
				return nil, errors.New("JPG offer recipient conflicts with taker/private authority")
			}
			chunks, err := cardano.SplitMarketOrderPayment(payment)
			if err != nil || len(p.Outputs)+len(chunks)+1 > 256 {
				return nil, errors.New("JPG offer payment exceeds physical output bounds")
			}
			for _, chunk := range chunks {
				if err = add(chunk.Address, o.Labels[index], mustAmount(chunk.Value.Lovelace), chunk.Value.Assets); err != nil {
					return nil, err
				}
			}
			side := "info"
			if walletKeys[recipient] {
				side = "credit"
			}
			result.view = append(result.view, Payout{Address: payment.Address, Lovelace: payment.Value.Lovelace, Label: o.Labels[index], Side: side})
			if len(payment.Value.Assets) > 0 {
				result.view = append(result.view, Payout{Address: payment.Address, Lovelace: "0", Assets: append([]cardano.Asset{}, payment.Value.Assets...), Label: "Requested assets delivered", Side: "debit"})
			}
			if o.Labels[index] == "Venue fee" {
				p.Terms.VenueFee = new(big.Int).Add(mustAmount(p.Terms.VenueFee), mustAmount(payment.Value.Lovelace)).String()
			}
		}
		if err = add(wallet, "Seller", o.Seller, nil); err != nil {
			return nil, err
		}
		p.Terms.Seller = o.Seller.String()
		p.Terms.NFTDeposit = p.NFTDeposit.String()
		result.view = append(result.view, Payout{Address: wallet, Lovelace: o.Seller.String(), Label: "Seller", Side: "credit"}, Payout{Address: o.Manifest.RefundAddress, Lovelace: p.NFTDeposit.String(), Label: "ADA with requested assets", Side: "info"})
	}
	if p.MinimumFunding.Sign() > 0 {
		result.view = append(result.view, Payout{Address: wallet, Lovelace: p.MinimumFunding.String(), Label: "Additional output funding", Side: "debit"})
	}
	return result, nil
}

func (s Service) prepareJPGValueOffer(ctx context.Context, r PrepareRequest, intent Intent, protocol provider.Protocol) (Intent, bool, error) {
	o, handled := jpgValueOfferOperand(intent.Build)
	if !handled {
		return intent, false, nil
	}
	b := intent.Build
	if b.Action == "accept-offer" && b.Listing != nil {
		return s.prepareJPGPairedValue(ctx, r, intent, protocol)
	}
	if b.Listing != nil || len(b.Listings) != 0 || len(b.SelectedReceives) != 0 || b.AssetUnit != "" {
		return intent, true, errors.New("JPG Value offer requires one source, explicit wildcard payments and ordinary wallet funding")
	}
	u, live, err := resolveForeign(ctx, s, o.UTxO, o.Venue, o.MarketProfile, o.MarketAddress, b.Action)
	if err != nil {
		return intent, true, err
	}
	if live.JPGValueOffer == nil {
		live, err = cardano.ForeignJPGValueOffer(u, s.Network)
		if err != nil {
			return intent, true, err
		}
	}
	if err = checkJPGValueOfferMetadata(o, live, b.Action); err != nil {
		return intent, true, err
	}
	plan, err := planJPGValueOffer(s, u, live, b.Action, r.Wallet.ChangeAddress, protocol, b.SelectedPayments, r.Wallet.Addresses...)
	if err != nil {
		return intent, true, err
	}
	o.MarketOrder, o.MarketTerms = plan.plan.MarketOrder, plan.plan.Terms
	intent.Payouts = plan.view
	return intent, true, nil
}

func (c *check) jpgValueOfferSettlement(ctx context.Context, required bool) (bool, error) {
	o, handled := jpgValueOfferOperand(c.r.Intent.Build)
	if !handled {
		return false, nil
	}
	b := c.r.Intent.Build
	if b.Action == "accept-offer" && b.Listing != nil {
		return c.settleJPGPairedValue(ctx, required)
	}
	if required || b.Listing != nil || len(b.Listings) != 0 || len(b.SelectedReceives) != 0 || b.AssetUnit != "" || c.tx.Ledger.AssetMint() != nil {
		return true, errors.New("JPG Value offer requires a service-free unminted ordinary-wallet transaction")
	}
	u, live, err := c.foreignInput(ctx, o.UTxO, o.Venue, o.MarketProfile, o.MarketAddress, b.Action)
	if err != nil {
		return true, err
	}
	if live.JPGValueOffer == nil {
		live, err = cardano.ForeignJPGValueOffer(u, c.s.Network)
		if err != nil {
			return true, err
		}
	}
	if err = checkJPGValueOfferMetadata(o, live, b.Action); err != nil {
		return true, err
	}
	if b.Action == "cancel-offer" {
		if err = c.requireForeignOwner(live); err != nil {
			return true, err
		}
	} else if c.walletControlsForeignOwner(live) {
		return true, errors.New("maker cannot accept own JPG Value offer")
	}
	for _, obligation := range live.JPGValueOffer.Manifest.Obligations {
		key, err := paymentKey(obligation.Address, c.s.Network)
		if b.Action == "accept-offer" && err == nil && (c.walletKeys[key] && (len(obligation.Exact.Assets) > 0 || len(obligation.Wildcards) > 0) || key == c.s.Release.FeeAuthorizationKeyHash) {
			return true, errors.New("JPG Value offer recipient aliases connected wallet/private authority")
		}
	}
	for _, input := range c.inputs {
		if input.Ref == u.Ref {
			continue
		}
		key, err := paymentKey(input.Address, c.s.Network)
		if err != nil || !c.walletKeys[key] || input.DatumHash != "" || input.Datum != nil && input.Datum != "" || input.DatumType == "inline" || input.ReferenceScript != nil {
			return true, errors.New("JPG Value offer inputs must be ordinary connected-wallet funding")
		}
	}
	plan, err := planJPGValueOffer(c.s, u, live, b.Action, c.r.Wallet.ChangeAddress, c.protocol, b.SelectedPayments, c.r.Wallet.Addresses...)
	if err != nil {
		return true, err
	}
	if !sameMarketOrder(o.MarketOrder, plan.plan.MarketOrder) || !reflect.DeepEqual(o.MarketTerms, plan.plan.Terms) {
		return true, errors.New("JPG Value offer allocations, selection or minimums changed after confirmation")
	}
	actor, _ := paymentKey(c.r.Wallet.ChangeAddress, c.s.Network)
	if err = c.requireSigner(actor); err != nil {
		return true, err
	}
	for index, output := range plan.plan.Outputs {
		found, err := c.matchForeignOutput(output)
		if err != nil || found != index {
			return true, errors.New("JPG Value offer ordered payout or current minimum differs")
		}
	}
	if err = c.foreignRedeemer(u, live, b.Action, 0); err != nil {
		return true, err
	}
	if err = c.foreignConfirmation(plan.view, false); err != nil {
		return true, err
	}
	c.summary.Bid.Set(live.Price)
	c.summary.EscrowContribution.Set(mustAmount(u.Lovelace))
	if b.Action == "cancel-offer" {
		c.summary.Bid.Set(plan.plan.Refund)
	} else {
		c.summary.Seller.Set(live.JPGValueOffer.Seller)
		c.summary.VenueFee.Set(mustAmount(plan.plan.Terms.VenueFee))
		c.summary.NFTDeposit.Set(plan.plan.NFTDeposit)
	}
	return true, nil
}
