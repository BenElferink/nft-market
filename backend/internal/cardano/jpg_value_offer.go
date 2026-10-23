package cardano

import (
	"errors"
	"math/big"
	"sort"

	"github.com/benelferink/nft-market/backend/internal/store"
)

// JPGValueOffer is an existing ADA-only C0/ExpectedValue order. Its requested
// native quantities belong to its obligations, never to offered source assets
// or an inferred NFT classification.
type JPGValueOffer struct {
	Manifest MarketOrderManifest
	Labels   []string
	// Price preserves complete source escrow; Seller excludes ordered ADA obligations.
	Price  *big.Int
	Seller *big.Int
	Kind   string
	Policy string
	Name   string
}

func ParseJPGValueOffer(source UTxO, network string) (*JPGValueOffer, error) {
	profile, err := MarketProfileForAddress(source.Address, network)
	if err != nil || network != "mainnet" || profile.ID != "jpg-v2-swap" || source.ReferenceScript != nil || len(source.Assets) != 0 {
		return nil, errors.New("JPG offer requires its exact ADA-only mainnet source")
	}
	raw, err := AuthenticatedDatum(source)
	if err != nil {
		return nil, err
	}
	i, fields, ok := Constr(raw)
	if !ok || i != 0 || len(fields) != 2 {
		return nil, errors.New("invalid JPG Value offer datum")
	}
	owner := hexField(fields[0], 28)
	rows, ok := fields[1].([]any)
	if owner == "" || !ok || len(rows) == 0 || len(rows) > 80 {
		return nil, errors.New("invalid JPG Value offer obligations")
	}
	m := MarketOrderManifest{Network: network, Profile: profile.ID, MakerAuthority: owner, Offered: []Asset{}, Obligations: []MarketOrderObligation{}}
	o := &JPGValueOffer{Price: source.Quantity("lovelace"), Seller: new(big.Int)}
	ada := new(big.Int)
	for index, row := range rows {
		c, f, valid := Constr(row)
		if !valid || c != 0 || len(f) != 2 || !jpgValuePayoutPointerInRange(f[0]) {
			return nil, errors.New("invalid JPG offer recipient")
		}
		address, err := DecodePlutusMarketAddress(f[0], network)
		if err != nil {
			return nil, err
		}
		expected, err := decodeJPGExpectedValue(f[1], marketOrderMaxAggregate)
		if err != nil {
			return nil, err
		}
		p := MarketOrderObligation{PayoutIndex: uint32(index), Address: address, Exact: MarketOrderValue{Lovelace: "0", Assets: []Asset{}}}
		label := "Offer recipient"
		if address == JPGMarketplaceAddress {
			label = "Venue fee"
		}
		if key, e := Address(address, network, true); e == nil && key.PaymentKeyHash().String() == owner && m.RefundAddress == "" {
			m.RefundAddress = address
		}
		for policy, value := range expected {
			if value.Wildcard.Sign() > 0 {
				p.Wildcards = append(p.Wildcards, MarketOrderWildcard{PolicyID: policy, Quantity: value.Wildcard.String()})
			}
			for name, quantity := range value.Tokens {
				if policy == "" {
					p.Exact.Lovelace = quantity.String()
					ada.Add(ada, quantity)
				} else {
					p.Exact.Assets = append(p.Exact.Assets, Asset{Unit: policy + name, Quantity: quantity.String()})
				}
			}
		}
		sort.Slice(p.Exact.Assets, func(i, j int) bool { return p.Exact.Assets[i].Unit < p.Exact.Assets[j].Unit })
		sort.Slice(p.Wildcards, func(i, j int) bool { return p.Wildcards[i].PolicyID < p.Wildcards[j].PolicyID })
		if o.Kind == "" {
			if len(p.Exact.Assets) > 0 {
				o.Kind, o.Policy, o.Name = "asset", p.Exact.Assets[0].Unit[:56], p.Exact.Assets[0].Unit[56:]
			} else if len(p.Wildcards) > 0 {
				o.Kind, o.Policy = "collection", p.Wildcards[0].PolicyID
			}
		}
		m.Obligations = append(m.Obligations, p)
		o.Labels = append(o.Labels, label)
	}
	if o.Kind == "" {
		return nil, errors.New("JPG offer has no requested native consideration")
	}
	if m.RefundAddress == "" {
		m.RefundAddress, err = FromKeys(owner, "", network)
		if err != nil {
			return nil, err
		}
	}
	m, err = NewMarketOrderManifest(source, m)
	if err != nil {
		return nil, err
	}
	o.Seller.Sub(source.Quantity("lovelace"), ada)
	if o.Seller.Sign() <= 0 || !o.Seller.IsUint64() {
		return nil, errors.New("JPG offer has no residual ADA seller proceeds")
	}
	o.Manifest = m
	return o, nil
}

func ForeignJPGValueOffer(source UTxO, network string) (*ForeignOrder, error) {
	o, err := ParseJPGValueOffer(source, network)
	if err != nil {
		return nil, err
	}
	p, _ := MarketProfileForAddress(source.Address, network)
	return &ForeignOrder{JPGValueOffer: o, Profile: p, Owner: o.Manifest.MakerAuthority, Seller: o.Manifest.RefundAddress, Kind: o.Kind, Policy: o.Policy, Name: o.Name, Price: new(big.Int).Set(o.Price), Deposit: new(big.Int), Escrow: source.Quantity("lovelace")}, nil
}

func JPGValueOfferTerms(o *JPGValueOffer) store.Document {
	rows := []store.Document{}
	fee := new(big.Int)
	for i, p := range o.Manifest.Obligations {
		row := store.Document{"address": p.Address, "lovelace": p.Exact.Lovelace, "label": o.Labels[i]}
		if len(p.Exact.Assets) > 0 {
			row["assets"] = p.Exact.Assets
		}
		rows = append(rows, row)
		if o.Labels[i] == "Venue fee" {
			fee.Add(fee, mustJPGValueOfferAmount(p.Exact.Lovelace))
		}
	}
	return store.Document{"payouts": rows, "sellerLovelace": o.Seller.String(), "royaltyLovelace": "0", "venueFeeLovelace": fee.String(), "depositLovelace": "0", "escrowLovelace": o.Manifest.Source.Value.Lovelace, "nftDepositLovelace": "0"}
}

func mustJPGValueOfferAmount(s string) *big.Int { n, _ := new(big.Int).SetString(s, 10); return n }

// PlanJPGValueOffer binds the complete original ADA allocations. Physical
// recipient outputs may need splitting and current minimum ADA independently.
func PlanJPGValueOffer(source UTxO, network, action, wallet string, selected []MarketOrderPaymentSelection) (*JPGValueOffer, MarketOrderManifest, []MarketOrderPayment, error) {
	o, err := ParseJPGValueOffer(source, network)
	if err != nil {
		return nil, MarketOrderManifest{}, nil, err
	}
	a, err := Address(wallet, network, true)
	if err != nil {
		return nil, MarketOrderManifest{}, nil, err
	}
	key, m := a.PaymentKeyHash().String(), o.Manifest
	if action == "cancel-offer" {
		if key != m.MakerAuthority || len(selected) != 0 {
			return nil, m, nil, errors.New("JPG offer cancellation requires its owner and no selection")
		}
		m.RefundAddress = wallet
		m.SourceAllocations = []MarketOrderSourceAllocation{{Role: MarketOrderMaker, Address: wallet, Value: MarketOrderValue{Lovelace: source.Lovelace}}}
		return o, m, nil, ValidateMarketOrderManifest(m)
	}
	if action != "accept-offer" || key == m.MakerAuthority {
		return nil, m, nil, errors.New("JPG offer taker must differ from its maker")
	}
	payments, err := ResolveMarketOrderPayments(m, selected)
	if err != nil {
		return nil, m, nil, err
	}
	for _, p := range payments {
		if key, e := Address(p.Address, network, true); len(p.Value.Assets) > 0 && e == nil && key.PaymentKeyHash().String() == a.PaymentKeyHash().String() {
			return nil, m, nil, errors.New("JPG native offer recipient aliases its taker")
		}
		if mustJPGValueOfferAmount(p.Value.Lovelace).Sign() > 0 {
			m.SourceAllocations = append(m.SourceAllocations, MarketOrderSourceAllocation{Role: MarketOrderProtocol, Address: p.Address, Value: MarketOrderValue{Lovelace: p.Value.Lovelace}})
		}
	}
	m.SourceAllocations = append(m.SourceAllocations, MarketOrderSourceAllocation{Role: MarketOrderTaker, Address: wallet, Value: MarketOrderValue{Lovelace: o.Seller.String()}})
	return o, m, payments, ValidateMarketOrderManifest(m)
}
