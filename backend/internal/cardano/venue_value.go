package cardano

import (
	"errors"
	"github.com/benelferink/nft-market/backend/internal/store"
	"math/big"
	"sort"
)

// Raw source quantities never establish NFT classification. Source refunds and
// current output funding are independent of the economic consideration.
type VenueValueOrder struct {
	Manifest                    MarketOrderManifest
	Kind                        string
	JabBuy                      *JabInstantBuyDatum
	JabOffer                    *JabOfferDatum
	Wayup                       *WayupDatum
	Base                        *JabSettlementPlan
	Price, Seller, Royalty, Fee *big.Int
	Payments                    []VenueValueOutput
}
type VenueValueOutput struct {
	Address      string
	Lovelace     *big.Int
	Assets       []Asset
	Datum        any
	Label        string
	Fee, Royalty *big.Int
}
type VenueValuePlan struct {
	Order                   *VenueValueOrder
	Manifest                MarketOrderManifest
	Outputs                 []VenueValueOutput
	Action, Signer          string
	Refund, DeliveryDeposit *big.Int
}

func venueValueObligation(m *MarketOrderManifest, out VenueValueOutput) {
	if out.Lovelace.Sign() == 0 && len(out.Assets) == 0 {
		return
	}
	m.Obligations = append(m.Obligations, MarketOrderObligation{PayoutIndex: uint32(len(m.Obligations)), Address: out.Address, Exact: MarketOrderValue{Lovelace: out.Lovelace.String(), Assets: append([]Asset{}, out.Assets...)}})
}
func venueValueTreasuries(o *VenueValueOrder, b *JabSettlementPlan) error {
	for _, p := range b.Provisions {
		if !JabTreasuryAddressIsValid(p.Address) {
			return errors.New("JOB treasury differs")
		}
		datum, e := Datum(p.DatumCBOR)
		if e != nil {
			return e
		}
		label := "Venue fee"
		if p.RoyaltyLovelace.Sign() > 0 {
			label = "Collection royalties"
			if p.VenueFeeLovelace.Sign() > 0 {
				label = "Venue fee and royalties"
			}
		}
		o.Payments = append(o.Payments, VenueValueOutput{Address: p.Address, Lovelace: new(big.Int).Set(p.Lovelace), Datum: datum, Label: label, Fee: new(big.Int).Set(p.VenueFeeLovelace), Royalty: new(big.Int).Set(p.RoyaltyLovelace)})
	}
	return nil
}
func ParseVenueValueOrder(u UTxO, network string) (*VenueValueOrder, error) {
	p, e := MarketProfileForAddress(u.Address, network)
	if e != nil || network != "mainnet" || u.ReferenceScript != nil || len(u.Assets) == 0 {
		return nil, errors.New("complete Value requires its exact mainnet venue source")
	}
	raw, e := AuthenticatedDatum(u)
	if e != nil {
		return nil, e
	}
	m := MarketOrderManifest{Network: network, Profile: p.ID, Offered: []Asset{}, Obligations: []MarketOrderObligation{}}
	o := &VenueValueOrder{Price: new(big.Int), Seller: new(big.Int), Royalty: new(big.Int), Fee: new(big.Int)}
	switch p.ID {
	case "jab-instant-buy":
		if !JabOrderAddressMatches(u.Address, "buy") {
			return nil, errors.New("JOB deployment differs")
		}
		d, e := ParseJabInstantBuy(raw, network)
		if e != nil {
			return nil, e
		}
		b, e := jabBasePlan(d, network)
		if e != nil {
			return nil, e
		}
		a, e := JabAddressBech32(d.Seller, network)
		if e != nil {
			return nil, e
		}
		o.Kind, o.JabBuy, o.Base = "ask", d, b
		m.MakerAuthority, m.RefundAddress, m.Offered = d.Seller.Payment.Hash, a, append([]Asset{}, u.Assets...)
		o.Seller.Sub(new(big.Int).Sub(new(big.Int).Set(d.Price), b.ProvisionBase), b.RoyaltyLovelace)
		o.Payments = append(o.Payments, VenueValueOutput{Address: a, Lovelace: new(big.Int).Set(o.Seller), Label: "Seller"})
		if e = venueValueTreasuries(o, b); e != nil {
			return nil, e
		}
		o.Royalty.Set(b.RoyaltyLovelace)
		o.Fee.Sub(b.TreasuryLovelace, o.Royalty)
		o.Price.Add(o.Seller, b.TreasuryLovelace)
	case "jab-offer":
		if !JabOrderAddressMatches(u.Address, "offer") {
			return nil, errors.New("JOB deployment differs")
		}
		d, e := ParseJabOffer(raw, network)
		if e != nil {
			return nil, e
		}
		coins, ok := new(big.Int).SetString(u.Lovelace, 10)
		if !ok || coins.Cmp(d.Price) < 0 {
			return nil, errors.New("JOB offer is underfunded")
		}
		b, e := jabBasePlan(&JabInstantBuyDatum{Seller: d.Offeror, ListingMarket: d.ListingMarket, ListingAffiliate: d.ListingAffiliate, Price: d.Price, Royalty: d.Royalty}, network)
		if e != nil {
			return nil, e
		}
		a, e := JabAddressBech32(d.Offeror, network)
		if e != nil {
			return nil, e
		}
		o.Kind, o.JabOffer, o.Base = d.Wanted.Kind, d, b
		o.Price.Set(d.Price)
		o.Seller.Sub(d.Price, b.TreasuryLovelace)
		if o.Seller.Sign() <= 0 {
			return nil, errors.New("JOB fees consume offer price")
		}
		o.Royalty.Set(b.RoyaltyLovelace)
		o.Fee.Sub(b.TreasuryLovelace, o.Royalty)
		m.MakerAuthority, m.RefundAddress = d.Offeror.Payment.Hash, a
		wanted := MarketOrderObligation{Address: a, Exact: MarketOrderValue{Lovelace: "0", Assets: []Asset{}}}
		if d.Wanted.Kind == "asset" {
			wanted.Exact.Assets = []Asset{{Unit: d.Wanted.PolicyID + d.Wanted.AssetName, Quantity: "1"}}
		} else {
			wanted.Wildcards = []MarketOrderWildcard{{PolicyID: d.Wanted.PolicyID, Quantity: "1"}}
		}
		m.Obligations = append(m.Obligations, wanted)
		if e = venueValueTreasuries(o, b); e != nil {
			return nil, e
		}
	case "wayup-ask":
		if !WayupOrderAddressMatches(u.Address, network) {
			return nil, errors.New("Wayup deployment differs")
		}
		d, e := ParseWayupDatum(raw, network)
		if e != nil {
			return nil, e
		}
		fee, e := WayupMarketplaceFee(d)
		if e != nil {
			return nil, e
		}
		tag, e := WayupPayoutTag(u.TxHash, u.Index)
		if e != nil {
			return nil, e
		}
		o.Kind, o.Wayup = "ask", d
		m.MakerAuthority, m.Offered = d.Owner, append([]Asset{}, u.Assets...)
		fallback, err := FromKeys(d.Owner, "", network)
		if err != nil {
			return nil, err
		}
		m.RefundAddress = fallback
		ownerPayout := false
		o.Payments = append(o.Payments, VenueValueOutput{Address: WayupFeeAddress, Lovelace: new(big.Int).Set(fee), Datum: tag, Label: "Venue fee"})
		o.Fee.Set(fee)
		o.Price.Set(fee)
		for _, row := range d.Payouts {
			label := "Collection royalties"
			if _, e := WayupCancellationAuthority(d, row.Address); e == nil {
				label = "Seller"
				if !ownerPayout {
					ownerPayout = true
					m.RefundAddress = row.Address
				}
				o.Seller.Add(o.Seller, row.Lovelace)
			} else {
				o.Royalty.Add(o.Royalty, row.Lovelace)
			}
			o.Price.Add(o.Price, row.Lovelace)
			o.Payments = append(o.Payments, VenueValueOutput{Address: row.Address, Lovelace: new(big.Int).Set(row.Lovelace), Label: label})
		}
		if !o.Price.IsUint64() {
			return nil, errors.New("Wayup price overflow")
		}
	default:
		return nil, errors.New("profile has no complete Value adapter")
	}
	for _, payment := range o.Payments {
		venueValueObligation(&m, payment)
	}
	m, e = NewMarketOrderManifest(u, m)
	if e != nil {
		return nil, e
	}
	o.Manifest = m
	return o, nil
}
func ForeignVenueValueOrder(u UTxO, network string) (*ForeignOrder, error) {
	v, e := ParseVenueValueOrder(u, network)
	if e != nil {
		return nil, e
	}
	p, _ := MarketProfileForAddress(u.Address, network)
	o := &ForeignOrder{VenueValue: v, Profile: p, Owner: v.Manifest.MakerAuthority, Seller: v.Manifest.RefundAddress, Kind: v.Kind, Price: new(big.Int).Set(v.Price), Deposit: u.Quantity("lovelace"), Escrow: u.Quantity("lovelace"), JabBuy: v.JabBuy, JabOffer: v.JabOffer, Wayup: v.Wayup}
	if v.Kind == "ask" {
		a := v.Manifest.Offered[0]
		o.Policy, o.Name = a.Unit[:56], a.Unit[56:]
	} else {
		o.Policy, o.Name = v.JabOffer.Wanted.PolicyID, v.JabOffer.Wanted.AssetName
		o.Deposit.Sub(o.Deposit, v.Price)
	}
	return o, nil
}
func VenueValueTerms(o *VenueValueOrder) store.Document {
	rows := []store.Document{}
	for _, p := range o.Payments {
		rows = append(rows, store.Document{"address": p.Address, "lovelace": p.Lovelace.String(), "label": p.Label})
	}
	deposit, _ := new(big.Int).SetString(o.Manifest.Source.Value.Lovelace, 10)
	if o.JabOffer != nil {
		deposit.Sub(deposit, o.Price)
	}
	return store.Document{"payouts": rows, "sellerLovelace": o.Seller.String(), "royaltyLovelace": o.Royalty.String(), "venueFeeLovelace": o.Fee.String(), "depositLovelace": deposit.String(), "escrowLovelace": o.Manifest.Source.Value.Lovelace, "nftDepositLovelace": "0"}
}
func PlanVenueValue(u UTxO, network, action, wallet, unit string) (*VenueValuePlan, error) {
	o, e := ParseVenueValueOrder(u, network)
	if e != nil {
		return nil, e
	}
	actor, e := Address(wallet, network, true)
	if e != nil {
		return nil, e
	}
	key := actor.PaymentKeyHash().String()
	m := o.Manifest
	p := &VenueValuePlan{Order: o, Manifest: m, Action: action, Signer: key, Refund: new(big.Int), DeliveryDeposit: new(big.Int)}
	coins := u.Quantity("lovelace")
	add := func(a string, c *big.Int, assets []Asset, d any, l string) {
		p.Outputs = append(p.Outputs, VenueValueOutput{Address: a, Lovelace: new(big.Int).Set(c), Assets: append([]Asset{}, assets...), Datum: d, Label: l})
	}
	if action == "unlist" || action == "cancel-offer" {
		allowed := key == m.MakerAuthority
		if o.Wayup != nil {
			_, e = WayupCancellationAuthority(o.Wayup, wallet)
			allowed = e == nil
		}
		if !allowed || action == "unlist" && o.Kind != "ask" || action == "cancel-offer" && o.Kind == "ask" {
			return nil, errors.New("connected wallet cannot cancel source")
		}
		p.Signer = m.MakerAuthority
		p.Manifest.RefundAddress = wallet
		p.Manifest.Offered = []Asset{}
		p.Manifest.SourceAllocations = []MarketOrderSourceAllocation{{Role: MarketOrderMaker, Address: wallet, Value: MarketOrderValue{Lovelace: u.Lovelace, Assets: VenueValueAssets(u.Assets)}}}
		add(wallet, coins, VenueValueAssets(u.Assets), nil, "Returned to you")
		p.Refund.Set(coins)
	} else if action == "buy" && o.Kind == "ask" {
		if key == m.MakerAuthority {
			return nil, errors.New("owner cannot buy source")
		}
		if o.Wayup != nil {
			if _, e := WayupCancellationAuthority(o.Wayup, wallet); e == nil {
				return nil, errors.New("Wayup owner cannot buy source")
			}
		}
		for _, out := range o.Payments {
			n := new(big.Int).Set(out.Lovelace)
			if o.JabBuy != nil && out.Label == "Seller" {
				n.Add(n, coins)
			}
			add(out.Address, n, nil, out.Datum, out.Label)
		}
		if o.Wayup != nil {
			add(m.RefundAddress, coins, nil, nil, "Source escrow returned to owner")
		}
		add(wallet, big.NewInt(2000000), m.Offered, nil, "Assets delivered to you")
		p.DeliveryDeposit.SetInt64(2000000)
		p.Refund.Set(coins)
		p.Manifest.SourceAllocations = []MarketOrderSourceAllocation{{Role: MarketOrderTaker, Address: wallet, Value: MarketOrderValue{Lovelace: "0", Assets: append([]Asset{}, m.Offered...)}}, {Role: MarketOrderMaker, Address: m.RefundAddress, Value: MarketOrderValue{Lovelace: u.Lovelace}}}
	} else if action == "accept-offer" && o.JabOffer != nil {
		d := o.JabOffer
		if key == m.MakerAuthority || !Unit.MatchString(unit) || unit[:56] != d.Wanted.PolicyID || d.Wanted.Kind == "asset" && unit[56:] != d.Wanted.AssetName {
			return nil, errors.New("wallet actor or selected target differs")
		}
		add(wallet, o.Seller, nil, nil, "Seller")
		alloc := []MarketOrderSourceAllocation{{Role: MarketOrderTaker, Address: wallet, Value: MarketOrderValue{Lovelace: o.Seller.String()}}}
		for _, out := range o.Payments {
			add(out.Address, out.Lovelace, nil, out.Datum, out.Label)
			alloc = append(alloc, MarketOrderSourceAllocation{Role: MarketOrderProtocol, Address: out.Address, Value: MarketOrderValue{Lovelace: out.Lovelace.String()}})
		}
		residual := new(big.Int).Sub(coins, o.Price)
		add(m.RefundAddress, residual, []Asset{{Unit: unit, Quantity: "1"}}, nil, "ADA with the offeror's NFT")
		add(m.RefundAddress, new(big.Int), VenueValueAssets(u.Assets), nil, "Native escrow returned to maker")
		alloc = append(alloc, MarketOrderSourceAllocation{Role: MarketOrderMaker, Address: m.RefundAddress, Value: MarketOrderValue{Lovelace: residual.String(), Assets: VenueValueAssets(u.Assets)}})
		p.Manifest.SourceAllocations = alloc
		p.Refund.Set(residual)
	} else {
		return nil, errors.New("action differs from complete source kind")
	}
	for _, out := range p.Outputs {
		if out.Lovelace.Sign() < 0 || !out.Lovelace.IsUint64() {
			return nil, errors.New("venue output coin overflow")
		}
	}
	if e = ValidateMarketOrderManifest(p.Manifest); e != nil {
		return nil, e
	}
	return p, nil
}
func VenueValueAssets(a []Asset) []Asset {
	out := append([]Asset{}, a...)
	sort.Slice(out, func(i, j int) bool { return out[i].Unit < out[j].Unit })
	return out
}
