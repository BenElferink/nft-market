package cardano

import (
	"errors"
	"math/big"
	"strings"

	"github.com/benelferink/nft-market/backend/registry"
)

// A DirectSale source has no ask/offer or NFT advertisement bit. The initial
// manifest exposes every selectable non-Boost native source unit and its fixed
// positive payout obligations. The prepared manifest binds the actual selection.
func CNFTValueManifest(u UTxO, o *CNFTOrder, p *CNFTPlan, actorAddress string, authorizationKeys ...string) (MarketOrderManifest, error) {
	if o == nil || o.Legacy == nil && o.Direct == nil {
		return MarketOrderManifest{}, errors.New("CNFT source has no selectable Value order")
	}
	source, e := CNFTSourceValue(u)
	if e != nil {
		return MarketOrderManifest{}, e
	}
	owner, e := FromKeys(o.Owner, "", "mainnet")
	if e != nil {
		return MarketOrderManifest{}, e
	}
	potential := cnftClone(source)
	delete(potential, "")
	if o.Direct != nil {
		delete(potential, o.Direct.BoostPolicy+o.Direct.BoostName)
	}
	for unit := range potential {
		if cnftReceiptUnit(unit, authorizationKeys...) {
			delete(potential, unit)
		}
	}
	_, offered := CNFTValueAssets(potential)
	m := MarketOrderManifest{Network: "mainnet", Profile: o.Profile, MakerAuthority: o.Owner, RefundAddress: owner, Offered: offered, Obligations: []MarketOrderObligation{}}
	add := func(key string, v CNFTValue) {
		if !cnftPositive(v) {
			return
		}
		address, _ := FromKeys(key, "", "mainnet")
		m.Obligations = append(m.Obligations, MarketOrderObligation{PayoutIndex: uint32(len(m.Obligations)), Address: address, Exact: cnftAuctionWireValue(v)})
	}
	if o.RecoveryOnly {
		m.Offered = []Asset{}
	} else if o.Direct != nil {
		for _, row := range o.Direct.Payouts {
			add(row.Key, row.Value)
		}
	} else {
		d := o.Legacy
		fee := new(big.Int).Quo(d.Price, big.NewInt(40))
		if fee.Cmp(big.NewInt(1000000)) < 0 {
			fee.SetInt64(1000000)
		}
		royalty := new(big.Int).Quo(new(big.Int).Mul(new(big.Int).Sub(d.Price, fee), d.RoyaltyPerMille), big.NewInt(1000))
		if royalty.Sign() > 0 && royalty.Cmp(big.NewInt(1000000)) < 0 {
			royalty.SetInt64(1000000)
		}
		seller := new(big.Int).Sub(new(big.Int).Sub(d.Price, fee), royalty)
		if seller.Sign() <= 0 {
			return MarketOrderManifest{}, errors.New("CNFT original price cannot fund its fixed positive consideration")
		}
		add(d.Owner, cnftOne("", seller))
		add(CNFTFeeKey, cnftOne("", fee))
		if royalty.Sign() > 0 {
			add(d.RoyaltyKey, cnftOne("", royalty))
		}
	}
	if p != nil {
		m.Offered = []Asset{}
		m.SourceAllocations = []MarketOrderSourceAllocation{}
		cancel := p.Action == "cancel" || p.Action == "close" || p.Action == "emergency-close"
		if cancel {
			m.RefundAddress = actorAddress
		}
		for _, row := range p.SourceTransfers {
			if !cnftPositive(row.Value) {
				continue
			}
			address, e := FromKeys(row.Key, "", "mainnet")
			if e != nil {
				return m, e
			}
			role := MarketOrderProtocol
			if cancel {
				role = MarketOrderMaker
				address = actorAddress
			} else if strings.Contains(row.Label, "delivered to taker") {
				role = MarketOrderTaker
				_, assets := CNFTValueAssets(row.Value)
				m.Offered = append(m.Offered, assets...)
			} else if row.Key == o.Owner && !strings.Contains(row.Label, "fixed offer payout") && !strings.Contains(row.Label, "boost") {
				role = MarketOrderMaker
			}
			m.SourceAllocations = append(m.SourceAllocations, MarketOrderSourceAllocation{Role: role, Address: address, Value: cnftAuctionWireValue(row.Value)})
		}
	}
	return NewMarketOrderManifest(u, m)
}

func cnftReceiptUnit(unit string, keys ...string) bool {
	if len(unit) < 56 {
		return false
	}
	for _, key := range append(registry.FeeAuthorizationKeys("mainnet"), keys...) {
		policy, e := LegacyFeeReceiptPolicy(key)
		if e == nil && policy == unit[:56] {
			return true
		}
	}
	return false
}

// Active authorization keys are decoder policy, never a caller-selected target.
func QualifyCNFTValueOrder(u UTxO, o *CNFTOrder, keys ...string) error {
	if o == nil || o.Legacy == nil && o.Direct == nil {
		return nil
	}
	m, e := CNFTValueManifest(u, o, nil, "", keys...)
	if e != nil {
		o.RecoveryOnly = true
		o.Price.SetInt64(0)
		o.PriceAssets = nil
		o.NativePrice = nil
		m, e = CNFTValueManifest(u, o, nil, "", keys...)
		if e != nil {
			return e
		}
	}
	o.Manifest = &m
	if o.Kind == "ask" && cnftReceiptUnit(o.Policy+o.Name, keys...) && len(m.Offered) > 0 {
		cnftOrderTarget(o, "ask", m.Offered[0].Unit)
	}
	return nil
}
