package cardano

import (
	"encoding/hex"
	"errors"
	"math/big"
	"sort"
	"strings"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/plutigo/data"
	"golang.org/x/crypto/blake2b"
)

// Published by Canonical at b3be3865cfb5fa4175c06bbae74575896de9023f.
const CNFTAuctionHash = "46940c5c982734e46592c785fe3a2aa56c15327625f11dfa62ef8fc1"

type CNFTAuctionBid struct {
	Owner        string
	Amount, Time *big.Int
}
type CNFTAuctionPercent struct {
	Key      string
	PerMille *big.Int
}
type CNFTAuctionDatum struct {
	Seller, Escrow, BidPolicy, ActivityPolicy, ActivityName, EmergencyKey, BoostPolicy, BoostName, BoostKey string
	Deadline, BatcherDeadline, Minimum                                                                      *big.Int
	Value                                                                                                   CNFTValue
	Percentages                                                                                             []CNFTAuctionPercent
	Highest                                                                                                 *CNFTAuctionBid
	raw                                                                                                     *data.Constr
}
type CNFTAuctionSpend struct {
	Source   UTxO
	Redeemer any
}
type CNFTAuctionAllocation struct {
	Source        Ref
	Role, Address string
	Value         CNFTValue
}
type CNFTAuctionPlan struct {
	*CNFTPlan
	Auction       *CNFTAuctionDatum
	Spends        []CNFTAuctionSpend
	Allocations   []CNFTAuctionAllocation
	Winner        *CNFTAuctionBid
	EconomicPrice *big.Int
}

func cnftAuctionSource(u UTxO, hash, network string) (any, error) {
	if network != "mainnet" || u.DatumType != "hash" || u.ReferenceScript != nil || !Hash.MatchString(u.TxHash) || u.TxHash != strings.ToLower(u.TxHash) || u.Index > 65535 {
		return nil, errors.New("CNFT auction requires an exact mainnet original hash-datum source")
	}
	a, e := Address(u.Address, network, false)
	if e != nil {
		return nil, e
	}
	p, ok := a.PayloadPayload().(common.AddressPayloadScriptHash)
	if !ok || p.Hash.String() != hash {
		return nil, errors.New("CNFT auction source deployment differs")
	}
	return AuthenticatedDatum(u)
}

// Percent ties follow original Plutus-map order. Reconstructing an unordered Go
// map would assign different rounded payouts to equally weighted recipients.
func ParseCNFTAuction(u UTxO, network string) (*CNFTAuctionDatum, error) {
	raw, e := cnftAuctionSource(u, CNFTAuctionHash, network)
	if e != nil {
		return nil, e
	}
	f, ok := legacyFields(raw, 0, 15)
	if !ok {
		return nil, errors.New("malformed CNFT Auction datum")
	}
	d := &CNFTAuctionDatum{Seller: hexField(f[0], 28), Deadline: legacyNumber(f[1], true), BatcherDeadline: legacyNumber(f[2], true), Minimum: legacyNumber(f[3], true), Escrow: hexField(f[6], 28), BidPolicy: hexField(f[8], 28), ActivityPolicy: hexField(f[10], 28), BoostPolicy: hexField(f[13], 28), BoostKey: hexField(f[14], 28)}
	d.ActivityName, ok = legacyName(f[9])
	if !ok {
		return nil, errors.New("invalid CNFT auction Activity name")
	}
	d.BoostName, ok = legacyName(f[12])
	if !ok {
		return nil, errors.New("invalid CNFT auction Boost name")
	}
	if d.Seller == "" || d.Deadline == nil || d.BatcherDeadline == nil || d.Minimum == nil || d.Escrow == "" || d.BidPolicy == "" || d.BoostPolicy == "" || d.BoostKey == "" {
		return nil, errors.New("CNFT auction datum authorities or bounds differ")
	}
	d.Value, e = ParseCNFTValue(f[7])
	if e != nil || !cnftPositive(d.Value) {
		return nil, errors.New("CNFT auction advertised Value is absent or invalid")
	}
	if high, yes := legacyFields(f[5], 0, 1); yes {
		b, yes := legacyFields(high[0], 0, 3)
		if !yes {
			return nil, errors.New("malformed CNFT high bid")
		}
		d.Highest = &CNFTAuctionBid{Owner: hexField(b[0], 28), Amount: legacyNumber(b[1], false), Time: legacyNumber(b[2], true)}
		if d.Highest.Owner == "" || d.Highest.Amount == nil || d.Highest.Time == nil {
			return nil, errors.New("invalid CNFT high bid")
		}
	} else if _, yes := legacyFields(f[5], 1, 0); !yes {
		return nil, errors.New("malformed CNFT high bid option")
	}
	if emergency, yes := legacyFields(f[11], 0, 1); yes {
		d.EmergencyKey = hexField(emergency[0], 28)
		if d.EmergencyKey == "" {
			return nil, errors.New("invalid CNFT emergency authority")
		}
	} else if _, yes := legacyFields(f[11], 1, 0); !yes {
		return nil, errors.New("malformed CNFT emergency authority option")
	}
	encoded, ok := u.Datum.(string)
	if !ok {
		return nil, errors.New("CNFT auction requires original datum bytes")
	}
	tree, e := data.Decode(cnftBytes(encoded))
	if e != nil {
		return nil, e
	}
	d.raw, ok = tree.(*data.Constr)
	if !ok || len(d.raw.Fields) != 15 {
		return nil, errors.New("CNFT auction raw constructor differs")
	}
	percents, ok := d.raw.Fields[4].(*data.Map)
	if !ok || len(percents.Pairs) > 32 {
		return nil, errors.New("CNFT auction requires bounded payout percentages")
	}
	seen := map[string]bool{}
	for _, pair := range percents.Pairs {
		k, kok := pair[0].(*data.ByteString)
		q, qok := pair[1].(*data.Integer)
		if !kok || len(k.Inner) != 28 || !qok || q.Inner.Sign() < 0 || q.Inner.Cmp(big.NewInt(1000)) > 0 {
			return nil, errors.New("CNFT auction payout percentage is invalid")
		}
		key := hex.EncodeToString(k.Inner)
		if seen[key] {
			return nil, errors.New("duplicate CNFT auction payout recipient")
		}
		seen[key] = true
		d.Percentages = append(d.Percentages, CNFTAuctionPercent{key, new(big.Int).Set(q.Inner)})
	}
	return d, nil
}

func cnftAuctionDatumWithBid(d *CNFTAuctionDatum, b *CNFTAuctionBid) any {
	fields := append([]data.PlutusData(nil), d.raw.Fields...)
	fields[5] = data.NewConstr(0, data.NewConstr(0, data.NewByteString(cnftBytes(b.Owner)), data.NewInteger(b.Amount), data.NewInteger(b.Time)))
	return data.NewConstr(0, fields...)
}
func cnftAuctionHashedOutput(address string, datum any, v CNFTValue, label string) (CNFTOutput, error) {
	var raw []byte
	var e error
	if original, ok := datum.(data.PlutusData); ok {
		datum = cnftAuctionOutputData(original)
		raw, e = data.Encode(datum.(data.PlutusData))
	} else {
		raw, e = Encode(datum)
	}
	if e != nil {
		return CNFTOutput{}, e
	}
	hash := blake2b.Sum256(raw)
	return CNFTOutput{Address: address, Datum: datum, DatumCBOR: hex.EncodeToString(raw), DatumHash: hex.EncodeToString(hash[:]), Value: cnftClone(v), Label: label}, nil
}

// Match the browser's explicit CML_DATA encoding while preserving the original
// map entry order, including stable percentage ties in the continuing datum.
func cnftAuctionOutputData(raw data.PlutusData) data.PlutusData {
	switch v := raw.(type) {
	case *data.Constr:
		fields := make([]data.PlutusData, len(v.Fields))
		for i, field := range v.Fields {
			fields[i] = cnftAuctionOutputData(field)
		}
		return data.NewConstrDefIndef(len(fields) > 0, v.Tag.Uint64(), fields...)
	case *data.Map:
		pairs := make([][2]data.PlutusData, len(v.Pairs))
		for i, pair := range v.Pairs {
			pairs[i] = [2]data.PlutusData{cnftAuctionOutputData(pair[0]), cnftAuctionOutputData(pair[1])}
		}
		return data.NewMapDefIndef(len(pairs) > 0, pairs)
	case *data.List:
		items := make([]data.PlutusData, len(v.Items))
		for i, item := range v.Items {
			items[i] = cnftAuctionOutputData(item)
		}
		return data.NewListDefIndef(len(items) > 0, items...)
	default:
		return raw.Clone()
	}
}

func cnftAuctionAdd(total CNFTValue, v CNFTValue) {
	for u, q := range v {
		total[u] = new(big.Int).Add(cnftQuantity(total, u), q)
	}
}
func cnftAuctionPayment(p *CNFTAuctionPlan, key string, v CNFTValue, label string) error {
	if !cnftValueValid(v) {
		return errors.New("CNFT auction payout exceeds ledger quantity bounds")
	}
	if !cnftPositive(v) {
		return nil
	}
	address, e := FromKeys(key, "", "mainnet")
	if e != nil {
		return e
	}
	p.Outputs = append(p.Outputs, CNFTOutput{Address: address, Value: cnftClone(v), Label: label})
	return nil
}
func cnftAuctionAllocate(p *CNFTAuctionPlan, source Ref, role, address string, v CNFTValue) {
	if cnftPositive(v) {
		p.Allocations = append(p.Allocations, CNFTAuctionAllocation{Source: source, Role: role, Address: address, Value: cnftClone(v)})
	}
}
func cnftAuctionFinish(p *CNFTAuctionPlan) (*CNFTAuctionPlan, error) {
	owed, available := CNFTValue{}, cnftClone(p.SourceValue)
	for _, o := range p.Outputs {
		if !cnftValueValid(o.Value) {
			return nil, errors.New("CNFT auction output overflows")
		}
		cnftAuctionAdd(owed, o.Value)
	}
	for _, m := range p.Mint {
		available[m.Policy+m.Name] = new(big.Int).Add(cnftQuantity(available, m.Policy+m.Name), m.Quantity)
	}
	p.ExternalFunding = CNFTValue{}
	for u, q := range owed {
		difference := new(big.Int).Sub(q, cnftQuantity(available, u))
		if difference.Sign() > 0 {
			p.ExternalFunding[u] = difference
		}
	}
	for u, q := range available {
		if q.Sign() < 0 || cnftQuantity(owed, u).Cmp(q) < 0 {
			return nil, errors.New("CNFT auction leaves source Value without a reviewed destination")
		}
	}
	bySource := map[Ref]CNFTValue{}
	for _, a := range p.Allocations {
		if bySource[a.Source] == nil {
			bySource[a.Source] = CNFTValue{}
		}
		cnftAuctionAdd(bySource[a.Source], a.Value)
	}
	for _, s := range p.Spends {
		v, e := CNFTSourceValue(s.Source)
		if e != nil {
			return nil, e
		}
		if !cnftAuctionValuesEqual(v, bySource[s.Source.Ref]) {
			return nil, errors.New("CNFT auction source allocation is incomplete or duplicated")
		}
	}
	return p, nil
}
func cnftAuctionValuesEqual(a, b CNFTValue) bool {
	for _, pair := range [][2]CNFTValue{{a, b}, {b, a}} {
		for u, q := range pair[0] {
			if q.Cmp(cnftQuantity(pair[1], u)) != 0 {
				return false
			}
		}
	}
	return true
}

// Existing auctions are progressed with source-bound collect/close operations.
// Collection preserves the auction; it does not deliver its advertised assets.
func PlanCNFTAuction(u UTxO, bids []UTxO, network, actorAddress, action string, from, to *big.Int) (*CNFTAuctionPlan, error) {
	d, e := ParseCNFTAuction(u, network)
	if e != nil {
		return nil, e
	}
	actor, e := cnftActor(actorAddress)
	if e != nil {
		return nil, e
	}
	source, e := CNFTSourceValue(u)
	if e != nil {
		return nil, e
	}
	if from == nil || to == nil || !from.IsUint64() || !to.IsUint64() || from.Cmp(to) >= 0 {
		return nil, errors.New("CNFT auction requires a bounded authoritative validity interval")
	}
	expected := cnftClone(d.Value)
	if d.Highest != nil {
		expected, e = cnftAdd(expected, cnftOne("", d.Highest.Amount))
		if e != nil {
			return nil, e
		}
	}
	if _, e = cnftSubtract(source, expected); e != nil {
		return nil, errors.New("CNFT auction source lacks advertised Value or held high bid")
	}
	p := &CNFTAuctionPlan{CNFTPlan: cnftBase("cnft-v3-auction", action, d.Seller, actor, source), Auction: d, EconomicPrice: new(big.Int)}
	p.ValidFromMs, p.ValidToMs = new(big.Int).Set(from), new(big.Int).Set(to)
	p.RequiresSingleScriptInput = false
	switch action {
	case "collect-bids":
		p.Redeemer = cnftConstr(0)
	case "close":
		p.Redeemer = cnftConstr(1)
	case "emergency-close":
		p.Redeemer = cnftConstr(2)
	default:
		return nil, errors.New("unknown existing CNFT auction operation")
	}
	p.Spends = []CNFTAuctionSpend{{u, p.Redeemer}}
	if action == "collect-bids" {
		return cnftAuctionCollect(p, u, bids, source)
	}
	if len(bids) != 0 {
		return nil, errors.New("CNFT auction closing cannot include uncollected Escrow sources")
	}
	if action == "close" && from.Cmp(d.BatcherDeadline) <= 0 {
		return nil, errors.New("CNFT auction close requires its batcher deadline to have passed")
	}
	if action == "emergency-close" && (d.EmergencyKey == "" || actor != d.EmergencyKey) {
		return nil, errors.New("CNFT auction emergency close requires its datum authority")
	}
	if action == "emergency-close" || d.Highest == nil {
		refund := cnftClone(source)
		if d.Highest != nil {
			refund, e = cnftSubtract(refund, cnftOne("", d.Highest.Amount))
			if e != nil {
				return nil, e
			}
			if e = cnftAuctionPayment(p, d.Highest.Owner, cnftOne("", d.Highest.Amount), "Held bid returned to bidder"); e != nil {
				return nil, e
			}
			a, _ := FromKeys(d.Highest.Owner, "", network)
			cnftAuctionAllocate(p, u.Ref, "maker", a, cnftOne("", d.Highest.Amount))
		}
		if e = cnftAuctionPayment(p, d.Seller, refund, "Complete auction Value returned to seller"); e != nil {
			return nil, e
		}
		a, _ := FromKeys(d.Seller, "", network)
		cnftAuctionAllocate(p, u.Ref, "maker", a, refund)
		return cnftAuctionFinish(p)
	}
	return cnftAuctionClose(p, u, source)
}

func cnftAuctionCollect(p *CNFTAuctionPlan, u UTxO, bids []UTxO, source CNFTValue) (*CNFTAuctionPlan, error) {
	d := p.Auction
	if d.Escrow != CNFTEscrowHash || d.BidPolicy != CNFTBidPolicy {
		return nil, errors.New("CNFT collection requires its authenticated Escrow and BidMinter deployments")
	}
	if len(bids) < 1 || len(bids) > 16 {
		return nil, errors.New("CNFT collection requires one to sixteen existing Escrow bids")
	}
	sorted := append([]UTxO(nil), bids...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].TxHash == sorted[j].TxHash {
			return sorted[i].Index < sorted[j].Index
		}
		return sorted[i].TxHash < sorted[j].TxHash
	})
	type candidate struct {
		bid    *CNFTAuctionBid
		source UTxO
		value  CNFTValue
	}
	candidates := []candidate{}
	seen := map[Ref]bool{u.Ref: true}
	// Canonical convertInputs' prepends matching inputs: inspect reverse order.
	for i := len(sorted) - 1; i >= 0; i-- {
		b := sorted[i]
		if seen[b.Ref] {
			return nil, errors.New("duplicate CNFT auction/bid source")
		}
		seen[b.Ref] = true
		raw, e := cnftAuctionSource(b, CNFTEscrowHash, "mainnet")
		if e != nil {
			return nil, e
		}
		escrow, e := ParseCNFTEscrowDatum(raw)
		if e != nil || escrow.UnlockingValidator != CNFTAuctionHash || escrow.WitnessPolicy != CNFTBidPolicy {
			return nil, errors.New("Escrow bid is not bound to this authenticated auction protocol")
		}
		f, ok := legacyFields(escrow.Data, 0, 4)
		if !ok {
			return nil, errors.New("malformed CNFT bid data")
		}
		amount, start, end := legacyNumber(f[0], false), legacyNumber(f[2], true), legacyNumber(f[3], true)
		wanted, e := ParseCNFTValue(f[1])
		if e != nil || amount == nil || start == nil || end == nil || start.Cmp(end) > 0 || end.Cmp(d.Deadline) >= 0 {
			return nil, errors.New("CNFT bid amount or original validity is invalid")
		}
		if _, e = cnftSubtract(wanted, d.Value); e != nil {
			return nil, errors.New("CNFT bid is for a different auction Value")
		}
		v, e := CNFTSourceValue(b)
		if e != nil {
			return nil, e
		}
		witness := CNFTBidPolicy + CNFTEscrowHash
		if cnftQuantity(v, witness).Cmp(big.NewInt(1)) != 0 || cnftQuantity(v, "").Cmp(amount) < 0 {
			return nil, errors.New("CNFT bid lacks exactly one authenticated witness or its complete ADA")
		}
		for unit, q := range v {
			if len(unit) >= 56 && unit[:56] == CNFTBidPolicy && unit != witness && q.Sign() > 0 {
				return nil, errors.New("CNFT bid includes unrelated witness names")
			}
		}
		p.Spends = append(p.Spends, CNFTAuctionSpend{b, cnftConstr(1)})
		cnftAuctionAdd(p.SourceValue, v)
		candidates = append(candidates, candidate{&CNFTAuctionBid{escrow.Owner, amount, end}, b, v})
	}
	winner := d.Highest
	for _, c := range candidates {
		b := c.bid
		if winner == nil || b.Amount.Cmp(winner.Amount) > 0 || b.Amount.Cmp(winner.Amount) == 0 && b.Time.Cmp(winner.Time) < 0 {
			winner = b
		}
	}
	threshold := new(big.Int).Set(d.Minimum)
	old := new(big.Int)
	if d.Highest != nil {
		old.Set(d.Highest.Amount)
		threshold.Add(old, big.NewInt(1))
	}
	if winner == nil || winner.Amount.Cmp(threshold) < 0 {
		return nil, errors.New("CNFT collected high bid does not exceed the existing reserve/high bid")
	}
	p.Winner = winner
	continuation, e := cnftAdd(source, cnftOne("", new(big.Int).Sub(winner.Amount, old)))
	if e != nil {
		return nil, e
	}
	out, e := cnftAuctionHashedOutput(u.Address, cnftAuctionDatumWithBid(d, winner), continuation, "Updated auction: highest bid held; assets remain locked")
	if e != nil {
		return nil, e
	}
	p.Outputs = append(p.Outputs, out)
	originalContinue := cnftClone(source)
	if old.Sign() > 0 {
		originalContinue, e = cnftSubtract(source, cnftOne("", old))
		if e != nil {
			return nil, e
		}
		if e = cnftAuctionPayment(p, d.Highest.Owner, cnftOne("", old), "Previous high bid returned"); e != nil {
			return nil, e
		}
		a, _ := FromKeys(d.Highest.Owner, "", "mainnet")
		cnftAuctionAllocate(p, u.Ref, "maker", a, cnftOne("", old))
	}
	cnftAuctionAllocate(p, u.Ref, "continuation", u.Address, originalContinue)
	for _, c := range candidates {
		witness := cnftOne(CNFTBidPolicy+CNFTEscrowHash, big.NewInt(1))
		refund, e := cnftSubtract(c.value, witness)
		if e != nil {
			return nil, e
		}
		cnftAuctionAllocate(p, c.source.Ref, "burn", "", witness)
		if c.bid == winner {
			refund, e = cnftSubtract(refund, cnftOne("", winner.Amount))
			if e != nil {
				return nil, e
			}
			cnftAuctionAllocate(p, c.source.Ref, "continuation", u.Address, cnftOne("", winner.Amount))
		}
		if e = cnftAuctionPayment(p, c.bid.Owner, refund, "Escrow bid and complete residual refund"); e != nil {
			return nil, e
		}
		a, _ := FromKeys(c.bid.Owner, "", "mainnet")
		cnftAuctionAllocate(p, c.source.Ref, "maker", a, refund)
	}
	burn, e := CNFTMintRequirement(CNFTBidPolicy, CNFTEscrowHash, big.NewInt(-int64(len(bids))))
	if e != nil {
		return nil, e
	}
	p.Mint = []CNFTMint{burn}
	return cnftAuctionFinish(p)
}

func cnftAuctionClose(p *CNFTAuctionPlan, u UTxO, source CNFTValue) (*CNFTAuctionPlan, error) {
	d := p.Auction
	if len(d.Percentages) == 0 {
		return nil, errors.New("CNFT winning close requires authenticated payout percentages")
	}
	if d.Highest != nil && d.Highest.Owner == d.Seller {
		return nil, errors.New("CNFT seller/high-bid identity cannot satisfy the two distinct Activity escrows; emergency recovery is required")
	}
	if d.ActivityPolicy != CNFTActivityPolicy || d.ActivityName != CNFTActivityName {
		return nil, errors.New("CNFT auction Activity deployment is not authenticated")
	}
	b := d.Highest
	p.Winner = b
	p.EconomicPrice.Set(b.Amount)
	boost := cnftOne(d.BoostPolicy+d.BoostName, cnftQuantity(source, d.BoostPolicy+d.BoostName))
	delivery := cnftClone(d.Value)
	sourceDelivery := cnftClone(delivery)
	delete(sourceDelivery, d.BoostPolicy+d.BoostName)
	residual, e := cnftSubtract(source, boost)
	if e != nil {
		return nil, e
	}
	residual, e = cnftSubtract(residual, sourceDelivery)
	if e != nil {
		return nil, e
	}
	residual, e = cnftSubtract(residual, cnftOne("", b.Amount))
	if e != nil {
		return nil, e
	}
	if e = cnftAuctionPayment(p, b.Owner, delivery, "Advertised auction Value delivered to highest bidder"); e != nil {
		return nil, e
	}
	a, _ := FromKeys(b.Owner, "", "mainnet")
	cnftAuctionAllocate(p, u.Ref, "taker", a, sourceDelivery)
	if e = cnftAuctionPayment(p, d.BoostKey, boost, "Source Boost forwarded to authenticated recipient"); e != nil {
		return nil, e
	}
	a, _ = FromKeys(d.BoostKey, "", "mainnet")
	cnftAuctionAllocate(p, u.Ref, "protocol", a, boost)
	if e = cnftAuctionPayment(p, d.Seller, residual, "Complete incidental auction Value returned to seller"); e != nil {
		return nil, e
	}
	a, _ = FromKeys(d.Seller, "", "mainnet")
	cnftAuctionAllocate(p, u.Ref, "maker", a, residual)
	percentages := append([]CNFTAuctionPercent(nil), d.Percentages...)
	sort.SliceStable(percentages, func(i, j int) bool { return percentages[i].PerMille.Cmp(percentages[j].PerMille) < 0 })
	left, denominator := new(big.Int).Set(b.Amount), big.NewInt(1000)
	for i, x := range percentages {
		q := new(big.Int).Set(left)
		if i < len(percentages)-1 {
			if denominator.Sign() <= 0 {
				return nil, errors.New("CNFT percentage denominator is invalid")
			}
			q.Quo(new(big.Int).Mul(left, x.PerMille), denominator)
			if q.Cmp(big.NewInt(1_000_000)) < 0 {
				q.SetInt64(1_000_000)
			}
			left.Sub(left, q)
			denominator.Sub(denominator, x.PerMille)
		}
		if q.Sign() <= 0 {
			return nil, errors.New("CNFT percentage distribution has nonpositive remainder")
		}
		v := cnftOne("", q)
		if e = cnftAuctionPayment(p, x.Key, v, "Winning bid distributed by authenticated percentages"); e != nil {
			return nil, e
		}
		a, _ = FromKeys(x.Key, "", "mainnet")
		cnftAuctionAllocate(p, u.Ref, "maker", a, v)
	}
	amount := new(big.Int).Quo(b.Amount, big.NewInt(20_000_000))
	if amount.Sign() == 0 {
		amount.SetInt64(1)
	}
	m, e := CNFTMintRequirement(CNFTActivityPolicy, CNFTActivityName, new(big.Int).Mul(amount, big.NewInt(2)))
	if e != nil {
		return nil, e
	}
	p.Mint = []CNFTMint{m}
	for _, key := range []string{d.Seller, b.Owner} {
		v := CNFTValue{"": big.NewInt(2_000_000), CNFTActivityPolicy + CNFTActivityName: new(big.Int).Set(amount)}
		o, e := cnftHashOutput(cnftConstr(0, cnftConstr(0, cnftBytes(key))), v, "Auction Activity escrow")
		if e != nil {
			return nil, e
		}
		p.Outputs = append(p.Outputs, o)
	}
	return cnftAuctionFinish(p)
}
