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
	asset, err := oneMarketNFT(u)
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
	return order, nil
}

func parseForeignTokenRiot(u UTxO, network string) (*ForeignOrder, error) {
	auth, err := AuthenticateTokenRiotOrder(u, network)
	if err != nil {
		return nil, err
	}
	d := auth.Datum
	// Offering identifies another ask by outref. It cannot be represented as an
	// independent wallet-NFT offer without authenticating that paired ask.
	if d.Kind != "ask" {
		return nil, errors.New("Token Riot paired-ask offers remain disabled")
	}
	if err := tokenRiotOrdinaryADA(d.Payment, true); err != nil {
		return nil, err
	}
	asset, err := oneMarketNFT(u)
	if err != nil {
		return nil, err
	}
	seller, err := TokenRiotPayToAddress(d.Owner, network)
	if err != nil {
		return nil, err
	}
	payouts := []ForeignPayout{{Address: seller, Lovelace: new(big.Int).Set(d.Payment.Amount), Label: "Seller"}}
	for _, r := range d.Royalties {
		address, err := TokenRiotPayToAddress(r.Recipient, network)
		if err != nil {
			return nil, err
		}
		payouts = append(payouts, ForeignPayout{Address: address, Lovelace: new(big.Int).Set(r.Lovelace), Label: "Collection royalties"})
	}
	return &ForeignOrder{TokenRiot: d, Owner: d.Owner.Payment, Seller: seller, Kind: "ask", Policy: asset.Unit[:56], Name: asset.Unit[56:], Price: new(big.Int).Set(d.Payment.Amount), Deposit: u.Quantity("lovelace"), Payouts: payouts}, nil
}
