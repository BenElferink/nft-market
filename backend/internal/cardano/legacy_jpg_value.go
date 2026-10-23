package cardano

import (
	"errors"
	"math/big"
	"sort"

	"github.com/benelferink/nft-market/backend/internal/store"
)

// LegacyJPGValueOrder describes the authenticated a55f Value ABI. Admission
// and execution retain its original V1 singleton signer/datum-input rules.
// The exact original source revision is unavailable; original-bytecode tests
// establish these supported forms independently of the later V2 program.
type LegacyJPGValueOrder struct {
	Manifest                      MarketOrderManifest
	Labels                        []string
	Kind, Policy, Name            string
	Price, RequestedADA, Residual *big.Int
	PriceAssets                   []Asset
}

func ParseLegacyJPGValueOrder(source UTxO, network string) (*LegacyJPGValueOrder, error) {
	profile, err := MarketProfileForAddress(source.Address, network)
	if err != nil || network != "mainnet" || profile.ID != "jpg-legacy-offers" || profile.Language != "PlutusV1" || source.DatumType != "hash" || source.ReferenceScript != nil {
		return nil, errors.New("legacy JPG Value requires its exact original a55f hash-datum source")
	}
	raw, err := AuthenticatedDatum(source)
	if err != nil {
		return nil, err
	}
	c, f, ok := Constr(raw)
	if !ok || c != 0 || len(f) != 2 {
		return nil, errors.New("invalid original legacy JPG Value datum")
	}
	owner := hexField(f[0], 28)
	rows, ok := f[1].([]any)
	if owner == "" || !ok || len(rows) == 0 || len(rows) > 80 {
		return nil, errors.New("legacy JPG Value requires bounded positive payout rows")
	}
	refund, err := FromKeys(owner, "", network)
	if err != nil {
		return nil, err
	}
	draft := MarketOrderManifest{Network: network, Profile: profile.ID, MakerAuthority: owner, RefundAddress: refund, Offered: append([]Asset{}, source.Assets...), Obligations: []MarketOrderObligation{}}
	order := &LegacyJPGValueOrder{Price: new(big.Int), RequestedADA: new(big.Int), Residual: new(big.Int), PriceAssets: []Asset{}, Labels: []string{}}
	prices := map[string]*big.Int{}
	ownerPayout := false
	targetFound := false
	for index, row := range rows {
		ctor, payout, valid := Constr(row)
		if !valid || ctor != 0 || len(payout) != 2 || !jpgValuePayoutPointerInRange(payout[0]) {
			return nil, errors.New("invalid legacy JPG ordered payout")
		}
		address, err := DecodePlutusMarketAddress(payout[0], network)
		if err != nil {
			return nil, err
		}
		expected, err := decodeJPGExpectedValue(payout[1], new(big.Int).Mul(new(big.Int).SetUint64(^uint64(0)), big.NewInt(256)))
		if err != nil {
			return nil, err
		}
		obligation := MarketOrderObligation{PayoutIndex: uint32(index), Address: address, Exact: MarketOrderValue{Lovelace: "0", Assets: []Asset{}}}
		label := "Collection royalties"
		if key, err := Address(address, network, true); err == nil {
			if key.PaymentKeyHash().String() == LegacyJPGMarketplaceKey {
				label = "Venue fee"
			} else if key.PaymentKeyHash().String() == owner {
				label = "Seller"
				if !ownerPayout {
					draft.RefundAddress = address
					ownerPayout = true
				}
			}
		}
		policies := []string{}
		for policy := range expected {
			policies = append(policies, policy)
		}
		sort.Strings(policies)
		for _, policy := range policies {
			value := expected[policy]
			if value.Wildcard.Sign() > 0 {
				obligation.Wildcards = append(obligation.Wildcards, MarketOrderWildcard{PolicyID: policy, Quantity: value.Wildcard.String()})
				if !targetFound {
					order.Kind, order.Policy = "collection", policy
					targetFound = true
				}
			}
			names := []string{}
			for name := range value.Tokens {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				quantity := value.Tokens[name]
				if policy == "" {
					obligation.Exact.Lovelace = quantity.String()
					order.RequestedADA.Add(order.RequestedADA, quantity)
					continue
				}
				unit := policy + name
				obligation.Exact.Assets = append(obligation.Exact.Assets, Asset{Unit: unit, Quantity: quantity.String()})
				if prices[unit] == nil {
					prices[unit] = new(big.Int)
				}
				prices[unit].Add(prices[unit], quantity)
				if !targetFound {
					order.Kind, order.Policy, order.Name = "asset", policy, name
					targetFound = true
				}
			}
		}
		if len(source.Assets) == 0 && (len(obligation.Exact.Assets) > 0 || len(obligation.Wildcards) > 0) {
			label = "Offer recipient"
		}
		draft.Obligations = append(draft.Obligations, obligation)
		order.Labels = append(order.Labels, label)
	}
	order.Manifest, err = NewMarketOrderManifest(source, draft)
	if err != nil {
		return nil, err
	}
	if len(source.Assets) > 0 {
		order.Kind = "ask"
		unit := order.Manifest.Offered[0].Unit
		order.Policy, order.Name = unit[:56], unit[56:]
		order.Price.Set(order.RequestedADA)
	} else {
		if !targetFound {
			return nil, errors.New("legacy JPG ADA offer has no native targets")
		}
		order.Price.Set(source.Quantity("lovelace"))
		order.Residual.Sub(order.Price, order.RequestedADA)
		if order.Residual.Sign() <= 0 {
			return nil, errors.New("legacy JPG offer has no positive ADA proceeds")
		}
	}
	for unit, q := range prices {
		order.PriceAssets = append(order.PriceAssets, Asset{Unit: unit, Quantity: q.String()})
	}
	sort.Slice(order.PriceAssets, func(i, j int) bool { return order.PriceAssets[i].Unit < order.PriceAssets[j].Unit })
	return order, nil
}
func ForeignLegacyJPGValue(source UTxO, network string) (*ForeignOrder, error) {
	value, err := ParseLegacyJPGValueOrder(source, network)
	if err != nil {
		return nil, err
	}
	profile, err := MarketProfileForAddress(source.Address, network)
	if err != nil {
		return nil, err
	}
	order := &ForeignOrder{LegacyJPGValue: value, Legacy: &LegacyMarketDatum{Profile: profile.ID, Owner: value.Manifest.MakerAuthority}, Profile: profile, Owner: value.Manifest.MakerAuthority, Seller: value.Manifest.RefundAddress, Kind: value.Kind, Policy: value.Policy, Name: value.Name, Price: new(big.Int).Set(value.Price), Escrow: source.Quantity("lovelace"), Deposit: source.Quantity("lovelace")}
	for i, row := range value.Manifest.Obligations {
		q, _ := new(big.Int).SetString(row.Exact.Lovelace, 10)
		order.Payouts = append(order.Payouts, ForeignPayout{Address: row.Address, Lovelace: q, Label: value.Labels[i]})
	}
	return order, nil
}
func LegacyJPGValueTerms(order *LegacyJPGValueOrder) store.Document {
	payouts := []store.Document{}
	seller, royalty, fee := new(big.Int), new(big.Int), new(big.Int)
	for i, p := range order.Manifest.Obligations {
		row := store.Document{"address": p.Address, "lovelace": p.Exact.Lovelace, "label": order.Labels[i]}
		if len(p.Exact.Assets) > 0 {
			row["assets"] = p.Exact.Assets
		}
		payouts = append(payouts, row)
		q, _ := new(big.Int).SetString(p.Exact.Lovelace, 10)
		switch order.Labels[i] {
		case "Seller":
			seller.Add(seller, q)
		case "Collection royalties":
			royalty.Add(royalty, q)
		case "Venue fee":
			fee.Add(fee, q)
		}
	}
	if order.Kind != "ask" {
		seller.Set(order.Residual)
	}
	return store.Document{"payouts": payouts, "sellerLovelace": seller.String(), "royaltyLovelace": royalty.String(), "venueFeeLovelace": fee.String(), "depositLovelace": order.Manifest.Source.Value.Lovelace, "escrowLovelace": order.Manifest.Source.Value.Lovelace, "nftDepositLovelace": "0"}
}
