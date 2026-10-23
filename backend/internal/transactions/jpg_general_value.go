package transactions

import (
	"bytes"
	"encoding/json"
	"errors"
	"math/big"
	"reflect"
	"sort"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/blinklabs-io/gouroboros/ledger/common"
)

func sameMarketOrder(left, right *cardano.MarketOrderManifest) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	l, e := json.Marshal(left)
	r, f := json.Marshal(right)
	return e == nil && f == nil && bytes.Equal(l, r)
}

func checkJPGGeneralListing(l Listing, source cardano.UTxO, order *cardano.ForeignOrder) error {
	g := order.JPGGeneralValue
	if g == nil || l.MarketOrder == nil {
		return errors.New("JPG complete Value source requires its authenticated order manifest")
	}
	advertised := *l.MarketOrder
	advertised.SourceAllocations = nil
	if err := cardano.ValidateMarketOrderManifest(advertised); err != nil {
		return err
	}
	if !sameMarketOrder(&advertised, &g.Manifest) || l.RecoveryOnly || l.NativePrice != nil || l.Chain != "" && l.Chain != "cardano" || l.Seller != order.Seller || l.MarketOwnerKey != order.Owner || l.Asset.Unit != l.Asset.PolicyID+l.Asset.Name || l.Asset.PolicyID != l.PolicyID {
		return errors.New("JPG source manifest or focused asset differs from live evidence")
	}
	found := false
	for _, member := range g.Manifest.Offered {
		if member.Unit == l.Asset.Unit && member.Quantity == l.Asset.Quantity {
			found = true
		}
	}
	if !found {
		return errors.New("JPG focused asset is absent from its complete source basket")
	}
	return validateForeignMetadata(order, l.Venue, l.MarketProfile, l.MarketAddress)
}

func planForeignJPGGeneral(s Service, source cardano.UTxO, order *cardano.ForeignOrder, action, wallet string, protocol provider.Protocol, selected []cardano.MarketOrderPaymentSelection) (*foreignPlan, error) {
	if action != "buy" {
		return planForeign(source, order, action, "", wallet, protocol)
	}
	if s.Release == nil || s.Release.ServiceFeeVersion != "holder-v1" || s.Release.FeeAuthorizationKeyHash == "" {
		return nil, errors.New("JPG Value buy requires current private fee authority")
	}
	buyer, err := paymentKey(wallet, s.Network)
	if err != nil || buyer == order.Owner || buyer == s.Release.FeeAuthorizationKeyHash {
		return nil, errors.New("JPG Value buyer has a conflicting authority role")
	}
	g := order.JPGGeneralValue
	manifest := g.Manifest
	manifest.SourceAllocations = []cardano.MarketOrderSourceAllocation{
		{Role: cardano.MarketOrderTaker, Address: wallet, Value: cardano.MarketOrderValue{Lovelace: "0", Assets: append([]cardano.Asset{}, manifest.Offered...)}},
		{Role: cardano.MarketOrderMaker, Address: manifest.RefundAddress, Value: cardano.MarketOrderValue{Lovelace: source.Lovelace}},
	}
	payments, err := cardano.ResolveMarketOrderPayments(manifest, selected)
	if err != nil {
		return nil, err
	}
	plan := &foreignPlan{UTxO: source, Order: order, MarketOrder: &manifest, NFTDeposit: new(big.Int), Refund: new(big.Int), Terms: &MarketTerms{Payouts: []Payout{}, Seller: "0", Royalty: "0", VenueFee: "0", Deposit: "0", Escrow: source.Lovelace, NFTDeposit: "0"}}
	plan.GeneralPayments = payments
	plan.MinimumFunding = new(big.Int)
	prices := map[string]*big.Int{}
	for _, asset := range manifest.Offered {
		if s.isFeeReceiptPolicy(asset.Unit[:56]) {
			return nil, errors.New("JPG source cannot trade fee authority receipts")
		}
	}
	for index, payment := range payments {
		key, _ := paymentKey(payment.Address, s.Network)
		if key == buyer || key == s.Release.FeeAuthorizationKeyHash || payment.Address == s.Release.ServiceAddress {
			return nil, errors.New("JPG payment aliases buyer or private authority")
		}
		for _, asset := range payment.Value.Assets {
			if s.isFeeReceiptPolicy(asset.Unit[:56]) {
				return nil, errors.New("JPG payment cannot use fee authority receipts")
			}
			if prices[asset.Unit] == nil {
				prices[asset.Unit] = new(big.Int)
			}
			prices[asset.Unit].Add(prices[asset.Unit], mustAmount(asset.Quantity))
		}
		chunks, err := cardano.SplitMarketOrderPayment(payment)
		if err != nil {
			return nil, err
		}
		// Reserve the refund, delivery and private-service outputs in the body bound.
		if len(plan.Outputs)+len(chunks)+3 > 256 {
			return nil, errors.New("JPG payments exceed the transaction output bound")
		}
		label := g.Labels[index]
		for _, chunk := range chunks {
			value := map[string]*big.Int{}
			for _, asset := range chunk.Value.Assets {
				value[asset.Unit] = mustAmount(asset.Quantity)
			}
			economic := mustAmount(chunk.Value.Lovelace)
			coins, err := outputMinimum(chunk.Address, economic, value, nil, protocol.CoinsPerUtxoByte)
			if err != nil {
				return nil, err
			}
			plan.MinimumFunding.Add(plan.MinimumFunding, new(big.Int).Sub(coins, economic))
			plan.Outputs = append(plan.Outputs, foreignOutput{Address: chunk.Address, Coins: coins, Assets: value, Label: label})
			plan.Terms.Payouts = append(plan.Terms.Payouts, Payout{Address: chunk.Address, Lovelace: coins.String(), Assets: append([]cardano.Asset(nil), chunk.Value.Assets...), Label: label})
		}
		economic := mustAmount(payment.Value.Lovelace)
		if label == "Seller" {
			plan.Terms.Seller = new(big.Int).Add(mustAmount(plan.Terms.Seller), economic).String()
		}
		if label == "Venue fee" {
			plan.Terms.VenueFee = new(big.Int).Add(mustAmount(plan.Terms.VenueFee), economic).String()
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
	value := map[string]*big.Int{}
	for _, asset := range manifest.Offered {
		value[asset.Unit] = mustAmount(asset.Quantity)
	}
	deposit, err := outputMinimum(wallet, twoADA, value, nil, protocol.CoinsPerUtxoByte)
	if err != nil {
		return nil, err
	}
	plan.NFTDeposit.Set(deposit)
	plan.Terms.NFTDeposit = deposit.String()
	plan.Outputs = append(plan.Outputs, foreignOutput{Address: wallet, Coins: deposit, Assets: value, Label: "Assets delivered to you"})
	for unit, quantity := range prices {
		plan.PriceAssets = append(plan.PriceAssets, cardano.Asset{Unit: unit, Quantity: quantity.String()})
	}
	sort.Slice(plan.PriceAssets, func(i, j int) bool { return plan.PriceAssets[i].Unit < plan.PriceAssets[j].Unit })
	return plan, nil
}

func jpgGeneralPresentation(wallet string, plan *foreignPlan) []Payout {
	rows := []Payout{}
	minimum := plan.MinimumFunding
	for i, p := range plan.GeneralPayments {
		rows = append(rows, Payout{Address: p.Address, Lovelace: p.Value.Lovelace, Assets: append([]cardano.Asset(nil), p.Value.Assets...), Label: plan.Order.JPGGeneralValue.Labels[i], Side: "debit"})
	}
	rows = append(rows, Payout{Address: plan.MarketOrder.RefundAddress, Lovelace: plan.Refund.String(), Label: "Source escrow returned to owner", Side: "info"})
	if minimum.Sign() > 0 {
		rows = append(rows, Payout{Address: wallet, Lovelace: minimum.String(), Label: "Additional output funding", Side: "debit"})
	}
	rows = append(rows, Payout{Address: wallet, Lovelace: plan.NFTDeposit.String(), Label: "ADA with received assets", Side: "debit"}, Payout{Address: wallet, Lovelace: "0", Assets: append([]cardano.Asset{}, plan.MarketOrder.Offered...), Label: "Assets delivered to you", Side: "credit"})
	return rows
}

func (c *check) jpgGeneralContext(source cardano.UTxO, order *cardano.ForeignOrder) error {
	b := c.r.Intent.Build
	if b == nil || b.Action != "buy" || len(b.Listings) != 1 || c.legacySettlement != nil || c.cnftSettlement != nil || c.s.Release == nil || c.s.Release.ServiceFeeVersion != "holder-v1" || c.s.Loyalty == nil || c.r.FeeQuoteID == "" || c.serviceAmount == nil || c.tx.Ledger.AssetMint() != nil {
		return errors.New("JPG Value buy requires one source and authoritative private fee quote")
	}
	if len(b.SelectedReceives) > 0 && !reflect.DeepEqual(b.SelectedReceives, order.JPGGeneralValue.Manifest.Offered) {
		return errors.New("JPG source delivers the complete reviewed basket")
	}
	for _, payout := range order.JPGGeneralValue.Manifest.Obligations {
		if key, err := paymentKey(payout.Address, c.s.Network); err == nil && (c.walletKeys[key] || key == c.s.Release.FeeAuthorizationKeyHash) {
			return errors.New("JPG recipient aliases connected wallet or private fee authority")
		}
	}
	for _, input := range c.inputs {
		if input.Ref == source.Ref {
			continue
		}
		key, err := paymentKey(input.Address, c.s.Network)
		if err != nil || !c.walletKeys[key] || input.DatumType == "inline" || input.DatumHash != "" || input.Datum != nil && input.Datum != "" || input.ReferenceScript != nil {
			return errors.New("JPG requires ordinary connected-wallet funding")
		}
	}
	for _, input := range c.tx.Ledger.Collateral() {
		if ref(input) == source.Ref {
			return errors.New("JPG source cannot be collateral")
		}
	}
	for _, output := range common.TransactionOutputsAndCollateralReturn(c.tx.Ledger) {
		if output.ScriptRef() != nil {
			return errors.New("JPG buy cannot introduce reference scripts")
		}
	}
	return nil
}
