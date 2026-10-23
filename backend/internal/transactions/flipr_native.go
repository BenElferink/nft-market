package transactions

import (
	"errors"
	"math/big"
	"reflect"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/blinklabs-io/gouroboros/ledger/common"
)

func isFliprNativeOrder(order *cardano.ForeignOrder) bool {
	return order != nil && order.FliprNative != nil && order.Legacy != nil && order.Legacy.Profile == "flipr-v2" && order.Profile.ID == "flipr-v2" && order.Profile.PaymentHash == cardano.LegacyFliprV2Hash && order.Profile.Language == "PlutusV1"
}

func checkFliprNativeListing(listing Listing, order *cardano.ForeignOrder) error {
	if !isFliprNativeOrder(order) {
		return nil
	}
	var native *cardano.NativePrice
	var consideration []cardano.Asset
	if !order.RecoveryOnly {
		native = cardano.FliprNativePrice(order.FliprNative)
		consideration = []cardano.Asset{{Unit: order.FliprNative.PaymentPolicy + order.FliprNative.PaymentName, Quantity: order.FliprNative.Quantity.String()}}
	}
	if !reflect.DeepEqual(listing.NativePrice, native) || !reflect.DeepEqual(listing.PriceAssets, consideration) {
		return errors.New("Flipr native consideration differs from its live authenticated source")
	}
	return nil
}

// Receipt delivery is already included by NormalizeFliprNativeBuy. Routing this
// plan through the generic legacy receipt appender would duplicate that asset.
func planForeignFliprNativeForService(s Service, source cardano.UTxO, order *cardano.ForeignOrder, action, wallet string, protocol provider.Protocol) (*foreignPlan, error) {
	if !isFliprNativeOrder(order) {
		return nil, errors.New("expected exact native Flipr order")
	}
	current, err := cardano.ParseForeignFliprNative(source, s.Network)
	if err != nil || !reflect.DeepEqual(current.FliprNative, order.FliprNative) || current.RecoveryOnly != order.RecoveryOnly {
		return nil, errors.New("Flipr native order changed after resolution")
	}
	plan := &foreignPlan{UTxO: source, Order: order, MarketOrder: order.LegacyNamedValue, Terms: &MarketTerms{Payouts: []Payout{}, Seller: "0", Royalty: "0", VenueFee: "0", Deposit: "0", Escrow: source.Lovelace, NFTDeposit: "0"}, NFTDeposit: new(big.Int), Refund: new(big.Int)}
	if !order.RecoveryOnly {
		plan.PriceAssets = []cardano.Asset{{Unit: order.FliprNative.PaymentPolicy + order.FliprNative.PaymentName, Quantity: order.FliprNative.Quantity.String()}}
	}
	if action == "unlist" {
		if order.RecoveryAddress != "" {
			wallet = order.RecoveryAddress
		}
		recovery, err := cardano.PlanFliprNativeRecovery(source, s.Network, wallet)
		if err != nil {
			return nil, err
		}
		value := inputAssets(source)
		coins, err := outputMinimum(recovery.RefundAddress, recovery.InputLovelace, value, nil, protocol.CoinsPerUtxoByte)
		if err != nil {
			return nil, err
		}
		plan.Outputs = []foreignOutput{{Address: recovery.RefundAddress, Coins: coins, Assets: value, Label: "Returned to you"}}
		plan.Refund.Set(coins)
		plan.Terms.Deposit = coins.String()
		return plan, nil
	}
	if action != "buy" || order.RecoveryOnly {
		return nil, errors.New("native Flipr supports its buy and typed owner cancellation branches")
	}
	if s.Release == nil || s.Release.ServiceFeeVersion != "holder-v1" || s.Release.FeeAuthorizationKeyHash == "" {
		return nil, errors.New("native Flipr purchase requires the pinned private fee release")
	}
	if s.isFeeReceiptPolicy(order.Policy) || s.isFeeReceiptPolicy(order.FliprNative.PaymentPolicy) {
		return nil, errors.New("fee authorization receipts cannot be native Flipr trade assets")
	}
	pure, err := cardano.PlanFliprNativePurchase(source, wallet, s.Network)
	if err != nil {
		return nil, err
	}
	if pure.PriceAssets[0].Unit == order.Policy+order.Name {
		return nil, errors.New("native Flipr payment cannot be its source NFT")
	}
	normalized, err := cardano.NormalizeFliprNativeBuy(pure, protocol.CoinsPerUtxoByte, s.Release.FeeAuthorizationKeyHash)
	if err != nil {
		return nil, err
	}
	seller, royalty, fee := new(big.Int), new(big.Int), new(big.Int)
	for _, payout := range normalized.Payouts {
		value := map[string]*big.Int{}
		for _, asset := range payout.Assets {
			value[asset.Unit] = mustAmount(asset.Quantity)
		}
		label := payout.Label
		if label == "NFT delivery" {
			label = "ADA with your NFT"
		}
		plan.Outputs = append(plan.Outputs, foreignOutput{Address: payout.Address, Coins: new(big.Int).Set(payout.Lovelace), Assets: value, Label: label})
		switch label {
		case "Seller":
			seller.Add(seller, payout.Lovelace)
		case "Collection royalties":
			royalty.Add(royalty, payout.Lovelace)
		case "Venue fee":
			fee.Add(fee, payout.Lovelace)
		case "Source escrow returned to owner":
			plan.Refund.Set(payout.Lovelace)
		case "ADA with your NFT":
			plan.NFTDeposit.Set(payout.Lovelace)
		}
		if label != "Source escrow returned to owner" && label != "ADA with your NFT" {
			plan.Terms.Payouts = append(plan.Terms.Payouts, Payout{Address: payout.Address, Lovelace: payout.Lovelace.String(), Assets: append([]cardano.Asset(nil), payout.Assets...), Label: label})
		}
	}
	plan.Terms.Seller, plan.Terms.Royalty, plan.Terms.VenueFee = seller.String(), royalty.String(), fee.String()
	plan.Terms.Deposit, plan.Terms.NFTDeposit = plan.Refund.String(), plan.NFTDeposit.String()
	return plan, nil
}

func fliprNativePlanPrice(plan *foreignPlan) *big.Int {
	if len(plan.Outputs) == 1 && plan.Outputs[0].Label == "Returned to you" {
		return new(big.Int)
	}
	total := new(big.Int)
	for _, output := range plan.Outputs {
		total.Add(total, output.Coins)
	}
	return total.Sub(total, new(big.Int).Add(mustAmount(plan.UTxO.Lovelace), plan.NFTDeposit))
}

func fliprNativePresentation(action, wallet string, plan *foreignPlan) []Payout {
	if action == "unlist" {
		payouts := []Payout{{Address: plan.Outputs[0].Address, Lovelace: plan.Refund.String(), Assets: payoutAssetRows(plan.Outputs[0].Assets), Label: "Returned to you", Side: "info"}}
		if extra := new(big.Int).Sub(plan.Refund, mustAmount(plan.UTxO.Lovelace)); extra.Sign() > 0 {
			payouts = append(payouts, Payout{Address: wallet, Lovelace: extra.String(), Label: "Additional output funding", Side: "debit"})
		}
		return payouts
	}
	payouts := []Payout{}
	for _, output := range plan.Outputs {
		if output.Label == "ADA with your NFT" {
			continue
		}
		side := "debit"
		if output.Label == "Source escrow returned to owner" {
			side = "info"
		}
		payouts = append(payouts, Payout{Address: output.Address, Lovelace: output.Coins.String(), Assets: payoutAssetRows(output.Assets), Label: output.Label, Side: side})
	}
	if extra := new(big.Int).Sub(plan.Refund, mustAmount(plan.UTxO.Lovelace)); extra.Sign() > 0 {
		payouts = append(payouts, Payout{Address: plan.Order.Seller, Lovelace: extra.String(), Label: "Additional ADA funding", Side: "debit"})
	}
	return append(payouts, Payout{Address: wallet, Lovelace: plan.NFTDeposit.String(), Label: "ADA with your NFT", Side: "debit"})
}

func (c *check) fliprNativeContext(source cardano.UTxO, order *cardano.ForeignOrder) error {
	if !isFliprNativeOrder(order) || source.ReferenceScript != nil || source.DatumType != "hash" || c.r.Intent.Build == nil {
		return errors.New("native Flipr requires its exact original hash-datum source")
	}
	action, actor := c.r.Intent.Build.Action, order.Owner
	var receipt *cardano.LegacyFeeReceipt
	if action == "buy" {
		if c.legacySettlement == nil || c.legacySettlement.Source != source.Ref || c.legacySettlement.Receipt == nil || c.s.Release == nil || c.s.Loyalty == nil || c.serviceAmount == nil {
			return errors.New("native Flipr purchase requires its authoritative private fee context")
		}
		actor, receipt = c.legacySettlement.Signer, c.legacySettlement.Receipt
		if actor == order.Owner || actor == c.s.Release.FeeAuthorizationKeyHash {
			return errors.New("native Flipr buyer must differ from owner and private authority")
		}
		pure, err := cardano.PlanFliprNativePurchase(source, c.r.Wallet.ChangeAddress, c.s.Network)
		if err != nil || pure.RequiredSigner != actor || c.s.isFeeReceiptPolicy(pure.Datum.PaymentPolicy) {
			return errors.New("native Flipr actor or payment unit changed")
		}
		expected, err := cardano.NewLegacyFeeReceipt(c.s.Release.FeeAuthorizationKeyHash, source.Ref)
		if err != nil || *expected != *receipt {
			return errors.New("native Flipr fee receipt is not source-bound")
		}
		if err = cardano.ValidateLegacyFeeReceipt(c.tx, expected); err != nil {
			return err
		}
	} else if action == "unlist" {
		if c.legacySettlement != nil || c.tx.Ledger.AssetMint() != nil || c.r.FeeQuoteID != "" {
			return errors.New("native Flipr owner cancellation cannot mint or acquire fee authority")
		}
		ownerAddress, err := foreignPaymentOwnerAddress(order, c.r.Wallet, c.s.Network)
		if err != nil {
			return err
		}
		if _, err = cardano.PlanFliprNativeRecovery(source, c.s.Network, ownerAddress); err != nil {
			return err
		}
	} else {
		return errors.New("native Flipr has no offer or atomic migration action")
	}
	if len(c.tx.Ledger.ReferenceInputs()) != 0 || len(c.tx.Ledger.RequiredSigners()) != 1 || c.tx.Ledger.RequiredSigners()[0].String() != actor {
		return errors.New("native Flipr requires one operation signer and no reference inputs")
	}
	unit := order.Policy + order.Name
	for _, input := range c.inputs {
		if input.Ref == source.Ref {
			continue
		}
		key, err := paymentKey(input.Address, c.s.Network)
		if err != nil || !c.walletKeys[key] || input.DatumType == "inline" || input.Datum != nil && input.Datum != "" || input.DatumHash != "" || input.ReferenceScript != nil || receipt != nil && input.Quantity(unit).Sign() != 0 {
			return errors.New("native Flipr requires one source and ordinary connected-wallet funding")
		}
	}
	for _, input := range c.tx.Ledger.Collateral() {
		if ref(input) == source.Ref {
			return errors.New("native Flipr source cannot be collateral")
		}
	}
	carrying := 0
	for _, output := range common.TransactionOutputsAndCollateralReturn(c.tx.Ledger) {
		address, err := cardano.OutputAddress(output)
		if err != nil {
			return err
		}
		if _, err := paymentKey(address, c.s.Network); err != nil || output.Datum() != nil || output.ScriptRef() != nil {
			return errors.New("native Flipr outputs must be ordinary and V1-compatible")
		}
		if output.DatumHash() != nil && (receipt == nil || address != c.s.Release.ServiceAddress || output.DatumHash().String() != cardano.LegacyServiceTagHash()) {
			return errors.New("native Flipr permits only its exact hashed service marker")
		}
		value := assets(output)
		if receipt != nil && (value[unit] != nil || value[receipt.Unit] != nil) {
			if address != c.r.Wallet.ChangeAddress || len(value) != 2 || value[unit] == nil || value[unit].Cmp(big.NewInt(1)) != 0 || value[receipt.Unit] == nil || value[receipt.Unit].Cmp(big.NewInt(1)) != 0 {
				return errors.New("native Flipr NFT and receipt must remain together at the buyer")
			}
			carrying++
		}
	}
	if receipt != nil && carrying != 1 {
		return errors.New("native Flipr exact NFT/receipt delivery is missing or duplicated")
	}
	return nil
}
