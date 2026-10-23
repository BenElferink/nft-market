package transactions

import (
	"errors"
	"math/big"
	"reflect"

	"github.com/benelferink/nft-market/backend/internal/cardano"
)

func tokenRiotCompleteListing(l Listing, source cardano.UTxO, order *cardano.ForeignOrder, action string) error {
	if order.TokenRiotValue == nil && l.MarketOrder == nil {
		return nil
	}
	live, err := cardano.ForeignTokenRiotValueOrder(source, nil, "mainnet")
	if err != nil {
		return err
	}
	if live.TokenRiot == nil || live.TokenRiot.Kind != "ask" {
		return errors.New("Token Riot listing source must be an original Swappable ask")
	}
	*order = *live
	if l.MarketOrder == nil {
		return errors.New("Token Riot complete source requires its authenticated order manifest")
	}
	given, expected := *l.MarketOrder, live.TokenRiotValue.Manifest
	given.SourceAllocations = nil
	given.WalletFunding = nil
	if action == "unlist" {
		given.Offered = expected.Offered
	}
	if !sameMarketOrder(&given, &expected) || l.RecoveryOnly != order.RecoveryOnly || order.RecoveryOnly && action == "buy" || l.Asset.Unit != l.Asset.PolicyID+l.Asset.Name || l.Asset.PolicyID != l.PolicyID || l.Asset.Quantity != source.Quantity(l.Asset.Unit).String() || source.Quantity(l.Asset.Unit).Sign() <= 0 || l.MarketOwnerKey != order.Owner || l.Seller != order.Seller || !reflect.DeepEqual(l.NativePrice, cardano.TokenRiotNativePrice(order.TokenRiot)) {
		return errors.New("Token Riot complete source, focused raw unit or native price changed")
	}
	return validateForeignMetadata(order, l.Venue, l.MarketProfile, l.MarketAddress)
}
func tokenRiotCompletePaymentUnit(b *Build, order *cardano.ForeignOrder) (string, error) {
	if order.TokenRiotValue == nil {
		return b.SelectedPaymentUnit, nil
	}
	if order.TokenRiot == nil || order.TokenRiot.Kind != "ask" {
		return "", errors.New("Token Riot purchase requires a Swappable ask")
	}
	if len(b.SelectedReceives) > 0 && !tokenRiotSameAssets(b.SelectedReceives, order.TokenRiotValue.Manifest.Offered) {
		return "", errors.New("Token Riot source delivers its complete reviewed Value")
	}
	payments, err := cardano.ResolveMarketOrderPayments(order.TokenRiotValue.Manifest, b.SelectedPayments)
	if err != nil {
		return "", err
	}
	d := order.TokenRiot
	if d.Payment.PolicyID == "" {
		if b.SelectedPaymentUnit != "" {
			return "", errors.New("ADA price selects no native token")
		}
		return "", nil
	}
	if len(payments) == 0 {
		return "", errors.New("Token Riot native purchase has no original payment obligation")
	}
	assets := payments[0].Value.Assets
	if len(assets) != 1 || assets[0].Quantity != d.Payment.Amount.String() || assets[0].Unit[:56] != d.Payment.PolicyID || b.SelectedPaymentUnit != "" && b.SelectedPaymentUnit != assets[0].Unit {
		return "", errors.New("Token Riot requires one explicit complete payment unit")
	}
	return assets[0].Unit, nil
}

func tokenRiotCompleteOfferMetadata(o *Offer, source cardano.UTxO, target *cardano.UTxO, action string) (*cardano.TokenRiotValueOrder, error) {
	if o.MarketOrder == nil {
		return nil, nil
	}
	v, err := cardano.ParseTokenRiotValueOrder(source, target, "mainnet")
	if err != nil {
		return nil, err
	}
	given := *o.MarketOrder
	given.SourceAllocations = nil
	given.WalletFunding = nil
	if action == "cancel-offer" {
		given.Offered = v.Manifest.Offered
		given.Obligations = v.Manifest.Obligations
	}
	if !sameMarketOrder(&given, &v.Manifest) {
		return nil, errors.New("Token Riot offer complete Value or exact target obligations changed")
	}
	return v, nil
}

// The old compatibility path uses physical ADA terms. Complete manifests expose
// economic terms and minimum output funding separately, with every raw transfer.
func tokenRiotCompletePrepared(operation *tokenRiotOperation) error {
	p := operation.complete
	if p == nil {
		return nil
	}
	plan := operation.plan
	plan.MinimumFunding = new(big.Int)
	ordered := make([]cardano.TokenRiotOutput, 0, len(p.Outputs))
	for _, out := range p.Outputs {
		if out.Label != "NFT delivery" {
			ordered = append(ordered, out)
		}
	}
	for _, out := range p.Outputs {
		if out.Label == "NFT delivery" {
			ordered = append(ordered, out)
		}
	}
	if len(ordered) != len(operation.plan.Outputs) {
		return errors.New("Token Riot complete physical output count changed")
	}
	for index, out := range operation.plan.Outputs {
		original := ordered[index]
		label := original.Label
		if label == "NFT delivery" {
			label = "ADA with your NFT"
			if operation.build.Action == "accept-offer" {
				label = "ADA with the offeror's NFT"
			}
		}
		if label == "Order returned" {
			label = "Returned to you"
		}
		if original.Address != out.Address || label != out.Label || !tokenRiotSameAssets(original.Assets, tokenRiotAssets(out.Assets)) {
			return errors.New("Token Riot complete physical output lost its ordered economic source")
		}
		plan.MinimumFunding.Add(plan.MinimumFunding, new(big.Int).Sub(out.Coins, original.Lovelace))
	}

	if operation.rawPeer {
		return tokenRiotRawPeerPrepared(operation)
	}
	plan.Terms.Seller = p.Price.String()
	if operation.build.Action != "buy" && operation.build.Action != "accept-offer" {
		plan.Terms.Seller = "0"
	}
	plan.Terms.VenueFee = p.VenueFeeLovelace.String()
	plan.Terms.Royalty = p.RoyaltyLovelace.String()
	plan.Terms.Escrow = operation.sources[0].Lovelace
	plan.PriceAssets = append([]cardano.Asset{}, p.PriceAssets...)
	if operation.build.Action == "buy" || operation.build.Action == "unlist" {
		operation.build.Listings[0].MarketOrder = &p.Manifest
	} else {
		operation.build.Offer.MarketOrder = &p.Manifest
		if operation.build.Action == "accept-offer" {
			if operation.build.Listing == nil || p.TargetManifest == nil {
				return errors.New("Token Riot target source manifest missing")
			}
			operation.build.Listing.MarketOrder = p.TargetManifest
			source := operation.sources[1]
			operation.build.Listing.MarketTerms = &MarketTerms{Payouts: []Payout{}, Seller: "0", Royalty: "0", VenueFee: "0", Deposit: source.Lovelace, Escrow: source.Lovelace, NFTDeposit: "0"}
		}
	}
	if operation.build.Action == "unlist" || operation.build.Action == "cancel-offer" {
		plan.Refund.Set(mustAmount(operation.sources[0].Lovelace))
		plan.Terms.Deposit = operation.sources[0].Lovelace
	}
	return nil
}
func tokenRiotCompletePresentation(operation *tokenRiotOperation, wallet string) []Payout {
	p := operation.complete
	if p == nil {
		return nil
	}
	if operation.rawPeer {
		return tokenRiotRawPeerPresentation(operation, wallet)
	}
	action := operation.build.Action
	rows := []Payout{}
	for _, out := range p.Outputs {
		if out.Label == "NFT delivery" {
			coins := operation.plan.NFTDeposit.String()
			label := "ADA with received assets"
			assetLabel := "Assets delivered to you"
			side := "credit"
			if action == "accept-offer" {
				label = "ADA with requested assets"
				assetLabel = "Complete target delivered to offeror"
				side = "debit"
			}
			rows = append(rows, Payout{Address: out.Address, Lovelace: coins, Label: label, Side: "info"}, Payout{Address: out.Address, Lovelace: "0", Assets: append([]cardano.Asset(nil), out.Assets...), Label: assetLabel, Side: side})
			continue
		}
		if out.Label == "Order returned" {
			rows = append(rows, Payout{Address: out.Address, Lovelace: operation.sources[0].Lovelace, Assets: append([]cardano.Asset(nil), out.Assets...), Label: "Returned to you", Side: "info"})
			continue
		}
		side := "info"
		if action == "buy" || action == "unlist" || action == "accept-offer" && out.Label == "Venue fee" {
			side = "debit"
		}
		if action == "accept-offer" && out.Label == "Seller" {
			side = "credit"
		}
		rows = append(rows, Payout{Address: out.Address, Lovelace: out.Lovelace.String(), Assets: append([]cardano.Asset(nil), out.Assets...), Label: out.Label, Side: side})
	}
	if operation.plan.MinimumFunding.Sign() > 0 {
		rows = append(rows, Payout{Address: wallet, Lovelace: operation.plan.MinimumFunding.String(), Label: "Additional output funding", Side: "debit"})
	}
	return rows
}
func (c *check) tokenRiotCompleteContext(operation *tokenRiotOperation) error {
	if operation.complete == nil {
		return nil
	}
	b := operation.build
	if len(b.SelectedReceives) > 0 && b.Action != "buy" {
		return errors.New("Token Riot complete operation cannot select a partial receive")
	}
	if c.tx.Ledger.AssetMint() != nil {
		return errors.New("Token Riot complete operation cannot mint")
	}
	sources := map[cardano.Ref]bool{}
	for _, u := range operation.sources {
		sources[u.Ref] = true
		for _, a := range u.Assets {
			if (b.Action == "buy" || b.Action == "accept-offer") && c.s.isFeeReceiptPolicy(a.Unit[:56]) {
				return errors.New("fee receipts cannot be traded as complete Token Riot source Value")
			}
		}
	}
	for _, u := range c.inputs {
		if sources[u.Ref] {
			continue
		}
		key, err := paymentKey(u.Address, c.s.Network)
		if err != nil || !c.walletKeys[key] || u.Datum != nil && u.Datum != "" || u.DatumHash != "" || u.DatumType != "" && u.DatumType != "none" || u.ReferenceScript != nil {
			return errors.New("Token Riot complete funding must be ordinary connected-wallet Value")
		}
	}
	for _, a := range operation.priceAssets {
		if c.s.isFeeReceiptPolicy(a.Unit[:56]) {
			return errors.New("fee receipts cannot be Token Riot consideration")
		}
	}
	for _, out := range operation.plan.Outputs {
		key, err := paymentKey(out.Address, c.s.Network)
		if out.Address == c.s.Release.ServiceAddress || err == nil && key == c.s.Release.FeeAuthorizationKeyHash {
			return errors.New("Token Riot recipient conflicts with private fee authority")
		}
	}
	return nil
}
