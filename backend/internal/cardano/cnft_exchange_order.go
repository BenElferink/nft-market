package cardano

import (
	"errors"
	"github.com/benelferink/nft-market/backend/internal/store"
	"math/big"
	"sort"
)

// CNFTExchangeCounter binds the complete original counter to the selected
// Activity burn, original owner rewards and exact continuing counter value.
type CNFTExchangeCounter struct {
	Source            MarketOrderSource    `json:"source"`
	Count             string               `json:"count"`
	ActivityUnit      string               `json:"activityUnit"`
	RewardUnit        string               `json:"rewardUnit"`
	RewardRate        string               `json:"rewardRate"`
	BurnQuantity      string               `json:"burnQuantity"`
	NextCount         string               `json:"nextCount"`
	ContinuationValue MarketOrderValue     `json:"continuationValue"`
	Rewards           []MarketOrderPayment `json:"rewards"`
}

// CNFTExchangeEscrowManifest partitions original escrow funds independently of
// counter-funded rewards. Reward assets never masquerade as escrow proceeds.
func CNFTExchangeEscrowManifest(u UTxO, prepared bool, activityUnit string) (MarketOrderManifest, error) {
	if u.ReferenceScript != nil {
		return MarketOrderManifest{}, errors.New("CNFT Activity requires its original V1 source without a reference script")
	}
	raw, err := AuthenticateCNFTSource(u, "cnft-v3-exchanger", "mainnet")
	if err != nil {
		return MarketOrderManifest{}, err
	}
	d, err := ParseCNFTExchangerDatum(raw)
	if err != nil || d.Kind != "escrow" {
		return MarketOrderManifest{}, errors.New("CNFT Activity source is not an escrow")
	}
	owner, err := FromKeys(d.Owner, "", "mainnet")
	if err != nil {
		return MarketOrderManifest{}, err
	}
	m := MarketOrderManifest{Network: "mainnet", Profile: "cnft-v3-exchanger", MakerAuthority: d.Owner, RefundAddress: owner, Offered: []Asset{}, Obligations: []MarketOrderObligation{}}
	if prepared {
		v, err := CNFTSourceValue(u)
		if err != nil {
			return m, err
		}
		q := cnftQuantity(v, activityUnit)
		if q.Sign() <= 0 {
			return m, errors.New("CNFT Activity source lacks the selected counter policy")
		}
		residual, err := cnftSubtract(v, cnftOne(activityUnit, q))
		if err != nil {
			return m, err
		}
		m.SourceAllocations = []MarketOrderSourceAllocation{{Role: MarketOrderMaker, Address: owner, Value: cnftAuctionWireValue(residual)}, {Role: MarketOrderBurn, Value: cnftAuctionWireValue(cnftOne(activityUnit, q))}}
	}
	return NewMarketOrderManifest(u, m)
}

// CNFTExchangeCounterState authenticates the original deployed counter even
// for inventory reads. A selected set adds exact burn/reward/continuation terms.
func CNFTExchangeCounterState(counter UTxO, escrows []UTxO) (*CNFTExchangeCounter, error) {
	if counter.ReferenceScript != nil {
		return nil, errors.New("CNFT Activity counter cannot carry a V1-incompatible reference script")
	}
	raw, err := AuthenticateCNFTSource(counter, "cnft-v3-exchanger", "mainnet")
	if err != nil {
		return nil, err
	}
	d, err := ParseCNFTExchangerDatum(raw)
	if err != nil || d.Kind != "counter" {
		return nil, errors.New("CNFT Activity counter datum differs")
	}
	if d.ActivityName != CNFTActivityName || d.ActivityPolicy != CNFTActivityPolicy && d.ActivityPolicy != CNFTIncompatibleActivityPolicy {
		return nil, errors.New("CNFT Activity counter policy is unauthenticated")
	}
	v, err := CNFTSourceValue(counter)
	if err != nil {
		return nil, err
	}
	if cnftQuantity(v, CNFTCounterUnit).Cmp(big.NewInt(1)) != 0 {
		return nil, errors.New("CNFT Activity counter NFT is absent")
	}
	owner, _ := FromKeys(CNFTExchangerEmergencyKey, "", "mainnet")
	m, err := NewMarketOrderManifest(counter, MarketOrderManifest{Network: "mainnet", Profile: "cnft-v3-exchanger", MakerAuthority: CNFTExchangerEmergencyKey, RefundAddress: owner, Offered: []Asset{}, Obligations: []MarketOrderObligation{}})
	if err != nil {
		return nil, err
	}
	state := &CNFTExchangeCounter{Source: m.Source, Count: d.Count.String(), ActivityUnit: d.ActivityPolicy + d.ActivityName, RewardUnit: CNFTRewardUnit, RewardRate: "1", BurnQuantity: "0", NextCount: d.Count.String(), ContinuationValue: cnftAuctionWireValue(v), Rewards: []MarketOrderPayment{}}
	if len(escrows) == 0 {
		return state, nil
	}
	if len(escrows) > 32 {
		return nil, errors.New("CNFT Activity selection exceeds bounded capacity")
	}
	// The pinned production rate numerator is zero and initial amount is one.
	// Reuse the complete protocol planner to check source uniqueness and balance.
	plan, err := PlanCNFTExchange(counter, escrows, "mainnet", owner)
	if err != nil {
		return nil, err
	}
	burn := new(big.Int).Neg(plan.Mint[0].Quantity)
	state.BurnQuantity = burn.String()
	state.NextCount = new(big.Int).Add(d.Count, burn).String()
	for _, out := range plan.Outputs {
		if out.DatumCBOR != "" {
			state.ContinuationValue = cnftAuctionWireValue(out.Value)
		}
	}
	amounts := map[string]*big.Int{}
	for _, source := range escrows {
		raw, e := AuthenticateCNFTSource(source, "cnft-v3-exchanger", "mainnet")
		if e != nil {
			return nil, e
		}
		ed, e := ParseCNFTExchangerDatum(raw)
		if e != nil || ed.Kind != "escrow" {
			return nil, errors.New("CNFT Activity source changed")
		}
		if amounts[ed.Owner] == nil {
			amounts[ed.Owner] = new(big.Int)
		}
		amounts[ed.Owner].Add(amounts[ed.Owner], source.Quantity(state.ActivityUnit))
	}
	keys := make([]string, 0, len(amounts))
	for key := range amounts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for i, key := range keys {
		address, _ := FromKeys(key, "", "mainnet")
		state.Rewards = append(state.Rewards, MarketOrderPayment{PayoutIndex: uint32(i), Address: address, Value: cnftAuctionWireValue(cnftOne(CNFTRewardUnit, amounts[key]))})
	}
	return state, nil
}

func CNFTExchangeEscrowDocument(u UTxO) (store.Document, error) {
	o, err := DecodeForeignOrder(u, "mainnet")
	if err != nil || o.CNFT == nil || o.CNFT.Exchanger == nil || o.CNFT.Exchanger.Kind != "escrow" {
		return nil, errors.New("CNFT Activity original escrow is incompatible")
	}
	m, err := CNFTExchangeEscrowManifest(u, false, "")
	if err != nil {
		return nil, err
	}
	return store.Document{"id": m.OrderID, "orderId": m.OrderID, "priceScope": "order", "chain": "cardano", "venue": "cnftio", "utxo": u.Ref, "kind": "asset", "policyId": CNFTRewardUnit[:56], "assetName": CNFTRewardUnit[56:], "offeror": m.RefundAddress, "amountLovelace": o.Price.String(), "marketProfile": "cnft-v3-exchanger", "marketAddress": u.Address, "marketOrder": m}, nil
}
