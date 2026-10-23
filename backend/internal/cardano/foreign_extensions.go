package cardano

import (
	"errors"
	"math/big"
)

func parseForeignWayup(u UTxO, network string) (*ForeignOrder, error) {
	if !WayupOrderAddressMatches(u.Address, network) {
		return nil, errors.New("Wayup output belongs to another deployment")
	}
	raw, err := AuthenticatedDatum(u)
	if err != nil {
		return nil, err
	}
	datum, err := ParseWayupDatum(raw, network)
	if err != nil {
		return nil, err
	}
	plan, err := WayupPlanBuy(datum, u.Quantity("lovelace"), u.Assets, network)
	if err != nil {
		return nil, err
	}
	return &ForeignOrder{Wayup: datum, Owner: datum.Owner, Seller: plan.SellerAddress, Kind: "ask", Policy: plan.PolicyID, Name: plan.AssetName, Price: plan.Price, Deposit: u.Quantity("lovelace"), Payouts: plan.Payouts}, nil
}

// Recovery-only profiles retain strict versioned datum decoding. Recognizing
// an ask or existing offer here does not enable its buy/accept capability.
func parseForeignLegacy(u UTxO, network string) (*ForeignOrder, error) {
	datum, err := DecodeLegacyMarket(u, network)
	if err != nil {
		return nil, err
	}
	owner, err := FromKeys(datum.Owner, "", network)
	if err != nil {
		return nil, err
	}
	order := &ForeignOrder{Legacy: datum, Owner: datum.Owner, Seller: owner, Deposit: u.Quantity("lovelace"), Price: new(big.Int)}
	if datum.Profile == "jpg-legacy-offers" {
		order, err = ParseLegacyJPGOrder(u, network)
		if err != nil {
			return nil, err
		}
		order.Legacy = datum
		return order, nil
	}
	if len(u.Assets) == 0 {
		return nil, errors.New("this legacy recovery requires a single NFT ask")
	}
	var asset Asset
	if datum.Sale != nil {
		_, assets, e := legacyInputValue(u)
		if e != nil {
			return nil, e
		}
		unit := datum.Sale.Policy + datum.Sale.Name
		if !legacyNamedNFTPresent(assets, unit) {
			return nil, errors.New("legacy named NFT is absent from complete source")
		}
		asset = Asset{Unit: unit, Quantity: "1"}
	} else {
		asset, err = oneMarketNFT(u)
	}
	if err != nil {
		return nil, err
	}
	order.Kind, order.Policy, order.Name = "ask", asset.Unit[:56], asset.Unit[56:]
	if datum.Sale != nil {
		if datum.Sale.Policy+datum.Sale.Name != asset.Unit {
			return nil, errors.New("legacy ask asset differs from its datum")
		}
		order.Price.Set(datum.Sale.Price)
	} else {
		// CNFT/Flipr recovery ABIs carry a price, but the action is owner recovery.
		// Decode it independently in the pure protocol module before projection.
		price, err := LegacyMarketAskPrice(u, network)
		if err != nil {
			return nil, err
		}
		order.Price.Set(price)
	}
	if order.Price.Sign() <= 0 {
		return nil, errors.New("legacy ask price is unavailable")
	}
	if datum.Sale != nil && len(u.Assets) > 1 {
		plan, e := PlanLegacyBuy(datum, u)
		if e != nil {
			order.RecoveryOnly = true
			order.Price.SetInt64(0)
			plan = nil
		}
		manifest, e := LegacyNamedNFTManifest(u, datum, plan)
		if e != nil {
			return nil, e
		}
		order.LegacyNamedValue = &manifest
		if plan != nil {
			order.Price.Set(plan.Price)
		}
	}
	return order, nil
}

func parseForeignTokenRiot(u UTxO, network string) (*ForeignOrder, error) {
	return ParseForeignTokenRiot(u, network)
}
