package cardano

import (
	"errors"
	"github.com/benelferink/nft-market/backend/internal/store"
	"math/big"
)

// ParseJabLegacyOrder retains the strict purchase form when usable, otherwise
// exposes only the authenticated owner's full-value recovery. A nonstandard
// price or bundle never becomes an inferred trade target or sale amount.
func ParseJabLegacyOrder(u UTxO, network string) (*ForeignOrder, error) {
	profile, err := MarketProfileForAddress(u.Address, network)
	if err != nil || profile.ID != "jab-legacy" || profile.PaymentHash != JabLegacyHash || profile.Language != "PlutusV1" {
		return nil, errors.New("JOB legacy requires its exact mainnet V1 profile")
	}
	raw, err := jabLegacyAuthenticatedSource(u, network)
	if err != nil {
		return nil, err
	}
	owner, err := ParseJabLegacyRecoveryDatum(raw, network)
	if err != nil {
		return nil, err
	}
	coins, actual, err := legacyInputValue(u)
	if err != nil {
		return nil, err
	}
	seller, err := FromKeys(owner.Owner, "", network)
	if err != nil {
		return nil, err
	}
	order := &ForeignOrder{Profile: profile, Legacy: owner, Owner: owner.Owner, Seller: seller, Kind: "ask", Price: new(big.Int), Deposit: new(big.Int).Set(coins), Escrow: new(big.Int).Set(coins), Payouts: []ForeignPayout{}, RecoveryOnly: true}
	if plan, buyErr := PlanJabLegacyPurchase(u, network); buyErr == nil {
		order.Legacy, order.Seller, order.Price, order.Payouts, order.RecoveryOnly = &plan.Order.LegacyMarketDatum, plan.Order.SellerAddress, new(big.Int).Set(plan.Price), plan.Payouts, false
		order.Policy, order.Name = plan.Order.Sale.Policy, plan.Order.Sale.Name
		if len(plan.IncidentalAssets) > 0 {
			manifest, err := JabLegacySourceManifest(u, plan)
			if err != nil {
				return nil, err
			}
			order.LegacyNamedValue = &manifest
		}
		return order, nil
	}
	// This identity is presentation metadata for recovery only. Cancellation
	// returns every actual unit; it does not rely on the datum's asset class.
	var picked *Asset
	for i := range actual {
		a := &actual[i]
		if picked == nil || IsNFT(a.Unit, a.Quantity) && !IsNFT(picked.Unit, picked.Quantity) || IsNFT(a.Unit, a.Quantity) == IsNFT(picked.Unit, picked.Quantity) && a.Unit < picked.Unit {
			picked = a
		}
	}
	if picked == nil {
		return nil, errors.New("JOB legacy recovery needs an actual native asset for listing presentation")
	}
	order.Policy, order.Name = picked.Unit[:56], picked.Unit[56:]
	return order, nil
}

// JabLegacyOrderTerms describes the actual combined full-address outputs while
// retaining separate economic roles. Treasury/royalty aliases are summed in
// one output and never discounted through validator double satisfaction.
func JabLegacyOrderTerms(o *ForeignOrder) store.Document {
	if o == nil || o.Profile.ID != "jab-legacy" || o.Legacy == nil || o.Deposit == nil || o.Escrow == nil || o.Price == nil {
		return nil
	}
	payouts := []store.Document{}
	seller, fee, royalty := new(big.Int), new(big.Int), new(big.Int)
	for _, p := range o.Payouts {
		payouts = append(payouts, store.Document{"address": p.Address, "lovelace": p.Lovelace.String(), "label": p.Label})
		if p.Label == "Seller" {
			seller.Add(seller, p.Lovelace)
		}
	}
	if !o.RecoveryOnly && o.Price.Sign() > 0 {
		seller.Sub(seller, o.Escrow)
		if o.Seller != JabLegacyTreasuryAddress() {
			fee = jabLegacyThreshold(new(big.Int).Quo(new(big.Int).Mul(o.Price, big.NewInt(200)), big.NewInt(10000)))
		}
		royalty.Sub(new(big.Int).Sub(o.Price, seller), fee)
	}
	return store.Document{"payouts": payouts, "sellerLovelace": seller.String(), "royaltyLovelace": royalty.String(), "venueFeeLovelace": fee.String(), "depositLovelace": o.Deposit.String(), "escrowLovelace": o.Escrow.String(), "nftDepositLovelace": "0"}
}
