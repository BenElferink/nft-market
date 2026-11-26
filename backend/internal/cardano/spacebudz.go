package cardano

import (
	"encoding/hex"
	"errors"
	"math/big"
	"regexp"

	"github.com/benelferink/nft-market/backend/internal/store"
)

// SpaceBudz.io V1 marketplace (Berry-Pool/spacebudz src/cardano/market). The
// venue is indexing-only: listings, bids and proven sales are recorded, while
// every trading action stays closed in the reviewed profile catalog (#338).
const (
	SpaceBudzPolicy        = "d5e6bf0500378d4f0da4e8dde6becec7621cd8cbf5cbb9b87013d4cc"
	SpaceBudzLaunchHash    = "aba3c2914116298a146af57d8156b1583f183fc05c0aa48ee95bec71"
	SpaceBudzV1Hash        = "0449932f9da0258d220c39f803ceb8e2c45fdc605e8dd42f35558b58"
	SpaceBudzLaunchAddress = "addr1wx468s53gytznzs5dt6hmq2kk9vr7xplcpwq4fywa9d7cug7fd0ed"
	SpaceBudzV1Address     = "addr1wyzynye0nksztrfzpsulsq7whr3vgh7uvp0gm4p0x42ckkqqq6kxq"
	// Fee recipients and parameters compiled into both instances' ContractInfo.
	SpaceBudzOwner1Key = "826d9fafe1b3acf15bd250de69c04e3fc92c4493785939e069932e89"
	SpaceBudzOwner2Key = "88269f8b051a739300fe743a7b315026f4614ce1216a4bb45d7fd0f5"
	// TradeAction constructors.
	SpaceBudzBuy       = 0
	SpaceBudzSell      = 1
	SpaceBudzBidHigher = 2
	SpaceBudzCancel    = 3
)

var spaceBudzMinPrice = big.NewInt(70000000)
var spaceBudzSplitFloor = big.NewInt(400000000)
var spaceBudzBudID = regexp.MustCompile(`^[0-9]{1,4}$`)

// SpaceBudzProfile maps each exact script deployment to its own bid-token policy.
type SpaceBudzProfile struct {
	ID, Hash, Address, BidPolicy string
}

var spaceBudzProfiles = []SpaceBudzProfile{
	{ID: "spacebudz-v1-launch", Hash: SpaceBudzLaunchHash, Address: SpaceBudzLaunchAddress, BidPolicy: "6bec713b08a2d7c64baa3596d200b41b560850919d72e634944f2d52"},
	{ID: "spacebudz-v1", Hash: SpaceBudzV1Hash, Address: SpaceBudzV1Address, BidPolicy: "800df05a0cc6b6f0d28aaa1812135bd9eebfbf5e8e80fd47da9989eb"},
}

// SpaceBudzProfileForAddress authenticates the complete script credential via
// the reviewed catalog; an address prefix or venue label never selects one.
func SpaceBudzProfileForAddress(address, network string) (SpaceBudzProfile, bool) {
	profile, err := MarketProfileForAddress(address, network)
	if err != nil || profile.Venue != "spacebudz" {
		return SpaceBudzProfile{}, false
	}
	for _, p := range spaceBudzProfiles {
		if p.ID == profile.ID && p.Hash == profile.PaymentHash {
			return p, true
		}
	}
	return SpaceBudzProfile{}, false
}

// SpaceBudzDatum is TradeDatum: StartBid | Bid TradeDetails | Offer TradeDetails.
type SpaceBudzDatum struct {
	Kind      string // "start-bid", "bid" or "offer"
	Owner     string // TradeDetails.tradeOwner payment key hash
	BudID     string // ASCII decimal id, e.g. "1599"
	Requested *big.Int
}

func ParseSpaceBudzDatum(raw any) (*SpaceBudzDatum, error) {
	v, err := Datum(raw)
	if err != nil {
		return nil, err
	}
	branch, fields, ok := Constr(v)
	if !ok {
		return nil, errors.New("SpaceBudz datum is not a constructor")
	}
	if branch == 0 {
		if len(fields) != 0 {
			return nil, errors.New("SpaceBudz StartBid has fields")
		}
		return &SpaceBudzDatum{Kind: "start-bid"}, nil
	}
	if branch > 2 || len(fields) != 1 {
		return nil, errors.New("unsupported SpaceBudz datum")
	}
	index, details, ok := Constr(fields[0])
	if !ok || index != 0 || len(details) != 3 {
		return nil, errors.New("unsupported SpaceBudz trade details")
	}
	owner := hexField(details[0], 28)
	id, idOK := details[1].([]byte)
	amount := integer(details[2])
	if owner == "" || !idOK || !spaceBudzBudID.Match(id) || amount == nil || amount.Sign() <= 0 {
		return nil, errors.New("invalid SpaceBudz trade details")
	}
	d := &SpaceBudzDatum{Kind: "offer", Owner: owner, BudID: string(id), Requested: amount}
	if branch == 1 {
		d.Kind = "bid"
		if amount.Cmp(big.NewInt(1)) != 0 {
			return nil, errors.New("SpaceBudz bid datum must request exactly 1")
		}
	} else if amount.Cmp(spaceBudzMinPrice) < 0 {
		return nil, errors.New("SpaceBudz offer is below the contract minimum")
	}
	return d, nil
}

// SpaceBudzUnit is the traded SpaceBud asset for an id.
func SpaceBudzUnit(budID string) string {
	return SpaceBudzPolicy + hex.EncodeToString([]byte("SpaceBud"+budID))
}

// SpaceBudzBidUnit is the bid-state token the contract requires for that id.
func (p SpaceBudzProfile) SpaceBudzBidUnit(budID string) string {
	return p.BidPolicy + hex.EncodeToString([]byte("SpaceBudBid"+budID))
}

// SpaceBudzSplit mirrors the validator's correctSplit: the minimum ADA each
// recipient must receive for a trade of `amount` (lovelacePercentage am p =
// am*10 div p). Owner2 is zero below the 400 ADA threshold.
func SpaceBudzSplit(amount *big.Int) (seller, owner1, owner2 *big.Int) {
	pct := func(p int64) *big.Int {
		return new(big.Int).Div(new(big.Int).Mul(amount, big.NewInt(10)), big.NewInt(p))
	}
	if amount.Cmp(spaceBudzSplitFloor) >= 0 {
		a1, a2, a3 := pct(625), pct(2500), pct(2500)
		seller = new(big.Int).Sub(amount, a1)
		seller.Sub(seller, a2).Sub(seller, a3)
		return seller, a1, a2
	}
	a1 := pct(416)
	return new(big.Int).Sub(amount, a1), a1, new(big.Int)
}

// SpaceBudzMarketDocuments decodes one output at an authenticated SpaceBudz
// script. Offer becomes a listing, Bid an asset offer for that SpaceBud, and
// StartBid (an idle bid-token holder) is not an order. Identity comes only
// from the hash-authenticated datum; label-406 owner addresses are ignored.
func SpaceBudzMarketDocuments(u UTxO, network string) (store.Document, store.Document, error) {
	profile, ok := SpaceBudzProfileForAddress(u.Address, network)
	if !ok {
		return nil, nil, errors.New("unrecognized SpaceBudz deployment")
	}
	raw, err := AuthenticatedDatum(u)
	if err != nil {
		return nil, nil, err
	}
	d, err := ParseSpaceBudzDatum(raw)
	if err != nil {
		return nil, nil, err
	}
	if d.Kind == "start-bid" {
		return nil, nil, nil
	}
	party, err := FromKeys(d.Owner, "", network)
	if err != nil {
		return nil, nil, err
	}
	unit := SpaceBudzUnit(d.BudID)
	name := unit[56:]
	if d.Kind == "offer" {
		if u.Quantity(unit).Cmp(big.NewInt(1)) != 0 {
			return nil, nil, errors.New("SpaceBudz offer does not hold its SpaceBud")
		}
		listing := store.Document{"id": "spacebudz:" + u.Ref.String(), "venue": "spacebudz", "chain": "cardano", "utxo": u.Ref, "asset": store.Document{"policyId": SpaceBudzPolicy, "assetName": name, "unit": unit, "quantity": "1"}, "name": DisplayName(name, unit[len(unit)-16:]), "image": "", "priceLovelace": d.Requested.String(), "seller": party, "collectionPolicyId": SpaceBudzPolicy, "marketOwnerKey": d.Owner, "marketProfile": profile.ID, "marketAddress": u.Address}
		return listing, nil, nil
	}
	locked, ok := new(big.Int).SetString(u.Lovelace, 10)
	if !ok || !Decimal.MatchString(u.Lovelace) || locked.Cmp(spaceBudzMinPrice) < 0 || u.Quantity(profile.SpaceBudzBidUnit(d.BudID)).Sign() <= 0 {
		return nil, nil, errors.New("SpaceBudz bid does not hold its bid token and minimum")
	}
	offer := store.Document{"id": "spacebudz-offer:" + u.Ref.String(), "venue": "spacebudz", "chain": "cardano", "utxo": u.Ref, "kind": "asset", "policyId": SpaceBudzPolicy, "assetName": name, "amountLovelace": locked.String(), "offeror": party, "marketProfile": profile.ID, "marketAddress": u.Address}
	return nil, offer, nil
}
