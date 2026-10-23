package transactions

import (
	"context"
	"errors"
	"math/big"
	"reflect"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
)

func jpgPairedValueMetadata(l Listing, source cardano.UTxO, original *cardano.ForeignOrder) error {
	g, err := cardano.ParseJPGPairedSource(source, "mainnet")
	if err != nil {
		return err
	}
	if l.MarketOrder == nil {
		return checkForeignListing(l, source, original)
	}
	given := *l.MarketOrder
	given.SourceAllocations = nil
	given.WalletFunding = nil
	given.Offered = append([]cardano.Asset{}, g.Manifest.Offered...)
	expectedNative := (*cardano.NativePrice)(nil)
	if original.JPGValueAsk != nil {
		expectedNative = original.JPGValueAsk.NativePrice
	}
	if !sameMarketOrder(&given, &g.Manifest) || l.RecoveryOnly != original.RecoveryOnly || l.Seller != g.Manifest.RefundAddress || l.MarketOwnerKey != g.Manifest.MakerAuthority || l.Asset.Unit != l.Asset.PolicyID+l.Asset.Name || l.PolicyID != l.Asset.PolicyID || l.Asset.Quantity != source.Quantity(l.Asset.Unit).String() || source.Quantity(l.Asset.Unit).Sign() <= 0 || !reflect.DeepEqual(l.NativePrice, expectedNative) {
		return errors.New("JPG paired original full source or focused member changed")
	}
	return validateForeignMetadata(original, l.Venue, l.MarketProfile, l.MarketAddress)
}

func planJPGPairedValue(s Service, ask, offer cardano.UTxO, order *cardano.ForeignOrder, wallet string, p provider.Protocol, selected []cardano.MarketOrderPaymentSelection, walletAddresses ...string) (*jpgValueOfferPlan, *cardano.JPGPairedValue, error) {
	pure, err := cardano.PlanJPGPairedValue(ask, offer, s.Network, wallet, selected)
	if err != nil {
		return nil, nil, err
	}
	result, err := planJPGValueOffer(s, offer, order, "accept-offer", wallet, p, selected, walletAddresses...)
	if err != nil {
		return nil, nil, err
	}
	if pure.AskManifest.RefundAddress == s.Release.ServiceAddress {
		return nil, nil, errors.New("JPG source refund aliases Aggro service")
	}
	value := map[string]*big.Int{}
	for _, asset := range pure.RefundAssets {
		value[asset.Unit] = mustAmount(asset.Quantity)
	}
	economic := mustAmount(ask.Lovelace)
	coins, err := outputMinimum(pure.AskManifest.RefundAddress, economic, value, nil, p.CoinsPerUtxoByte)
	if err != nil {
		return nil, nil, err
	}
	result.plan.MinimumFunding.Add(result.plan.MinimumFunding, new(big.Int).Sub(coins, economic))
	result.plan.Outputs = append(result.plan.Outputs, foreignOutput{Address: pure.AskManifest.RefundAddress, Coins: coins, Assets: value, Label: "Source escrow returned to owner"})
	result.plan.Terms.Payouts = append(result.plan.Terms.Payouts, Payout{Address: pure.AskManifest.RefundAddress, Lovelace: coins.String(), Assets: append([]cardano.Asset(nil), pure.RefundAssets...), Label: "Source escrow returned to owner"})
	rows := []Payout{}
	for _, row := range result.view {
		if row.Label != "Additional output funding" {
			rows = append(rows, row)
		}
	}
	rows = append(rows, Payout{Address: pure.AskManifest.RefundAddress, Lovelace: ask.Lovelace, Assets: append([]cardano.Asset(nil), pure.RefundAssets...), Label: "Source escrow returned to owner", Side: "info"})
	if result.plan.MinimumFunding.Sign() > 0 {
		rows = append(rows, Payout{Address: wallet, Lovelace: result.plan.MinimumFunding.String(), Label: "Additional output funding", Side: "debit"})
	}
	if len(result.plan.Outputs) > 256 {
		return nil, nil, errors.New("JPG paired outputs exceed physical bound")
	}
	result.view = rows
	return result, pure, nil
}
func jpgPairedAskTerms(source cardano.UTxO) *MarketTerms {
	return &MarketTerms{Payouts: []Payout{}, Seller: "0", Royalty: "0", VenueFee: "0", Deposit: source.Lovelace, Escrow: source.Lovelace, NFTDeposit: "0"}
}

func (s Service) prepareJPGPairedValue(ctx context.Context, r PrepareRequest, intent Intent, p provider.Protocol) (Intent, bool, error) {
	b := intent.Build
	if b == nil || b.Action != "accept-offer" || b.Listing == nil || b.Offer == nil {
		return intent, false, nil
	}
	l, o := b.Listing, b.Offer
	if len(b.Listings) != 0 || len(b.SelectedReceives) != 0 || b.AssetUnit != "" && b.AssetUnit != l.Asset.Unit {
		return intent, true, errors.New("JPG pair uses its complete explicit source and ordered payment selections")
	}
	offer, live, err := resolveForeign(ctx, s, o.UTxO, o.Venue, o.MarketProfile, o.MarketAddress, b.Action)
	if err != nil {
		return intent, true, err
	}
	live, err = cardano.ForeignJPGValueOffer(offer, s.Network)
	if err != nil {
		return intent, true, err
	}
	if err = checkJPGValueOfferMetadata(o, live, b.Action); err != nil {
		return intent, true, err
	}
	ask, original, err := resolveForeign(ctx, s, l.UTxO, l.Venue, l.MarketProfile, l.MarketAddress, "unlist")
	if err != nil {
		return intent, true, err
	}
	if err = jpgPairedValueMetadata(*l, ask, original); err != nil {
		return intent, true, err
	}
	plan, pure, err := planJPGPairedValue(s, ask, offer, live, r.Wallet.ChangeAddress, p, b.SelectedPayments, r.Wallet.Addresses...)
	if err != nil {
		return intent, true, err
	}
	o.MarketOrder, o.MarketTerms = plan.plan.MarketOrder, plan.plan.Terms
	l.MarketOrder, l.MarketTerms = &pure.AskManifest, jpgPairedAskTerms(ask)
	intent.Payouts = plan.view
	return intent, true, nil
}

func (c *check) settleJPGPairedValue(ctx context.Context, required bool) (bool, error) {
	b := c.r.Intent.Build
	if b == nil || b.Action != "accept-offer" || b.Listing == nil || b.Offer == nil {
		return false, nil
	}
	if required || c.tx.Ledger.AssetMint() != nil || len(b.Listings) != 0 || len(b.SelectedReceives) != 0 || b.AssetUnit != "" && b.AssetUnit != b.Listing.Asset.Unit {
		return true, errors.New("JPG pair requires a service-free unminted two-source transaction")
	}
	l, o := b.Listing, b.Offer
	offer, live, err := c.foreignInput(ctx, o.UTxO, o.Venue, o.MarketProfile, o.MarketAddress, b.Action)
	if err != nil {
		return true, err
	}
	live, err = cardano.ForeignJPGValueOffer(offer, c.s.Network)
	if err != nil {
		return true, err
	}
	if err = checkJPGValueOfferMetadata(o, live, b.Action); err != nil {
		return true, err
	}
	ask, original, err := c.foreignInput(ctx, l.UTxO, l.Venue, l.MarketProfile, l.MarketAddress, "unlist")
	if err != nil {
		return true, err
	}
	if err = jpgPairedValueMetadata(*l, ask, original); err != nil {
		return true, err
	}
	actor, err := paymentKey(c.r.Wallet.ChangeAddress, c.s.Network)
	if err != nil {
		return true, err
	}
	for _, row := range live.JPGValueOffer.Manifest.Obligations {
		if key, e := paymentKey(row.Address, c.s.Network); e == nil && (c.walletKeys[key] && (len(row.Exact.Assets) > 0 || len(row.Wildcards) > 0) || key == c.s.Release.FeeAuthorizationKeyHash) {
			return true, errors.New("JPG pair recipient aliases connected wallet or private authority")
		}
	}
	for _, input := range c.inputs {
		if input.Ref == ask.Ref || input.Ref == offer.Ref {
			continue
		}
		key, e := paymentKey(input.Address, c.s.Network)
		if e != nil || !c.walletKeys[key] || input.DatumHash != "" || input.Datum != nil && input.Datum != "" || input.DatumType == "inline" || input.ReferenceScript != nil {
			return true, errors.New("JPG pair requires ordinary connected-wallet supplemental funding")
		}
		if err = c.requireSigner(key); err != nil {
			return true, err
		}
	}
	plan, pure, err := planJPGPairedValue(c.s, ask, offer, live, c.r.Wallet.ChangeAddress, c.protocol, b.SelectedPayments, c.r.Wallet.Addresses...)
	if err != nil {
		return true, err
	}
	if !sameMarketOrder(o.MarketOrder, plan.plan.MarketOrder) || !sameMarketOrder(l.MarketOrder, &pure.AskManifest) || !reflect.DeepEqual(o.MarketTerms, plan.plan.Terms) || !reflect.DeepEqual(l.MarketTerms, jpgPairedAskTerms(ask)) {
		return true, errors.New("JPG pair complete allocations, funding or physical terms changed after review")
	}
	if err = c.requireSigner(actor); err != nil {
		return true, err
	}
	for index, output := range plan.plan.Outputs {
		found, e := c.matchForeignOutput(output)
		if e != nil || found != index {
			return true, errors.New("JPG pair ordered recipient, refund, native quantity or minimum differs")
		}
	}
	if err = c.foreignRedeemer(offer, live, "accept-offer", 0); err != nil {
		return true, err
	}
	if err = c.foreignRedeemer(ask, original, "accept-offer", 0); err != nil {
		return true, err
	}
	if err = c.foreignConfirmation(plan.view, false); err != nil {
		return true, err
	}
	c.summary.Bid.Set(live.Price)
	c.summary.EscrowContribution.Add(mustAmount(ask.Lovelace), mustAmount(offer.Lovelace))
	c.summary.Seller.Set(pure.Offer.Seller)
	c.summary.VenueFee.Set(mustAmount(plan.plan.Terms.VenueFee))
	c.summary.NFTDeposit.Set(plan.plan.NFTDeposit)
	return true, nil
}
