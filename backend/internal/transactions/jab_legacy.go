package transactions

import (
	"context"
	"errors"
	"math/big"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/blinklabs-io/gouroboros/ledger/common"
)

func isJabLegacyOrder(order *cardano.ForeignOrder) bool {
	return order != nil && order.Profile.ID == "jab-legacy" && order.Profile.PaymentHash == cardano.JabLegacyHash && order.Profile.Language == "PlutusV1" && order.Legacy != nil && order.Legacy.Profile == "jab-legacy"
}

// Only exact live-source admission can create JOB's private mint/service
// context. The generic native-mint gate remains closed to unrelated sources.
func (c *check) bindJabLegacySettlement(ctx context.Context) (bool, error) {
	b := c.r.Intent.Build
	if b == nil || b.Action != "buy" || len(b.Listings) != 1 {
		return false, nil
	}
	listing := b.Listings[0]
	source, found := c.inputs[listing.UTxO.String()]
	if !found {
		return false, nil
	}
	profile, err := cardano.MarketProfileForAddress(source.Address, c.s.Network)
	if err != nil || profile.ID != "jab-legacy" {
		return false, nil
	}
	if !profile.Allows("buy") || profile.PaymentHash != cardano.JabLegacyHash || profile.Language != "PlutusV1" || listing.MarketProfile != profile.ID || listing.Venue != profile.Venue || listing.MarketAddress != source.Address {
		return true, errors.New("JOB legacy purchase requires its approved live deployment")
	}
	if source.Datum == nil && source.DatumHash != "" {
		source.Datum, err = c.s.Provider.Datum(ctx, source.DatumHash)
		if err != nil {
			return true, err
		}
	}
	pure, err := cardano.PlanJabLegacyPurchase(source, c.s.Network)
	if err != nil {
		return true, err
	}
	if c.s.Release == nil || c.s.Release.ServiceFeeVersion != "holder-v1" || c.s.Loyalty == nil || c.serviceAmount == nil {
		return true, errors.New("JOB legacy purchase requires authoritative private fee authorization")
	}
	payer, err := paymentKey(c.r.Wallet.ChangeAddress, c.s.Network)
	if err != nil {
		return true, err
	}
	if payer == pure.Order.Owner || payer == c.s.Release.FeeAuthorizationKeyHash {
		return true, errors.New("JOB legacy buyer must differ from seller and private fee authority")
	}
	receipt, err := cardano.NewLegacyFeeReceipt(c.s.Release.FeeAuthorizationKeyHash, source.Ref)
	if err != nil {
		return true, err
	}
	if err = cardano.ValidateLegacyFeeReceipt(c.tx, receipt); err != nil {
		return true, err
	}
	order, err := cardano.ParseJabLegacyOrder(source, c.s.Network)
	if err != nil {
		return true, err
	}
	c.inputs[source.Ref.String()] = source
	c.legacySettlement = &legacySettlementContext{Source: source.Ref, Signer: payer, Receipt: receipt}
	return true, c.jabLegacyContext(source, order)
}

// JOB looks up each required full payout address exactly once. A seller's
// escrow and proceeds therefore share one output; arbitrary refund splitting
// and payment-key-only matches cannot satisfy the prepared settlement.
func planForeignJabLegacy(u cardano.UTxO, order *cardano.ForeignOrder, action, wallet string, p provider.Protocol) (*foreignPlan, error) {
	if !isJabLegacyOrder(order) {
		return nil, errors.New("expected exact JOB legacy order")
	}
	plan := &foreignPlan{UTxO: u, Order: order, Terms: &MarketTerms{Payouts: []Payout{}, Seller: "0", Royalty: "0", VenueFee: "0", Deposit: "0", Escrow: u.Lovelace, NFTDeposit: "0"}, NFTDeposit: new(big.Int), Refund: new(big.Int), MinimumFunding: new(big.Int)}
	if action == "unlist" {
		if order.RecoveryAddress != "" {
			wallet = order.RecoveryAddress
		}
		recovery, err := cardano.PlanJabLegacyRecovery(u, "mainnet", wallet)
		if err != nil {
			return nil, err
		}
		value := map[string]*big.Int{}
		for _, asset := range recovery.InputAssets {
			value[asset.Unit] = mustAmount(asset.Quantity)
		}
		coins, err := outputMinimum(recovery.RefundAddress, recovery.InputLovelace, value, nil, p.CoinsPerUtxoByte)
		if err != nil {
			return nil, err
		}
		plan.Outputs = append(plan.Outputs, foreignOutput{Address: recovery.RefundAddress, Coins: coins, Assets: value, Label: "Returned to you"})
		plan.Refund.Set(coins)
		plan.Terms.Deposit = coins.String()
		return plan, nil
	}
	if action != "buy" || order.RecoveryOnly {
		return nil, errors.New("JOB legacy supports only proven ADA buy and owner recovery")
	}
	pure, err := cardano.PlanJabLegacyPurchase(u, "mainnet")
	if err != nil {
		return nil, err
	}
	payer, err := paymentKey(wallet, "mainnet")
	if err != nil || payer == pure.Order.Owner {
		return nil, errors.New("JOB legacy requires a distinct ordinary buyer")
	}
	seller, royalty, venue := new(big.Int).Set(pure.SellerLovelace), new(big.Int).Set(pure.RoyaltyLovelace), new(big.Int).Set(pure.VenueFeeLovelace)
	for _, payout := range pure.Payouts {
		if payout.Address == wallet {
			return nil, errors.New("JOB legacy delivery aliases a required full payout address")
		}
		value := map[string]*big.Int{}
		if payout.Label == "Seller" {
			for _, asset := range pure.IncidentalAssets {
				value[asset.Unit] = mustAmount(asset.Quantity)
			}
		}
		coins, err := outputMinimum(payout.Address, payout.Lovelace, value, nil, p.CoinsPerUtxoByte)
		if err != nil {
			return nil, err
		}
		plan.MinimumFunding.Add(plan.MinimumFunding, new(big.Int).Sub(coins, payout.Lovelace))
		plan.Outputs = append(plan.Outputs, foreignOutput{Address: payout.Address, Coins: coins, Assets: value, Label: payout.Label})
		plan.Terms.Payouts = append(plan.Terms.Payouts, Payout{Address: payout.Address, Lovelace: coins.String(), Assets: payoutAssetRows(value), Label: payout.Label})
	}
	unit := pure.Order.Sale.Policy + pure.Order.Sale.Name
	delivery := map[string]*big.Int{unit: big.NewInt(1)}
	coins, err := outputMinimum(wallet, twoADA, delivery, nil, p.CoinsPerUtxoByte)
	if err != nil {
		return nil, err
	}
	plan.Outputs = append(plan.Outputs, foreignOutput{Address: wallet, Coins: coins, Assets: delivery, Label: "ADA with your NFT"})
	plan.NFTDeposit.Set(coins)
	plan.Refund.Set(pure.DepositLovelace)
	plan.Terms.Seller, plan.Terms.Royalty, plan.Terms.VenueFee = seller.String(), royalty.String(), venue.String()
	plan.Terms.Deposit, plan.Terms.NFTDeposit = pure.DepositLovelace.String(), coins.String()
	return plan, nil
}

func (c *check) jabLegacyContext(source cardano.UTxO, order *cardano.ForeignOrder) error {
	if !isJabLegacyOrder(order) || source.DatumType != "hash" || source.ReferenceScript != nil {
		return errors.New("JOB legacy requires its authenticated original V1 source")
	}
	actor := order.Owner
	receipt := (*cardano.LegacyFeeReceipt)(nil)
	if c.legacySettlement != nil {
		if c.legacySettlement.Source != source.Ref || c.legacySettlement.Receipt == nil {
			return errors.New("JOB legacy cannot reuse another private operation context")
		}
		actor, receipt = c.legacySettlement.Signer, c.legacySettlement.Receipt
	}
	if len(c.tx.Ledger.ReferenceInputs()) != 0 || len(c.tx.Ledger.RequiredSigners()) != 1 || c.tx.Ledger.RequiredSigners()[0].String() != actor {
		return errors.New("JOB legacy requires one operation body signer and no reference inputs")
	}
	for _, input := range c.inputs {
		if input.Ref == source.Ref {
			continue
		}
		key, err := paymentKey(input.Address, c.s.Network)
		if err != nil || !c.walletKeys[key] || input.DatumType == "inline" || input.Datum != nil && input.Datum != "" || input.DatumHash != "" || input.ReferenceScript != nil {
			return errors.New("JOB legacy requires a single script source and ordinary connected-wallet funding")
		}
	}
	for _, input := range c.tx.Ledger.Collateral() {
		if ref(input) == source.Ref {
			return errors.New("JOB legacy source cannot become collateral")
		}
	}
	for _, output := range common.TransactionOutputsAndCollateralReturn(c.tx.Ledger) {
		if _, err := paymentKey(output.Address().String(), c.s.Network); err != nil || output.Datum() != nil || output.DatumHash() != nil || output.ScriptRef() != nil {
			return errors.New("JOB legacy requires datum-free ordinary outputs and collateral return")
		}
	}
	if receipt == nil {
		if _, err := cardano.PlanJabLegacyRecovery(source, c.s.Network, mustJabLegacyOwnerAddress(c, order)); err != nil {
			return err
		}
		if c.tx.Ledger.AssetMint() != nil {
			return errors.New("JOB legacy recovery cannot mint")
		}
		return nil
	}
	pure, err := cardano.PlanJabLegacyPurchase(source, c.s.Network)
	if err != nil {
		return err
	}
	if c.s.Release == nil || actor == pure.Order.Owner || actor == c.s.Release.FeeAuthorizationKeyHash {
		return errors.New("JOB legacy actor differs from the authenticated purchase")
	}
	expected, err := cardano.NewLegacyFeeReceipt(c.s.Release.FeeAuthorizationKeyHash, source.Ref)
	if err != nil || *expected != *receipt {
		return errors.New("JOB legacy private receipt is not source-bound")
	}
	if err = cardano.ValidateLegacyFeeReceipt(c.tx, expected); err != nil {
		return err
	}
	required := map[string]bool{}
	for _, payout := range pure.Payouts {
		required[payout.Address] = true
	}
	if required[c.r.Wallet.ChangeAddress] || required[c.s.Release.ServiceAddress] || c.r.Wallet.ChangeAddress == c.s.Release.ServiceAddress {
		return errors.New("JOB legacy service or buyer address aliases a required payout")
	}
	for _, wallet := range c.r.Wallet.Addresses {
		if wallet == c.s.Release.ServiceAddress {
			return errors.New("JOB legacy service address aliases a wallet address")
		}
	}
	counts := map[string]int{}
	carrying := 0
	unit := pure.Order.Sale.Policy + pure.Order.Sale.Name
	for _, output := range c.tx.Ledger.Outputs() {
		address, err := cardano.OutputAddress(output)
		if err != nil {
			return err
		}
		counts[address]++
		value := assets(output)
		if value[unit] != nil || value[receipt.Unit] != nil {
			if address != c.r.Wallet.ChangeAddress || len(value) != 2 || value[unit] == nil || value[unit].Cmp(big.NewInt(1)) != 0 || value[receipt.Unit] == nil || value[receipt.Unit].Cmp(big.NewInt(1)) != 0 {
				return errors.New("JOB legacy source NFT and receipt must remain together at the buyer")
			}
			carrying++
		}
	}
	if carrying != 1 {
		return errors.New("JOB legacy exact NFT/receipt delivery is missing or duplicated")
	}
	for address := range required {
		if counts[address] != 1 {
			return errors.New("JOB legacy requires exactly one output for each complete payout address")
		}
	}
	return nil
}
func mustJabLegacyOwnerAddress(c *check, order *cardano.ForeignOrder) string {
	address, _ := foreignPaymentOwnerAddress(order, c.r.Wallet, c.s.Network)
	return address
}

// Called only from the ordinary service matching path. No output datum is used
// for JOB; exact source/profile/receipt identity establishes the private scope.
func (c *check) jabLegacyServiceTag(output common.TransactionOutput) bool {
	if c.legacySettlement == nil || c.legacySettlement.Receipt == nil || c.s.Release == nil || c.r.Intent.Build == nil || c.r.Intent.Build.Action != "buy" || len(c.r.Intent.Build.Listings) != 1 {
		return false
	}
	listing := c.r.Intent.Build.Listings[0]
	source, found := c.inputs[c.legacySettlement.Source.String()]
	if !found || listing.UTxO != source.Ref || listing.MarketProfile != "jab-legacy" || listing.MarketAddress != source.Address {
		return false
	}
	profile, err := cardano.MarketProfileForAddress(source.Address, c.s.Network)
	if err != nil || profile.ID != "jab-legacy" || profile.PaymentHash != cardano.JabLegacyHash || profile.Language != "PlutusV1" || source.DatumType != "hash" {
		return false
	}
	expected, err := cardano.NewLegacyFeeReceipt(c.s.Release.FeeAuthorizationKeyHash, source.Ref)
	if err != nil || *expected != *c.legacySettlement.Receipt || cardano.ValidateLegacyFeeReceipt(c.tx, expected) != nil {
		return false
	}
	return output.Address().String() == c.s.Release.ServiceAddress && output.Datum() == nil && output.DatumHash() == nil && output.ScriptRef() == nil
}
