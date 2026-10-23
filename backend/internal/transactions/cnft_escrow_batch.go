package transactions

import (
	"context"
	"errors"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"reflect"
)

type cnftEscrowPrivateBatch struct {
	Sources []cardano.UTxO
	Orders  []*cardano.ForeignOrder
	Plans   []*foreignPlan
	Pure    *cardano.CNFTEscrowBatch
	Rows    []Payout
}

func escrowBatchOperands(b *Build) bool {
	return b != nil && b.Action == "cancel-offer" && len(b.Offers) > 0
}
func (s Service) cnftEscrowBatchPlan(ctx context.Context, b *Build, wallet Wallet, protocol provider.Protocol, live map[string]cardano.UTxO) (*cnftEscrowPrivateBatch, error) {
	if !escrowBatchOperands(b) || b.Offer == nil || len(b.Offers) < 2 || len(b.Offers) > 16 || !reflect.DeepEqual(*b.Offer, b.Offers[0]) {
		return nil, errors.New("CNFT escrow batch must bind its first offer and every explicit source")
	}
	result := &cnftEscrowPrivateBatch{}
	ownerAddress := ""
	seen := map[cardano.Ref]bool{}
	for _, offer := range b.Offers {
		if offer.Venue != "cnftio" || offer.MarketProfile != "cnft-v3-escrow" || seen[offer.UTxO] {
			return nil, errors.New("CNFT cancellation batch needs distinct authenticated Escrow sources")
		}
		seen[offer.UTxO] = true
		var source cardano.UTxO
		var order *cardano.ForeignOrder
		var err error
		if live == nil {
			source, order, err = resolveForeign(ctx, s, offer.UTxO, offer.Venue, offer.MarketProfile, offer.MarketAddress, "cancel-offer")
		} else {
			var ok bool
			source, ok = live[offer.UTxO.String()]
			if !ok || source.Address != offer.MarketAddress {
				return nil, errors.New("CNFT escrow batch source is missing")
			}
			if source.Datum == nil && source.DatumHash != "" {
				source.Datum, err = s.Provider.Datum(ctx, source.DatumHash)
			}
			if err == nil {
				order, err = cardano.DecodeForeignOrder(source, s.Network)
			}
		}
		if err != nil {
			return nil, err
		}
		if order.Profile.ID != "cnft-v3-escrow" || order.CNFT == nil || order.CNFT.Escrow == nil || !order.Profile.Allows("cancelOffer") {
			return nil, errors.New("CNFT escrow cancellation deployment differs")
		}
		if err = checkForeignOffer(offer, source, order); err != nil {
			return nil, err
		}
		address, err := foreignPaymentOwnerAddress(order, wallet, s.Network)
		if err != nil {
			return nil, err
		}
		if ownerAddress == "" {
			ownerAddress = address
		} else if address != ownerAddress {
			return nil, errors.New("CNFT batch refunds must share the authenticated owner address")
		}
		order.RecoveryAddress = ownerAddress
		result.Sources = append(result.Sources, source)
		result.Orders = append(result.Orders, order)
	}
	var err error
	result.Pure, err = cardano.PlanCNFTEscrowBatch(result.Sources, s.Network, ownerAddress)
	if err != nil {
		return nil, err
	}
	for i, source := range result.Sources {
		order := result.Orders[i]
		plan, err := planForeignCNFT(source, order, "cancel-offer", "", ownerAddress, protocol)
		if err != nil {
			return nil, err
		}
		plan.MarketOrder = &result.Pure.Manifests[i]
		result.Plans = append(result.Plans, plan)
		result.Rows = append(result.Rows, cnftPresentation("cancel-offer", wallet.ChangeAddress, plan)...)
	}
	return result, nil
}
func (s Service) prepareCNFTEscrowBatch(ctx context.Context, r PrepareRequest, intent Intent, protocol provider.Protocol) (Intent, bool, error) {
	if !escrowBatchOperands(intent.Build) {
		return intent, false, nil
	}
	b := *intent.Build
	b.Offers = append([]Offer{}, b.Offers...)
	batch, err := s.cnftEscrowBatchPlan(ctx, &b, r.Wallet, protocol, nil)
	if err != nil {
		return intent, true, err
	}
	for i := range b.Offers {
		plan := batch.Plans[i]
		if b.Offers[i].MarketOrder != nil && !sameMarketOrder(b.Offers[i].MarketOrder, plan.MarketOrder) {
			return intent, true, errors.New("CNFT original batch manifest changed")
		}
		b.Offers[i].MarketOrder = plan.MarketOrder
		b.Offers[i].MarketTerms = plan.Terms
	}
	first := b.Offers[0]
	b.Offer = &first
	intent.Build = &b
	intent.Payouts = batch.Rows
	intent.AggroService = false
	return intent, true, nil
}
func (c *check) bindCNFTEscrowBatch(ctx context.Context) (bool, error) {
	b := c.r.Intent.Build
	if !escrowBatchOperands(b) {
		return false, nil
	}
	batch, err := c.s.cnftEscrowBatchPlan(ctx, b, c.r.Wallet, c.protocol, c.inputs)
	if err != nil {
		return true, err
	}
	for _, source := range batch.Sources {
		c.inputs[source.Ref.String()] = source
	}
	c.cnftSettlement = &cnftSettlementContext{Source: batch.Sources[0].Ref, Plan: batch.Pure.Plan, Sources: batch.Sources}
	return true, c.cnftContext(batch.Sources[0], batch.Orders[0])
}
func (c *check) settleCNFTEscrowBatch(ctx context.Context, required bool) (bool, error) {
	b := c.r.Intent.Build
	if !escrowBatchOperands(b) {
		return false, nil
	}
	if required || c.r.Intent.AggroService || c.r.Intent.Kind != "cancel-offer" {
		return true, errors.New("existing CNFT escrow cancellation is service-free")
	}
	batch, err := c.s.cnftEscrowBatchPlan(ctx, b, c.r.Wallet, c.protocol, c.inputs)
	if err != nil {
		return true, err
	}
	if err = c.requireSigner(batch.Pure.Plan.Owner); err != nil {
		return true, err
	}
	for i, plan := range batch.Plans {
		if !sameMarketOrder(b.Offers[i].MarketOrder, plan.MarketOrder) || !reflect.DeepEqual(b.Offers[i].MarketTerms, plan.Terms) {
			return true, errors.New("CNFT cancellation full source or refund changed")
		}
		for _, output := range plan.Outputs {
			if _, err = c.matchForeignOutput(output); err != nil {
				return true, err
			}
		}
		c.summary.Bid.Add(c.summary.Bid, plan.Refund)
	}
	if err = c.cnftRedeemers(); err != nil {
		return true, err
	}
	return true, c.foreignConfirmation(batch.Rows, false)
}
