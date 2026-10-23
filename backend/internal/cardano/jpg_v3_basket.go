package cardano

import (
	"errors"
	"math/big"
)

// JPGV3Basket is the published c727... PlutusV2 ask ABI. Its ordered
// obligations contain only ADA; the mandatory tagged fee is computed separately.
// All source native units are preserved without inferring NFT classification.
type JPGV3Basket struct {
	Manifest MarketOrderManifest
	Labels   []string
	Fee      *big.Int
	Price    *big.Int
}

func ParseJPGV3Basket(source UTxO, network string) (*JPGV3Basket, error) {
	profile, err := MarketProfileForAddress(source.Address, network)
	if err != nil || network != "mainnet" || profile.ID != "jpg-v3-ask" || source.ReferenceScript != nil || len(source.Assets) == 0 {
		return nil, errors.New("JPG V3 requires its exact existing mainnet ask source")
	}
	raw, err := AuthenticatedDatum(source)
	if err != nil {
		return nil, err
	}
	constructor, fields, ok := Constr(raw)
	if !ok || constructor != 0 || len(fields) != 2 {
		return nil, errors.New("invalid JPG V3 ask datum")
	}
	owner := hexField(fields[1], 28)
	rows, ok := fields[0].([]any)
	if owner == "" || !ok || len(rows) == 0 || len(rows) > 80 {
		return nil, errors.New("invalid JPG V3 owner or payouts")
	}
	refund, err := FromKeys(owner, "", network)
	if err != nil {
		return nil, err
	}
	draft := MarketOrderManifest{Network: network, Profile: profile.ID, MakerAuthority: owner, RefundAddress: refund, Offered: append([]Asset{}, source.Assets...), Obligations: []MarketOrderObligation{}}
	order := &JPGV3Basket{Price: new(big.Int), Labels: []string{}}
	ownerPayout := false
	for index, row := range rows {
		c, f, valid := Constr(row)
		if !valid || c != 0 || len(f) != 2 || !jpgValuePayoutPointerInRange(f[0]) {
			return nil, errors.New("invalid JPG V3 ordered ADA payout")
		}
		address, err := DecodePlutusMarketAddress(f[0], network)
		amount := integer(f[1])
		if err != nil || amount == nil || amount.Sign() <= 0 || !amount.IsUint64() {
			return nil, errors.New("JPG V3 payout is not executable positive ledger ADA")
		}
		label := payoutLabel(address, owner, network)
		if label == "Seller" && !ownerPayout {
			draft.RefundAddress, ownerPayout = address, true
		}
		draft.Obligations = append(draft.Obligations, MarketOrderObligation{PayoutIndex: uint32(index), Address: address, Exact: MarketOrderValue{Lovelace: amount.String()}})
		order.Labels = append(order.Labels, label)
		order.Price.Add(order.Price, amount)
	}
	// Match integer evaluation order in the pinned Aiken program exactly.
	order.Fee = new(big.Int).Mul(new(big.Int).Set(order.Price), big.NewInt(50))
	order.Fee.Quo(order.Fee, big.NewInt(49)).Quo(order.Fee, big.NewInt(50))
	if !order.Fee.IsUint64() {
		return nil, errors.New("JPG V3 tagged fee cannot fit one ledger output")
	}
	order.Price.Add(order.Price, order.Fee)
	order.Manifest, err = NewMarketOrderManifest(source, draft)
	if err != nil {
		return nil, err
	}
	return order, nil
}

func ForeignJPGV3Basket(source UTxO, network string) (*ForeignOrder, error) {
	basket, err := ParseJPGV3Basket(source, network)
	if err != nil {
		return nil, err
	}
	profile, err := MarketProfileForAddress(source.Address, network)
	if err != nil {
		return nil, err
	}
	unit := basket.Manifest.Offered[0].Unit
	order := &ForeignOrder{JPGV3Basket: basket, Profile: profile, Owner: basket.Manifest.MakerAuthority, Seller: basket.Manifest.RefundAddress, Kind: "ask", Policy: unit[:56], Name: unit[56:], Price: new(big.Int).Set(basket.Price), Deposit: source.Quantity("lovelace"), Escrow: source.Quantity("lovelace")}
	order.Payouts = []ForeignPayout{{Address: JPGMarketplaceAddress, Lovelace: new(big.Int).Set(basket.Fee), Label: "Venue fee"}}
	for i, payout := range basket.Manifest.Obligations {
		amount, _ := new(big.Int).SetString(payout.Exact.Lovelace, 10)
		order.Payouts = append(order.Payouts, ForeignPayout{Address: payout.Address, Lovelace: amount, Label: basket.Labels[i]})
	}
	return order, nil
}
