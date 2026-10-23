package transactions

import (
	"errors"
	"math/big"
	"reflect"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/blinklabs-io/gouroboros/ledger/common"
)

func checkJPGV3BasketListing(l Listing, source cardano.UTxO, order *cardano.ForeignOrder) error {
	if order.JPGV3Basket == nil || l.MarketOrder == nil {
		return errors.New("JPG V3 basket requires its authenticated complete source manifest")
	}
	advertised := *l.MarketOrder
	advertised.SourceAllocations, advertised.WalletFunding = nil, nil
	if err := cardano.ValidateMarketOrderManifest(advertised); err != nil {
		return err
	}
	if !sameMarketOrder(&advertised, &order.JPGV3Basket.Manifest) || l.RecoveryOnly || l.NativePrice != nil || len(l.PriceAssets) > 0 || l.Chain != "" && l.Chain != "cardano" || l.Seller != order.Seller || l.MarketOwnerKey != order.Owner || l.Asset.Unit != l.Asset.PolicyID+l.Asset.Name || l.Asset.PolicyID != l.PolicyID {
		return errors.New("JPG V3 manifest or focused asset differs from live source")
	}
	found := false
	for _, asset := range order.JPGV3Basket.Manifest.Offered {
		if asset.Unit == l.Asset.Unit && asset.Quantity == l.Asset.Quantity {
			found = true
		}
	}
	if !found {
		return errors.New("focused JPG V3 asset is absent from its complete source")
	}
	return validateForeignMetadata(order, l.Venue, l.MarketProfile, l.MarketAddress)
}

func planForeignJPGV3Basket(s Service, source cardano.UTxO, order *cardano.ForeignOrder, action, wallet string, protocol provider.Protocol) (*foreignPlan, error) {
	if action == "unlist" {
		return planForeign(source, order, action, "", wallet, protocol)
	}
	if action != "buy" || order.JPGV3Basket == nil {
		return nil, errors.New("JPG V3 basket supports buy and owner exit")
	}
	if s.Release == nil || s.Release.ServiceFeeVersion != "holder-v1" || s.Release.FeeAuthorizationKeyHash == "" {
		return nil, errors.New("JPG V3 basket requires current private fee authority")
	}
	buyer, err := paymentKey(wallet, s.Network)
	if err != nil || buyer == order.Owner || buyer == s.Release.FeeAuthorizationKeyHash {
		return nil, errors.New("JPG V3 buyer has conflicting authority roles")
	}
	manifest := order.JPGV3Basket.Manifest
	manifest.SourceAllocations = []cardano.MarketOrderSourceAllocation{
		{Role: cardano.MarketOrderTaker, Address: wallet, Value: cardano.MarketOrderValue{Lovelace: "0", Assets: append([]cardano.Asset{}, manifest.Offered...)}},
		{Role: cardano.MarketOrderMaker, Address: manifest.RefundAddress, Value: cardano.MarketOrderValue{Lovelace: source.Lovelace}},
	}
	if err := cardano.ValidateMarketOrderManifest(manifest); err != nil {
		return nil, err
	}
	plan := &foreignPlan{UTxO: source, Order: order, MarketOrder: &manifest, NFTDeposit: new(big.Int), Refund: new(big.Int), MinimumFunding: new(big.Int), Terms: &MarketTerms{Payouts: []Payout{}, Seller: "0", Royalty: "0", VenueFee: order.JPGV3Basket.Fee.String(), Deposit: "0", Escrow: source.Lovelace, NFTDeposit: "0"}}
	for _, asset := range manifest.Offered {
		if s.isFeeReceiptPolicy(asset.Unit[:56]) {
			return nil, errors.New("JPG V3 basket cannot trade fee authority receipts")
		}
	}
	tag, err := cardano.JPGV3PaymentTag(source.Ref)
	if err != nil {
		return nil, err
	}
	for index, payout := range order.Payouts {
		if key, err := paymentKey(payout.Address, s.Network); err == nil && (key == buyer || key == s.Release.FeeAuthorizationKeyHash) || payout.Address == s.Release.ServiceAddress {
			return nil, errors.New("JPG V3 payout aliases buyer or private authority")
		}
		var datum any
		if index == 0 {
			datum = tag
		}
		amount, err := outputMinimum(payout.Address, payout.Lovelace, nil, datum, protocol.CoinsPerUtxoByte)
		if err != nil || !amount.IsUint64() {
			return nil, errors.New("JPG V3 payout exceeds executable output bounds")
		}
		plan.MinimumFunding.Add(plan.MinimumFunding, new(big.Int).Sub(amount, payout.Lovelace))
		plan.Outputs = append(plan.Outputs, foreignOutput{Address: payout.Address, Coins: amount, Assets: map[string]*big.Int{}, Datum: datum, Label: payout.Label})
		plan.Terms.Payouts = append(plan.Terms.Payouts, Payout{Address: payout.Address, Lovelace: amount.String(), Label: payout.Label})
		if index > 0 {
			if payout.Label == "Seller" {
				plan.Terms.Seller = new(big.Int).Add(mustAmount(plan.Terms.Seller), payout.Lovelace).String()
			} else if payout.Label == "Collection royalties" {
				plan.Terms.Royalty = new(big.Int).Add(mustAmount(plan.Terms.Royalty), payout.Lovelace).String()
			} else if payout.Label == "Venue fee" {
				plan.Terms.VenueFee = new(big.Int).Add(mustAmount(plan.Terms.VenueFee), payout.Lovelace).String()
			}
		}
	}
	refund, err := outputMinimum(manifest.RefundAddress, mustAmount(source.Lovelace), nil, nil, protocol.CoinsPerUtxoByte)
	if err != nil {
		return nil, err
	}
	plan.MinimumFunding.Add(plan.MinimumFunding, new(big.Int).Sub(refund, mustAmount(source.Lovelace)))
	plan.Refund.Set(refund)
	plan.Terms.Deposit = refund.String()
	plan.Outputs = append(plan.Outputs, foreignOutput{Address: manifest.RefundAddress, Coins: refund, Assets: map[string]*big.Int{}, Label: "Source escrow returned to owner"})
	plan.Terms.Payouts = append(plan.Terms.Payouts, Payout{Address: manifest.RefundAddress, Lovelace: refund.String(), Label: "Source escrow returned to owner"})
	delivery := inputAssets(source)
	deposit, err := outputMinimum(wallet, twoADA, delivery, nil, protocol.CoinsPerUtxoByte)
	if err != nil {
		return nil, err
	}
	plan.NFTDeposit.Set(deposit)
	plan.Terms.NFTDeposit = deposit.String()
	plan.Outputs = append(plan.Outputs, foreignOutput{Address: wallet, Coins: deposit, Assets: delivery, Label: "Assets delivered to you"})
	return plan, nil
}

func jpgV3BasketPresentation(wallet string, plan *foreignPlan) []Payout {
	rows := []Payout{}
	for _, payout := range plan.Order.Payouts {
		rows = append(rows, Payout{Address: payout.Address, Lovelace: payout.Lovelace.String(), Label: payout.Label, Side: "debit"})
	}
	rows = append(rows, Payout{Address: plan.Order.Seller, Lovelace: plan.Refund.String(), Label: "Source escrow returned to owner", Side: "info"})
	if plan.MinimumFunding.Sign() > 0 {
		rows = append(rows, Payout{Address: wallet, Lovelace: plan.MinimumFunding.String(), Label: "Additional output funding", Side: "debit"})
	}
	rows = append(rows, Payout{Address: wallet, Lovelace: plan.NFTDeposit.String(), Label: "ADA with received assets", Side: "debit"}, Payout{Address: wallet, Lovelace: "0", Assets: append([]cardano.Asset{}, plan.MarketOrder.Offered...), Label: "Assets delivered to you", Side: "credit"})
	return rows
}

func (c *check) jpgV3BasketContext(source cardano.UTxO, order *cardano.ForeignOrder) error {
	b := c.r.Intent.Build
	if b == nil || b.Action != "buy" && b.Action != "unlist" || c.legacySettlement != nil || c.cnftSettlement != nil || c.s.Release == nil || c.s.Release.ServiceFeeVersion != "holder-v1" || b.Action == "buy" && (c.s.Loyalty == nil || c.r.FeeQuoteID == "" || c.serviceAmount == nil) || c.tx.Ledger.AssetMint() != nil {
		return errors.New("JPG V3 basket requires authoritative private fee context without mint")
	}
	if len(b.SelectedPayments) > 0 || len(b.SelectedReceives) > 0 && !reflect.DeepEqual(b.SelectedReceives, order.JPGV3Basket.Manifest.Offered) {
		return errors.New("JPG V3 delivers its complete ADA-priced source basket")
	}
	if b.Action == "buy" {
		for _, payout := range order.Payouts {
			if key, err := paymentKey(payout.Address, c.s.Network); err == nil && (c.walletKeys[key] || key == c.s.Release.FeeAuthorizationKeyHash) {
				return errors.New("JPG V3 recipient aliases connected wallet or private authority")
			}
		}
	}
	if err := c.composableValueInputs(source); err != nil {
		return err
	}
	for _, input := range c.tx.Ledger.Collateral() {
		if ref(input) == source.Ref {
			return errors.New("JPG V3 source cannot be collateral")
		}
	}
	for _, output := range common.TransactionOutputsAndCollateralReturn(c.tx.Ledger) {
		if output.ScriptRef() != nil {
			return errors.New("JPG V3 cannot introduce reference scripts")
		}
	}
	return nil
}
