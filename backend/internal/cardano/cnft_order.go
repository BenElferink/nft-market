package cardano

import (
	"errors"
	"github.com/benelferink/nft-market/backend/internal/store"
	"math/big"
	"sort"
	"strings"
)

// CNFTOrder retains original datum authority and raw native consideration.
// A representative asset is presentation metadata. Explicit raw selections and
// complete datum payouts determine the transferred Values.
type CNFTOrder struct {
	ValidFrom, ValidTo                 *big.Int
	Profile, Kind, Owner, Policy, Name string
	Price                              *big.Int
	PriceAssets                        []Asset
	NativePrice                        *NativePrice
	RecoveryOnly                       bool
	Legacy                             *CNFTLegacyDatum
	Direct                             *CNFTDirectDatum
	Escrow                             *CNFTEscrowDatum
	Exchanger                          *CNFTExchangerDatum
	Counter                            *UTxO
	Plan                               *CNFTPlan
	Manifest                           *MarketOrderManifest
	SelectedReceives                   []Asset
}

func cnftSingleNFT(v CNFTValue, excluded string) (string, error) {
	unit := ""
	for u, q := range v {
		if u == "" || u == excluded || !IsNFT(u, q.String()) {
			continue
		}
		if unit != "" {
			return "", errors.New("CNFT NFT target is ambiguous")
		}
		unit = u
	}
	if unit == "" {
		return "", errors.New("CNFT has no explicit single NFT")
	}
	return unit, nil
}
func cnftRepresentative(v CNFTValue, excluded string) (string, error) {
	units := []string{}
	for u, q := range v {
		if u != "" && u != excluded && q.Sign() > 0 {
			units = append(units, u)
		}
	}
	sort.Strings(units)
	for _, u := range units {
		if IsNFT(u, v[u].String()) {
			return u, nil
		}
	}
	if len(units) > 0 {
		return units[0], nil
	}
	return "", errors.New("CNFT has no authenticated asset identifier for recovery presentation")
}
func cnftOrderTarget(o *CNFTOrder, kind, unit string) {
	o.Kind, o.Policy, o.Name = kind, unit[:56], unit[56:]
}
func cnftRecoveryTarget(o *CNFTOrder, v CNFTValue, kind, excluded string) error {
	unit, e := cnftRepresentative(v, excluded)
	if e != nil {
		return e
	}
	cnftOrderTarget(o, kind, unit)
	o.RecoveryOnly = true
	o.Price.SetInt64(0)
	return nil
}
func cnftOrderPriceAssets(o *CNFTOrder, v CNFTValue) {
	_, o.PriceAssets = CNFTValueAssets(v)
	if len(o.PriceAssets) == 0 {
		o.PriceAssets = nil
	}
	if len(o.PriceAssets) == 1 && o.Price.Sign() == 0 {
		a := o.PriceAssets[0]
		o.NativePrice = &NativePrice{PolicyID: a.Unit[:56], Name: a.Unit[56:], Quantity: a.Quantity}
	}
}
func DecodeCNFTOrder(u UTxO, profile, network string) (*CNFTOrder, error) {
	raw, e := AuthenticateCNFTSource(u, profile, network)
	if e != nil {
		return nil, e
	}
	v, e := CNFTSourceValue(u)
	if e != nil {
		return nil, e
	}
	o := &CNFTOrder{Profile: profile, Price: new(big.Int)}
	switch profile {
	case "cnft-v1", "cnft-v2":
		d, e := ParseCNFTLegacyDatum(raw, profile)
		if e != nil {
			return nil, e
		}
		o.Legacy, o.Owner = d, d.Owner
		o.Price.Set(d.Price)
		unit, e := cnftRepresentative(v, "")
		if e != nil {
			return nil, e
		}
		cnftOrderTarget(o, "ask", unit)
	case "cnft-v3-direct":
		d, e := ParseCNFTDirectDatum(raw)
		if e != nil {
			return nil, e
		}
		o.Direct, o.Owner = d, d.Owner
		requested, e := cnftSum(d.Payouts)
		if e != nil {
			if e = cnftRecoveryTarget(o, v, "ask", d.BoostPolicy+d.BoostName); e != nil {
				return nil, e
			}
			break
		}
		boost := d.BoostPolicy + d.BoostName
		unit, sourceNFT := cnftSingleNFT(v, boost)
		compatible := d.ActivityPolicy == CNFTActivityPolicy && d.ActivityName == CNFTActivityName
		if sourceNFT == nil {
			cnftOrderTarget(o, "ask", unit)
			o.Price = cnftQuantity(requested, "")
			cnftOrderPriceAssets(o, requested)
			if !cnftPositive(requested) || !compatible {
				o.RecoveryOnly = true
				o.Price.SetInt64(0)
			}
		} else if first, _ := cnftRepresentative(v, boost); first != "" && (IsNFT(first, cnftQuantity(v, first).String()) || len(requested) == 1 && cnftQuantity(requested, "").Sign() > 0) {
			cnftOrderTarget(o, "ask", first)
			o.Price = cnftQuantity(requested, "")
			cnftOrderPriceAssets(o, requested)
			if !cnftPositive(requested) || !compatible {
				o.RecoveryOnly = true
				o.Price.SetInt64(0)
			}
		} else {
			unit, e = cnftRepresentative(requested, "")
			if e != nil {
				if e = cnftRecoveryTarget(o, requested, "asset", ""); e != nil {
					return nil, e
				}
				break
			}
			if cnftQuantity(v, unit).Sign() != 0 {
				first, err := cnftRepresentative(v, boost)
				if err != nil {
					return nil, err
				}
				cnftOrderTarget(o, "ask", first)
				o.Price = cnftQuantity(requested, "")
				cnftOrderPriceAssets(o, requested)
				if !compatible {
					o.RecoveryOnly = true
					o.Price.SetInt64(0)
				}
				break
			}
			ownerTarget := false
			for _, p := range d.Payouts {
				if p.Key == d.Owner && cnftQuantity(p.Value, unit).Sign() > 0 {
					ownerTarget = true
				}
			}
			if !ownerTarget {
				return nil, errors.New("CNFT offer representative requested asset recipient differs from maker")
			}
			cnftOrderTarget(o, "asset", unit)
			o.Price.Sub(cnftQuantity(v, ""), cnftQuantity(requested, ""))
			priceValue := cnftClone(v)
			delete(priceValue, boost)
			cnftOrderPriceAssets(o, priceValue)
			if o.Price.Sign() < 0 || o.Price.Sign() == 0 && len(o.PriceAssets) == 0 || !compatible {
				o.RecoveryOnly = true
				o.Price.SetInt64(0)
			}
		}
	case "cnft-v3-escrow":
		d, e := ParseCNFTEscrowDatum(raw)
		if e != nil {
			return nil, e
		}
		o.Escrow, o.Owner = d, d.Owner
		f, ok := legacyFields(d.Data, 0, 4)
		if !ok {
			return nil, errors.New("CNFT Escrow is not an existing auction bid")
		}
		bid := legacyNumber(f[0], false)
		requested, e := ParseCNFTValue(f[1])
		if bid == nil || e != nil {
			return nil, errors.New("CNFT bid datum is malformed")
		}
		o.Price.Set(bid)
		unit, e := cnftSingleNFT(requested, "")
		if e != nil {
			if e = cnftRecoveryTarget(o, requested, "asset", ""); e != nil {
				return nil, e
			}
		} else {
			cnftOrderTarget(o, "asset", unit)
		}
	case "cnft-v3-exchanger":
		d, e := ParseCNFTExchangerDatum(raw)
		if e != nil {
			return nil, e
		}
		o.Exchanger = d
		if d.Kind != "escrow" {
			return nil, errors.New("CNFT Exchanger counter requires its operator configuration action")
		}
		o.Owner = d.Owner
		cnftOrderTarget(o, "asset", CNFTRewardUnit)
		o.Price = cnftQuantity(v, "")
	default:
		return nil, errors.New("unsupported CNFT profile")
	}
	if o.Exchanger != nil {
		m, err := CNFTExchangeEscrowManifest(u, false, "")
		if err != nil {
			return nil, err
		}
		o.Manifest = &m
	}
	if o.Legacy != nil || o.Direct != nil {
		m, err := CNFTValueManifest(u, o, nil, "")
		if err == nil {
			o.Manifest = &m
		}
	}
	return o, nil
}
func ParseForeignCNFT(u UTxO, profile, network string) (*ForeignOrder, error) {
	o, e := DecodeCNFTOrder(u, profile, network)
	if e != nil {
		return nil, e
	}
	owner, e := FromKeys(o.Owner, "", network)
	if e != nil {
		return nil, e
	}
	return &ForeignOrder{RecoveryOnly: o.RecoveryOnly, CNFT: o, Legacy: &LegacyMarketDatum{Profile: profile, Owner: o.Owner}, Owner: o.Owner, Seller: owner, Kind: o.Kind, Policy: o.Policy, Name: o.Name, Price: new(big.Int).Set(o.Price), Deposit: u.Quantity("lovelace")}, nil
}
func CNFTProfile(profile string) bool {
	return strings.HasPrefix(profile, "cnft-") && CNFTHashes[profile] != ""
}

// Projection fields are independent from ADA market floor/volume accounting.
func CNFTListingFields(order *ForeignOrder) store.Document {
	out := store.Document{}
	if order.CNFT == nil {
		return out
	}
	if close := CNFTCloseStateForOrder(order.CNFT); close != nil {
		out["cnftClose"] = close
	}
	if order.RecoveryOnly {
		out["recoveryOnly"] = true
	}
	if order.CNFT.Manifest != nil {
		out["marketOrder"] = order.CNFT.Manifest
		out["orderId"] = order.CNFT.Manifest.OrderID
		out["priceScope"] = "order"
		out["id"] = order.CNFT.Manifest.OrderID
	}
	if len(order.CNFT.PriceAssets) > 0 {
		out["priceAssets"] = order.CNFT.PriceAssets
	}
	if order.CNFT.NativePrice != nil {
		out["nativePrice"] = order.CNFT.NativePrice
	}
	return out
}

// CNFTListingDocument projects an authenticated order without converting token
// quantities into ADA prices or market statistics.
func CNFTListingDocument(u UTxO, order *ForeignOrder) store.Document {
	if order == nil || order.CNFT == nil || order.Kind != "ask" {
		return nil
	}
	unit := order.Policy + order.Name
	listing := store.Document{"id": "cnftio:" + u.Ref.String(), "venue": "cnftio", "chain": "cardano", "utxo": u.Ref, "asset": store.Document{"policyId": order.Policy, "assetName": order.Name, "unit": unit, "quantity": u.Quantity(unit).String()}, "name": DisplayName(order.Name, unit[len(unit)-16:]), "image": "", "priceLovelace": order.Price.String(), "seller": order.Seller, "collectionPolicyId": order.Policy, "marketOwnerKey": order.Owner, "marketProfile": order.Profile.ID, "marketAddress": u.Address, "marketTerms": order.Terms()}
	for key, value := range CNFTListingFields(order) {
		listing[key] = value
	}
	return listing
}
func CNFTOfferFields(order *ForeignOrder) store.Document {
	out := store.Document{}
	if order == nil || order.CNFT == nil {
		return out
	}
	if close := CNFTCloseStateForOrder(order.CNFT); close != nil {
		out["cnftClose"] = close
	}
	if order.RecoveryOnly {
		out["recoveryOnly"] = true
	}
	if order.CNFT.Manifest != nil {
		out["marketOrder"] = order.CNFT.Manifest
		out["orderId"] = order.CNFT.Manifest.OrderID
		out["priceScope"] = "order"
		out["id"] = order.CNFT.Manifest.OrderID
	}
	if len(order.CNFT.PriceAssets) > 0 {
		out["amountAssets"] = order.CNFT.PriceAssets
	}
	return out
}
