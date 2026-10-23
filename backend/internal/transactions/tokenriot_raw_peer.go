package transactions

import (
	"context"
	"errors"
	"math/big"

	"github.com/benelferink/nft-market/backend/internal/cardano"
)

func tokenRiotRawPeerPlan(ctx context.Context, s Service, result *tokenRiotOperation, source cardano.UTxO, wallet Wallet, validity cardano.TokenRiotValidity, resolve tokenRiotResolve) error {
	b, o := &result.build, result.build.Offer
	if b.SourceOrder == nil || o == nil || o.TargetSourceOrder == nil || o.MarketOrder == nil || o.TargetListing == nil || b.Listing != nil || b.AssetUnit != "" || len(b.SelectedPayments) > 0 || b.SelectedReceives != nil || o.RecoveryOnly {
		return errors.New("Token Riot raw peer requires both original manifests and no NFT target or partial selection")
	}
	m := b.SourceOrder
	if m.Source.Ref != *o.TargetListing {
		return errors.New("Token Riot raw peer reference differs from the bound target")
	}
	ask, askOrder, err := resolve(m.Source.Ref, "tokenriot", m.Profile, m.Source.Address, "unlist")
	if err != nil {
		return err
	}
	a, _, err := cardano.TokenRiotRawPeer(ask, source, s.Network)
	if err != nil {
		return err
	}
	original := func(given *cardano.MarketOrderManifest) bool {
		if given == nil || len(given.WalletFunding) > 0 {
			return false
		}
		copy := *given
		copy.SourceAllocations = nil
		copy.WalletFunding = nil
		return sameMarketOrder(&copy, &a.Manifest)
	}
	if !original(m) || !original(o.TargetSourceOrder) || source.Quantity(o.PolicyID+o.Name).Sign() <= 0 {
		return errors.New("Token Riot raw peer full Value, owner, original datum or offered member changed")
	}
	if _, err = tokenRiotCompleteOfferMetadata(o, source, &ask, "accept-offer"); err != nil {
		return err
	}
	owner, err := foreignPaymentOwnerAddress(askOrder, wallet, s.Network)
	if err != nil {
		return err
	}
	result.config, err = resolveTokenRiotConfiguration(ctx, s)
	if err != nil {
		return err
	}
	result.complete, err = cardano.PlanTokenRiotCompleteOffer(ask, source, result.config.Input, owner, &validity, s.Network)
	if err != nil {
		return err
	}
	result.rawPeer = true
	result.pure = result.complete.TokenRiotPlan
	result.priceAssets = result.complete.PriceAssets
	result.sources = append(result.sources, ask)
	return nil
}

func tokenRiotRawPeerLabel(label string) string {
	switch label {
	case "Seller":
		return "Complete native Offering to peer owner"
	case "NFT delivery", "ADA with the offeror's NFT":
		return "Original peer ADA to Offering maker"
	default:
		return label
	}
}
func tokenRiotRawPeerPrepared(o *tokenRiotOperation) error {
	p := o.complete
	if p == nil || p.TargetManifest == nil || len(p.TargetManifest.Offered) != 0 || len(p.Manifest.Offered) == 0 || o.build.Offer == nil {
		return errors.New("Token Riot raw peer preparation lost its two full original sources")
	}
	o.build.SourceOrder = p.TargetManifest
	o.build.Offer.MarketOrder = &p.Manifest
	o.plan.NFTDeposit = new(big.Int)
	o.plan.Terms = &MarketTerms{Payouts: []Payout{}, Seller: "0", Royalty: "0", VenueFee: p.VenueFeeLovelace.String(), Deposit: o.sources[0].Lovelace, Escrow: o.sources[0].Lovelace, NFTDeposit: "0"}
	for _, out := range o.plan.Outputs {
		o.plan.Terms.Payouts = append(o.plan.Terms.Payouts, Payout{Address: out.Address, Lovelace: out.Coins.String(), Assets: tokenRiotAssets(out.Assets), Label: tokenRiotRawPeerLabel(out.Label)})
	}
	return nil
}
func tokenRiotRawPeerPresentation(o *tokenRiotOperation, wallet string) []Payout {
	rows := []Payout{}
	for _, out := range o.complete.Outputs {
		side := "debit"
		if out.Label == "NFT delivery" {
			side = "info"
		}
		if out.Label == "Seller" {
			side = "credit"
		}
		rows = append(rows, Payout{Address: out.Address, Lovelace: out.Lovelace.String(), Assets: append([]cardano.Asset(nil), out.Assets...), Label: tokenRiotRawPeerLabel(out.Label), Side: side})
	}
	if o.plan.MinimumFunding.Sign() > 0 {
		rows = append(rows, Payout{Address: wallet, Lovelace: o.plan.MinimumFunding.String(), Label: "Additional output funding", Side: "debit"})
	}
	return rows
}
