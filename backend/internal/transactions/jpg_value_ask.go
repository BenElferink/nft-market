package transactions

import (
	"errors"
	"math/big"
	"reflect"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/blinklabs-io/gouroboros/ledger/common"
)

func checkJPGValueAskListing(listing Listing, order *cardano.ForeignOrder) error {
	if order.JPGValueAsk != nil && (!reflect.DeepEqual(listing.PriceAssets, order.JPGValueAsk.PriceAssets) || !reflect.DeepEqual(listing.NativePrice, order.JPGValueAsk.NativePrice)) {
		return errors.New("JPG native consideration differs from its authenticated source")
	}
	return nil
}

func planForeignJPGValueAsk(s Service, source cardano.UTxO, order *cardano.ForeignOrder, action, wallet string, protocol provider.Protocol) (*foreignPlan, error) {
	if action != "buy" {
		return planForeign(source, order, action, "", wallet, protocol)
	}
	if s.Release == nil || s.Release.ServiceFeeVersion != "holder-v1" || s.Release.FeeAuthorizationKeyHash == "" {
		return nil, errors.New("JPG native buy requires its current private fee release")
	}
	pure, err := cardano.PlanJPGValueAsk(source, s.Network, wallet)
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(pure.Ask, order.JPGValueAsk) || s.isFeeReceiptPolicy(order.Policy) {
		return nil, errors.New("JPG native source changed or is a fee receipt")
	}
	for _, asset := range pure.Ask.PriceAssets {
		if s.isFeeReceiptPolicy(asset.Unit[:56]) {
			return nil, errors.New("JPG cannot request fee authorization receipts")
		}
	}
	for _, p := range pure.Outputs {
		if p.Address == s.Release.ServiceAddress {
			return nil, errors.New("JPG service recipient aliases a protocol payout")
		}
		if key, err := paymentKey(p.Address, s.Network); err == nil && key == s.Release.FeeAuthorizationKeyHash {
			return nil, errors.New("JPG payout cannot acquire private fee authority")
		}
	}
	normalized, err := cardano.NormalizeJPGValueAsk(pure, protocol.CoinsPerUtxoByte)
	if err != nil {
		return nil, err
	}
	plan := &foreignPlan{UTxO: source, Order: order, NFTDeposit: new(big.Int).Set(normalized.NFTDepositLovelace), Refund: new(big.Int), Terms: &MarketTerms{Payouts: []Payout{}, Seller: "0", Royalty: "0", VenueFee: "0", Escrow: source.Lovelace, NFTDeposit: normalized.NFTDepositLovelace.String()}}
	seller, fee := new(big.Int), new(big.Int)
	for i, p := range normalized.Outputs {
		value := map[string]*big.Int{}
		for _, a := range p.Assets {
			value[a.Unit] = mustAmount(a.Quantity)
		}
		plan.Outputs = append(plan.Outputs, foreignOutput{Address: p.Address, Coins: new(big.Int).Set(p.Lovelace), Assets: value, Label: p.Label})
		if p.Label == "Source escrow returned to owner" {
			plan.Refund.Set(p.Lovelace)
		}
		if p.Label != "ADA with your NFT" {
			plan.Terms.Payouts = append(plan.Terms.Payouts, Payout{Address: p.Address, Lovelace: p.Lovelace.String(), Assets: append([]cardano.Asset(nil), p.Assets...), Label: p.Label})
		}
		if i < len(pure.Ask.Payouts) {
			economic := pure.Ask.Payouts[i]
			if economic.Label == "Seller" {
				seller.Add(seller, economic.Lovelace)
			}
			if economic.Label == "Venue fee" {
				fee.Add(fee, economic.Lovelace)
			}
		}
	}
	plan.Terms.Seller = seller.String()
	plan.Terms.VenueFee = fee.String()
	plan.Terms.Deposit = plan.Refund.String()
	return plan, nil
}

func jpgValueAskPresentation(wallet string, plan *foreignPlan) []Payout {
	rows := []Payout{}
	ask := plan.Order.JPGValueAsk
	minimum := new(big.Int)
	for i, p := range ask.Payouts {
		rows = append(rows, Payout{Address: p.Address, Lovelace: p.Lovelace.String(), Assets: append([]cardano.Asset(nil), p.Assets...), Label: p.Label, Side: "debit"})
		minimum.Add(minimum, new(big.Int).Sub(plan.Outputs[i].Coins, p.Lovelace))
	}
	minimum.Add(minimum, new(big.Int).Sub(plan.Refund, ask.SourceLovelace))
	rows = append(rows, Payout{Address: ask.RefundAddress, Lovelace: plan.Refund.String(), Label: "Source escrow returned to owner", Side: "info"})
	if minimum.Sign() > 0 {
		rows = append(rows, Payout{Address: wallet, Lovelace: minimum.String(), Label: "Additional output funding", Side: "debit"})
	}
	return append(rows, Payout{Address: wallet, Lovelace: plan.NFTDeposit.String(), Label: "ADA with your NFT", Side: "debit"})
}

func (c *check) jpgValueAskContext(source cardano.UTxO, order *cardano.ForeignOrder) error {
	b := c.r.Intent.Build
	if b == nil || b.Action != "buy" || len(b.Listings) != 1 || c.legacySettlement != nil || c.cnftSettlement != nil || c.s.Release == nil || c.s.Release.ServiceFeeVersion != "holder-v1" || c.s.Loyalty == nil || c.r.FeeQuoteID == "" || c.serviceAmount == nil || c.tx.Ledger.AssetMint() != nil {
		return errors.New("JPG native asks require one ordinary V2 purchase and authoritative fee quote")
	}
	buyer, err := paymentKey(c.r.Wallet.ChangeAddress, c.s.Network)
	if err != nil || buyer == order.Owner || buyer == c.s.Release.FeeAuthorizationKeyHash {
		return errors.New("JPG native buyer has a conflicting authority role")
	}
	for _, p := range order.JPGValueAsk.Payouts {
		if key, err := paymentKey(p.Address, c.s.Network); err == nil && (c.walletKeys[key] || key == c.s.Release.FeeAuthorizationKeyHash) {
			return errors.New("JPG native payout aliases buyer wallet or private authority")
		}
	}
	for _, input := range c.inputs {
		if input.Ref == source.Ref {
			continue
		}
		key, err := paymentKey(input.Address, c.s.Network)
		if err != nil || !c.walletKeys[key] || input.DatumType == "inline" || input.DatumHash != "" || input.Datum != nil && input.Datum != "" || input.ReferenceScript != nil || input.Quantity(order.Policy+order.Name).Sign() != 0 {
			return errors.New("JPG native buy requires one source and ordinary connected-wallet funding")
		}
	}
	for _, input := range c.tx.Ledger.Collateral() {
		if ref(input) == source.Ref {
			return errors.New("JPG source cannot be collateral")
		}
	}
	for _, output := range common.TransactionOutputsAndCollateralReturn(c.tx.Ledger) {
		if output.ScriptRef() != nil {
			return errors.New("JPG native buy cannot introduce reference scripts")
		}
	}
	return nil
}
