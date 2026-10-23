package cardano

import (
	"encoding/json"
	"errors"
	"math/big"
	"sort"

	"github.com/benelferink/nft-market/backend/internal/store"
)

type CNFTBoundAuctionBid struct {
	Owner                      string
	Amount, ValidFrom, ValidTo *big.Int
	Wanted                     CNFTValue
}

func cnftAuctionWireValue(v CNFTValue) MarketOrderValue {
	coins, assets := CNFTValueAssets(v)
	return MarketOrderValue{Lovelace: coins.String(), Assets: assets}
}
func CNFTAuctionState(d *CNFTAuctionDatum) *MarketAuctionState {
	s := &MarketAuctionState{DeadlineMS: d.Deadline.String(), BatcherDeadlineMS: d.BatcherDeadline.String(), ReserveLovelace: d.Minimum.String(), EmergencyKeyHash: d.EmergencyKey, AdvertisedValue: cnftAuctionWireValue(d.Value)}
	if d.Highest != nil {
		s.Highest = &MarketAuctionHighest{OwnerKeyHash: d.Highest.Owner, AmountLovelace: d.Highest.Amount.String(), BidTimeMS: d.Highest.Time.String()}
	}
	return s
}

// ParseCNFTBoundAuctionBid validates the original Escrow source and complete raw
// wanted Value. Qualification against a particular auction remains separate.
func ParseCNFTBoundAuctionBid(u UTxO, network string) (*CNFTBoundAuctionBid, error) {
	raw, e := cnftAuctionSource(u, CNFTEscrowHash, network)
	if e != nil {
		return nil, e
	}
	d, e := ParseCNFTEscrowDatum(raw)
	if e != nil || d.UnlockingValidator != CNFTAuctionHash || d.WitnessPolicy != CNFTBidPolicy {
		return nil, errors.New("Escrow is not a bound CNFT auction bid")
	}
	f, ok := legacyFields(d.Data, 0, 4)
	if !ok {
		return nil, errors.New("malformed bound CNFT bid")
	}
	b := &CNFTBoundAuctionBid{Owner: d.Owner, Amount: legacyNumber(f[0], false), ValidFrom: legacyNumber(f[2], true), ValidTo: legacyNumber(f[3], true)}
	b.Wanted, e = ParseCNFTValue(f[1])
	if e != nil || b.Amount == nil || b.ValidFrom == nil || b.ValidTo == nil || b.ValidFrom.Cmp(b.ValidTo) > 0 {
		return nil, errors.New("invalid bound CNFT bid Values")
	}
	v, e := CNFTSourceValue(u)
	witness := CNFTBidPolicy + CNFTEscrowHash
	if e != nil || cnftQuantity(v, "").Cmp(b.Amount) < 0 || cnftQuantity(v, witness).Cmp(big.NewInt(1)) != 0 {
		return nil, errors.New("bound CNFT bid lacks complete escrow or one witness")
	}
	for unit, q := range v {
		if len(unit) >= 56 && unit[:56] == CNFTBidPolicy && unit != witness && q.Sign() > 0 {
			return nil, errors.New("unrelated CNFT witness name")
		}
	}
	return b, nil
}
func CNFTAuctionBidState(b *CNFTBoundAuctionBid) *MarketAuctionBid {
	return &MarketAuctionBid{UnlockingValidatorHash: CNFTAuctionHash, WitnessPolicy: CNFTBidPolicy, ValidFromMS: b.ValidFrom.String(), ValidToMS: b.ValidTo.String(), WantedValue: cnftAuctionWireValue(b.Wanted)}
}
func QualifyCNFTAuctionBid(auction *CNFTAuctionDatum, bid *CNFTBoundAuctionBid) error {
	if auction.Escrow != CNFTEscrowHash || auction.BidPolicy != CNFTBidPolicy || bid.ValidTo.Cmp(auction.Deadline) >= 0 {
		return errors.New("CNFT bid deadline or auction dependencies differ")
	}
	if _, e := cnftSubtract(bid.Wanted, auction.Value); e != nil {
		return errors.New("CNFT bid requests a different complete auction Value")
	}
	return nil
}
func CNFTAuctionManifest(u UTxO, d *CNFTAuctionDatum) (MarketOrderManifest, error) {
	owner, e := FromKeys(d.Seller, "", "mainnet")
	if e != nil {
		return MarketOrderManifest{}, e
	}
	_, offered := CNFTValueAssets(d.Value)
	return NewMarketOrderManifest(u, MarketOrderManifest{Network: "mainnet", Profile: "cnft-v3-auction", MakerAuthority: d.Seller, RefundAddress: owner, Offered: offered, Obligations: []MarketOrderObligation{}})
}
func CNFTAuctionBidManifest(u UTxO, b *CNFTBoundAuctionBid) (MarketOrderManifest, error) {
	owner, e := FromKeys(b.Owner, "", "mainnet")
	if e != nil {
		return MarketOrderManifest{}, e
	}
	return NewMarketOrderManifest(u, MarketOrderManifest{Network: "mainnet", Profile: "cnft-v3-escrow", MakerAuthority: b.Owner, RefundAddress: owner, Offered: []Asset{}, Obligations: []MarketOrderObligation{{PayoutIndex: 0, Address: owner, Exact: cnftAuctionWireValue(b.Wanted)}}})
}

// CNFTAuctionPreparedManifests partitions every original source independently.
// Advertised Boost delivery may be separate active-wallet native funding.
func CNFTAuctionPreparedManifests(p *CNFTAuctionPlan, actorAddress string) (map[Ref]MarketOrderManifest, error) {
	out := map[Ref]MarketOrderManifest{}
	for i, s := range p.Spends {
		var m MarketOrderManifest
		var e error
		if i == 0 {
			m, e = CNFTAuctionManifest(s.Source, p.Auction)
		} else {
			var b *CNFTBoundAuctionBid
			b, e = ParseCNFTBoundAuctionBid(s.Source, "mainnet")
			if e == nil {
				m, e = CNFTAuctionBidManifest(s.Source, b)
			}
		}
		if e != nil {
			return nil, e
		}
		m.Offered = []Asset{}
		m.SourceAllocations = []MarketOrderSourceAllocation{}
		for _, a := range p.Allocations {
			if a.Source != s.Source.Ref {
				continue
			}
			role := MarketOrderAllocationRole(a.Role)
			if role == MarketOrderMaker && a.Address != m.RefundAddress {
				role = MarketOrderProtocol
			}
			m.SourceAllocations = append(m.SourceAllocations, MarketOrderSourceAllocation{Role: role, Address: a.Address, Value: cnftAuctionWireValue(a.Value)})
		}
		sort.SliceStable(m.SourceAllocations, func(i, j int) bool {
			return cnftAllocationKey(m.SourceAllocations[i]) < cnftAllocationKey(m.SourceAllocations[j])
		})
		if i == 0 && p.Action == "close" && p.EconomicPrice.Sign() > 0 {
			_, m.Offered = CNFTValueAssets(p.Auction.Value)
			if len(p.ExternalFunding) > 0 {
				native := cnftClone(p.ExternalFunding)
				delete(native, "")
				if cnftPositive(native) {
					m.WalletFunding = []MarketOrderWalletFunding{{Address: actorAddress, Value: cnftAuctionWireValue(native)}}
				}
			}
		}
		m, e = NewMarketOrderManifest(s.Source, m)
		if e != nil {
			return nil, e
		}
		out[s.Source.Ref] = m
	}
	return out, nil
}
func cnftAllocationKey(a MarketOrderSourceAllocation) string {
	assets := make([][]string, 0, len(a.Value.Assets))
	for _, v := range a.Value.Assets {
		assets = append(assets, []string{v.Unit, v.Quantity})
	}
	raw, _ := json.Marshal([]any{a.Role, a.Address, a.Value.Lovelace, assets})
	return string(raw)
}
func CNFTAuctionDocuments(u UTxO, network string) (store.Document, store.Document, bool, error) {
	profile, e := MarketProfileForAddress(u.Address, network)
	if e != nil {
		return nil, nil, false, nil
	}
	if profile.ID == "cnft-v3-auction" {
		d, e := ParseCNFTAuction(u, network)
		if e != nil {
			return nil, nil, true, e
		}
		v, e := CNFTSourceValue(u)
		if e != nil {
			return nil, nil, true, e
		}
		expected := cnftClone(d.Value)
		if d.Highest != nil {
			cnftAuctionAdd(expected, cnftOne("", d.Highest.Amount))
		}
		if _, e = cnftSubtract(v, expected); e != nil {
			return nil, nil, true, e
		}
		m, e := CNFTAuctionManifest(u, d)
		if e != nil {
			return nil, nil, true, e
		}
		if len(m.Offered) == 0 {
			return nil, nil, true, errors.New("CNFT auction has no advertised native asset")
		}
		unit := m.Offered[0].Unit
		price := d.Minimum
		if d.Highest != nil {
			price = d.Highest.Amount
		}
		listing := store.Document{"id": m.OrderID, "orderId": m.OrderID, "chain": "cardano", "venue": "cnftio", "utxo": u.Ref, "marketProfile": profile.ID, "marketAddress": u.Address, "marketOwnerKey": d.Seller, "seller": m.RefundAddress, "priceLovelace": price.String(), "priceScope": "order", "marketOrder": m, "auction": CNFTAuctionState(d), "collectionPolicyId": unit[:56], "asset": store.Document{"unit": unit, "policyId": unit[:56], "assetName": unit[56:], "quantity": m.Offered[0].Quantity}, "name": DisplayName(unit[56:], unit[len(unit)-16:]), "image": ""}
		return listing, nil, true, nil
	}
	if profile.ID != "cnft-v3-escrow" {
		return nil, nil, false, nil
	}
	b, e := ParseCNFTBoundAuctionBid(u, network)
	if e != nil {
		return nil, nil, false, nil
	}
	m, e := CNFTAuctionBidManifest(u, b)
	if e != nil {
		return nil, nil, true, e
	}
	units := []string{}
	for unit, q := range b.Wanted {
		if unit != "" && q.Sign() > 0 {
			units = append(units, unit)
		}
	}
	sort.Strings(units)
	if len(units) == 0 {
		return nil, nil, true, errors.New("CNFT bid has no native auction target")
	}
	unit := units[0]
	return nil, store.Document{"id": m.OrderID, "orderId": m.OrderID, "chain": "cardano", "venue": "cnftio", "utxo": u.Ref, "marketProfile": profile.ID, "marketAddress": u.Address, "offeror": m.RefundAddress, "amountLovelace": b.Amount.String(), "priceScope": "order", "kind": "asset", "policyId": unit[:56], "assetName": unit[56:], "marketOrder": m, "auctionBid": CNFTAuctionBidState(b)}, true, nil
}
