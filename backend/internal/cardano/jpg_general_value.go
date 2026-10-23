package cardano

import (
	"errors"
	"math/big"
	"sort"

	"github.com/benelferink/nft-market/backend/internal/store"
)

// JPGGeneralValue retains the complete source basket and ordered ExpectedValue
// obligations. It makes no NFT classification from a source quantity of one.
type JPGGeneralValue struct {
	Manifest    MarketOrderManifest
	Labels      []string
	Price       *big.Int
	PriceAssets []Asset
}

func ParseJPGGeneralValue(source UTxO, network string) (*JPGGeneralValue, error) {
	profile, err := MarketProfileForAddress(source.Address, network)
	if err != nil || network != "mainnet" || profile.ID != "jpg-v2-swap" || source.ReferenceScript != nil || len(source.Assets) == 0 {
		return nil, errors.New("JPG source requires its exact existing mainnet Value order")
	}
	raw, err := AuthenticatedDatum(source)
	if err != nil {
		return nil, err
	}
	i, fields, ok := Constr(raw)
	if !ok || i != 0 || len(fields) != 2 {
		return nil, errors.New("invalid JPG Value datum")
	}
	owner := hexField(fields[0], 28)
	rows, ok := fields[1].([]any)
	if owner == "" || !ok || len(rows) == 0 || len(rows) > 80 {
		return nil, errors.New("invalid JPG Value obligations")
	}
	draft := MarketOrderManifest{Network: network, Profile: profile.ID, MakerAuthority: owner, Offered: append([]Asset{}, source.Assets...), Obligations: []MarketOrderObligation{}}
	order := &JPGGeneralValue{Price: new(big.Int), PriceAssets: []Asset{}}
	prices := map[string]*big.Int{}
	for index, row := range rows {
		constructor, f, valid := Constr(row)
		if !valid || constructor != 0 || len(f) != 2 {
			return nil, errors.New("invalid JPG recipient obligation")
		}
		if !jpgValuePayoutPointerInRange(f[0]) {
			return nil, errors.New("JPG payout pointer exceeds current ledger bounds")
		}
		address, err := DecodePlutusMarketAddress(f[0], network)
		if err != nil {
			return nil, err
		}
		expected, err := decodeJPGExpectedValue(f[1], new(big.Int).Mul(new(big.Int).SetUint64(^uint64(0)), big.NewInt(256)))
		if err != nil {
			return nil, err
		}
		payout := MarketOrderObligation{PayoutIndex: uint32(index), Address: address, Exact: MarketOrderValue{Lovelace: "0", Assets: []Asset{}}}
		label := "Recipient payout"
		if key, err := Address(address, network, true); err == nil && key.PaymentKeyHash().String() == owner {
			label = "Seller"
			if draft.RefundAddress == "" {
				draft.RefundAddress = address
			}
		} else if address == JPGMarketplaceAddress {
			label = "Venue fee"
		}
		for policy, value := range expected {
			if value.Wildcard.Sign() > 0 {
				payout.Wildcards = append(payout.Wildcards, MarketOrderWildcard{PolicyID: policy, Quantity: value.Wildcard.String()})
			}
			for name, quantity := range value.Tokens {
				if policy == "" {
					payout.Exact.Lovelace = quantity.String()
					order.Price.Add(order.Price, quantity)
					continue
				}
				unit := policy + name
				payout.Exact.Assets = append(payout.Exact.Assets, Asset{Unit: unit, Quantity: quantity.String()})
				if prices[unit] == nil {
					prices[unit] = new(big.Int)
				}
				prices[unit].Add(prices[unit], quantity)
			}
		}
		draft.Obligations = append(draft.Obligations, payout)
		order.Labels = append(order.Labels, label)
	}
	if draft.RefundAddress == "" {
		draft.RefundAddress, err = FromKeys(owner, "", network)
		if err != nil {
			return nil, err
		}
	}
	manifest, err := NewMarketOrderManifest(source, draft)
	if err != nil {
		return nil, err
	}
	order.Manifest = manifest
	for unit, quantity := range prices {
		order.PriceAssets = append(order.PriceAssets, Asset{Unit: unit, Quantity: quantity.String()})
	}
	sort.Slice(order.PriceAssets, func(i, j int) bool { return order.PriceAssets[i].Unit < order.PriceAssets[j].Unit })
	return order, nil
}

func ForeignJPGGeneralValue(source UTxO, network string) (*ForeignOrder, error) {
	value, err := ParseJPGGeneralValue(source, network)
	if err != nil {
		return nil, err
	}
	p, err := MarketProfileForAddress(source.Address, network)
	if err != nil {
		return nil, err
	}
	unit := value.Manifest.Offered[0].Unit
	return &ForeignOrder{JPGGeneralValue: value, Profile: p, Owner: value.Manifest.MakerAuthority, Seller: value.Manifest.RefundAddress, Kind: "ask", Policy: unit[:56], Name: unit[56:], Price: new(big.Int).Set(value.Price), Deposit: source.Quantity("lovelace"), Escrow: source.Quantity("lovelace")}, nil
}

func JPGGeneralValueTerms(order *JPGGeneralValue) store.Document {
	payouts := []store.Document{}
	seller, fee := new(big.Int), new(big.Int)
	for i, p := range order.Manifest.Obligations {
		row := store.Document{"address": p.Address, "lovelace": p.Exact.Lovelace, "label": order.Labels[i]}
		if len(p.Exact.Assets) > 0 {
			row["assets"] = p.Exact.Assets
		}
		payouts = append(payouts, row)
		amount, _ := new(big.Int).SetString(p.Exact.Lovelace, 10)
		if order.Labels[i] == "Seller" {
			seller.Add(seller, amount)
		}
		if order.Labels[i] == "Venue fee" {
			fee.Add(fee, amount)
		}
	}
	return store.Document{"payouts": payouts, "sellerLovelace": seller.String(), "royaltyLovelace": "0", "venueFeeLovelace": fee.String(), "depositLovelace": order.Manifest.Source.Value.Lovelace, "escrowLovelace": order.Manifest.Source.Value.Lovelace, "nftDepositLovelace": "0"}
}
