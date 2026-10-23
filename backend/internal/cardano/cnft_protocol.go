package cardano

// Byte-pinned CNFT protocol plans. These do not enable registry capabilities or
// authorize a transaction: callers must validate the complete resolved body.
import (
	"encoding/hex"
	"errors"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
	"math/big"
	"sort"
	"strings"
)

const CNFTV1Hash = "a27b0572bf383c751e13597a600538e465bf9f4eb2df497b15101b27"
const CNFTEscrowHash = "8ea445f8c91b71a539d276d4fa6002ca2df1d9edac3ceff987d8c7b4"
const CNFTExchangerHash = "438a0728b3fa87565f2afd0d97e3eba82471d98da138cdffb5fe9121"
const CNFTActivityPolicy = "9902279d9e834859a5fca5b9a334d070aa1ae686be2f49407aae5ea9"
const CNFTIncompatibleActivityPolicy = "525da7e55559e091dd6ed93c115c4b7d53c6416bc7de07af9587daee"
const CNFTBidPolicy = "4fabd1a31118d759505cd12102df5d0eef962afa29fa10706a31b408"
const CNFTActivityName = "4143544956495459"
const CNFTFeeKey = "815f778a2ba10aa0fdc4acf1436e701f78d6f717361d4164c95dcfb7"
const CNFTRewardUnit = "6cfbfedd8c8ea23d264f5ae3ef039217100c210bb66de8711f21c903434e4654"
const CNFTCounterUnit = "7c56403af2c295e1ad1da9e51ad2ff70ed46c967c16fd2f7f12396d7494e444558"
const CNFTExchangerEmergencyKey = "01e716578abae032d84503c03c6779b3458e1a467fbe324a8f878ad2"

var CNFTHashes = map[string]string{"cnft-v1": CNFTV1Hash, "cnft-v2": LegacyCNFTV2Hash, "cnft-v3-direct": LegacyCNFTV3Hash, "cnft-v3-escrow": CNFTEscrowHash, "cnft-v3-exchanger": CNFTExchangerHash}

// The empty unit is lovelace. All parsed/planned quantities are bounded uint64.
type CNFTValue map[string]*big.Int
type CNFTPayout struct {
	Key   string
	Value CNFTValue
	Label string
}
type CNFTOutput struct {
	Address                     string
	Value                       CNFTValue
	Datum                       any
	DatumCBOR, DatumHash, Label string
}
type CNFTMint struct {
	Policy, Name   string
	Quantity       *big.Int
	CBOR, Language string
	Redeemer       any
}
type CNFTPlan struct {
	Profile, Action, Owner, Actor                                       string
	SourceValue, ExternalFunding                                        CNFTValue
	Outputs                                                             []CNFTOutput
	SourceTransfers                                                     []CNFTPayout
	Redeemer                                                            any
	Mint                                                                []CNFTMint
	ExactPayoutCount                                                    int
	RequiredSigner                                                      string
	ValidFromMs, ValidToMs                                              *big.Int
	ForbiddenOutputPolicies                                             []string
	RequiresOwnerInput, RequiresSingleSigner, RequiresSingleScriptInput bool
	ForbidsInlineDatums, ForbidsReferenceInputs                         bool
	Migration                                                           string
}
type CNFTCloseInfo struct {
	Timeout      *big.Int
	EmergencyKey string
	Value        CNFTValue
}
type CNFTDirectDatum struct {
	Owner                                                          string
	Payouts                                                        []CNFTPayout
	Close                                                          *CNFTCloseInfo
	ActivityName, ActivityPolicy, BoostName, BoostPolicy, BoostKey string
}
type CNFTEscrowDatum struct {
	Owner                             string
	Data                              any
	UnlockingValidator, WitnessPolicy string
}
type CNFTExchangerDatum struct {
	Kind, Owner                  string
	Count                        *big.Int
	ActivityPolicy, ActivityName string
}

func cnftBytes(s string) []byte { b, _ := hex.DecodeString(s); return b }
func cnftConstr(i uint64, f ...any) any {
	if f == nil {
		f = []any{}
	}
	if i < 7 {
		return cbor.Tag{Number: 121 + i, Content: f}
	}
	return cbor.Tag{Number: 102, Content: []any{i, f}}
}
func cnftClone(v CNFTValue) CNFTValue {
	r := CNFTValue{}
	for u, q := range v {
		r[u] = new(big.Int).Set(q)
	}
	return r
}
func cnftQuantity(v CNFTValue, u string) *big.Int {
	if q := v[u]; q != nil {
		return new(big.Int).Set(q)
	}
	return new(big.Int)
}
func cnftValueValid(v CNFTValue) bool {
	for u, q := range v {
		if q == nil || q.Sign() < 0 || !q.IsUint64() || u != "" && (!Unit.MatchString(u) || u != strings.ToLower(u)) {
			return false
		}
	}
	return true
}
func cnftAdd(a, b CNFTValue) (CNFTValue, error) {
	r := cnftClone(a)
	for u, q := range b {
		r[u] = new(big.Int).Add(cnftQuantity(r, u), q)
	}
	if !cnftValueValid(r) {
		return nil, errors.New("CNFT Value overflow")
	}
	return r, nil
}
func cnftSubtract(a, b CNFTValue) (CNFTValue, error) {
	r := cnftClone(a)
	for u, q := range b {
		r[u] = new(big.Int).Sub(cnftQuantity(r, u), q)
	}
	if !cnftValueValid(r) {
		return nil, errors.New("CNFT Value is negative or overflowing")
	}
	return r, nil
}
func cnftOne(unit string, q *big.Int) CNFTValue { return CNFTValue{unit: new(big.Int).Set(q)} }
func cnftPositive(v CNFTValue) bool {
	for _, q := range v {
		if q.Sign() > 0 {
			return true
		}
	}
	return false
}
func cnftSum(p []CNFTPayout) (CNFTValue, error) {
	r := CNFTValue{}
	for _, x := range p {
		var err error
		r, err = cnftAggregateAdd(r, x.Value)
		if err != nil {
			return nil, err
		}
	}
	return r, nil
}
func CNFTSourceValue(u UTxO) (CNFTValue, error) {
	coins, assets, err := legacyInputValue(u)
	if err != nil {
		return nil, err
	}
	v := CNFTValue{"": coins}
	for _, a := range assets {
		q, _ := new(big.Int).SetString(a.Quantity, 10)
		v[a.Unit] = q
	}
	return v, nil
}
func CNFTValueAssets(v CNFTValue) (*big.Int, []Asset) {
	assets := []Asset{}
	for u, q := range v {
		if u != "" && q.Sign() > 0 {
			assets = append(assets, Asset{Unit: u, Quantity: q.String()})
		}
	}
	sort.Slice(assets, func(i, j int) bool { return assets[i].Unit < assets[j].Unit })
	return cnftQuantity(v, ""), assets
}
func ParseCNFTValue(raw any) (CNFTValue, error) {
	m, ok := dataMap(raw)
	if !ok || len(m) > 64 {
		return nil, errors.New("invalid CNFT Value")
	}
	v := CNFTValue{}
	for p, t := range m {
		policy, ok := bytesKey(p)
		if !ok || (len(policy) != 0 && len(policy) != 28) {
			return nil, errors.New("invalid CNFT policy")
		}
		tokens, ok := dataMap(t)
		if !ok || len(tokens) == 0 || len(tokens) > 64 {
			return nil, errors.New("invalid CNFT token map")
		}
		for n, r := range tokens {
			name, ok := bytesKey(n)
			q := legacyNumber(r, true)
			if !ok || len(name) > 32 || len(policy) == 0 && len(name) != 0 || q == nil {
				return nil, errors.New("invalid CNFT quantity")
			}
			unit := hex.EncodeToString(policy) + hex.EncodeToString(name)
			if v[unit] != nil {
				return nil, errors.New("duplicate CNFT unit")
			}
			v[unit] = q
		}
	}
	return v, nil
}
func CNFTValueData(v CNFTValue) any {
	policies := map[cbor.ByteString]map[cbor.ByteString]*big.Int{}
	for u, q := range v {
		if q.Sign() == 0 {
			continue
		}
		p, n := "", ""
		if u != "" {
			p, n = u[:56], u[56:]
		}
		pk, nk := cbor.ByteString(string(cnftBytes(p))), cbor.ByteString(string(cnftBytes(n)))
		if policies[pk] == nil {
			policies[pk] = map[cbor.ByteString]*big.Int{}
		}
		policies[pk][nk] = new(big.Int).Set(q)
	}
	return policies
}
func cnftOption(raw any) (any, bool, bool) {
	if _, ok := legacyFields(raw, 1, 0); ok {
		return nil, false, true
	}
	f, ok := legacyFields(raw, 0, 1)
	if !ok {
		return nil, false, false
	}
	return f[0], true, true
}
func ParseCNFTDirectDatum(raw any) (*CNFTDirectDatum, error) {
	bad := errors.New("unsupported CNFT DirectSale datum")
	f, ok := legacyFields(raw, 0, 8)
	if !ok {
		return nil, bad
	}
	d := &CNFTDirectDatum{Owner: hexField(f[0], 28)}
	p, ok := f[1].([]any)
	if d.Owner == "" || !ok || len(p) == 0 || len(p) > 32 {
		return nil, bad
	}
	for _, r := range p {
		pf, ok := legacyFields(r, 0, 2)
		if !ok {
			return nil, bad
		}
		key := hexField(pf[0], 28)
		v, e := ParseCNFTValue(pf[1])
		if key == "" || e != nil {
			return nil, bad
		}
		d.Payouts = append(d.Payouts, CNFTPayout{Key: key, Value: v})
	}
	cl, some, ok := cnftOption(f[2])
	if !ok {
		return nil, bad
	}
	if some {
		cf, ok := legacyFields(cl, 0, 3)
		if !ok {
			return nil, bad
		}
		c := &CNFTCloseInfo{}
		t, ts, ok := cnftOption(cf[0])
		if !ok {
			return nil, bad
		}
		if ts {
			c.Timeout = legacyNumber(t, true)
			if c.Timeout == nil {
				return nil, bad
			}
		}
		k, ks, ok := cnftOption(cf[1])
		if !ok {
			return nil, bad
		}
		if ks {
			c.EmergencyKey = hexField(k, 28)
			if c.EmergencyKey == "" {
				return nil, bad
			}
		}
		var e error
		c.Value, e = ParseCNFTValue(cf[2])
		if e != nil {
			return nil, bad
		}
		d.Close = c
	}
	d.ActivityName, ok = legacyName(f[3])
	if !ok {
		return nil, bad
	}
	d.BoostName, ok = legacyName(f[5])
	if !ok {
		return nil, bad
	}
	d.ActivityPolicy, d.BoostPolicy, d.BoostKey = hexField(f[4], 28), hexField(f[6], 28), hexField(f[7], 28)
	if d.ActivityPolicy == "" || d.BoostPolicy == "" || d.BoostKey == "" {
		return nil, bad
	}
	return d, nil
}
func ParseCNFTEscrowDatum(raw any) (*CNFTEscrowDatum, error) {
	f, ok := legacyFields(raw, 0, 4)
	if !ok {
		return nil, errors.New("unsupported CNFT Escrow datum")
	}
	d := &CNFTEscrowDatum{Owner: hexField(f[0], 28), Data: f[1], UnlockingValidator: hexField(f[2], 28), WitnessPolicy: hexField(f[3], 28)}
	if d.Owner == "" || d.UnlockingValidator == "" || d.WitnessPolicy == "" {
		return nil, errors.New("invalid CNFT Escrow authorities")
	}
	return d, nil
}
func ParseCNFTExchangerDatum(raw any) (*CNFTExchangerDatum, error) {
	if f, ok := legacyFields(raw, 0, 1); ok {
		if e, ok := legacyFields(f[0], 0, 1); ok {
			if k := hexField(e[0], 28); k != "" {
				return &CNFTExchangerDatum{Kind: "escrow", Owner: k}, nil
			}
		}
	}
	if f, ok := legacyFields(raw, 1, 1); ok {
		if c, ok := legacyFields(f[0], 0, 3); ok {
			n, p := integer(c[0]), hexField(c[1], 28)
			t, valid := legacyName(c[2])
			if n != nil && p != "" && valid {
				return &CNFTExchangerDatum{Kind: "counter", Count: n, ActivityPolicy: p, ActivityName: t}, nil
			}
		}
	}
	return nil, errors.New("unsupported CNFT Exchanger datum")
}
func AuthenticateCNFTSource(u UTxO, profile, network string) (any, error) {
	if network != "mainnet" || CNFTHashes[profile] == "" || u.DatumType != "hash" || !Hash.MatchString(u.DatumHash) {
		return nil, errors.New("CNFT requires its exact mainnet hash-datum deployment")
	}
	a, e := Address(u.Address, network, false)
	if e != nil {
		return nil, e
	}
	s, ok := a.PayloadPayload().(common.AddressPayloadScriptHash)
	if !ok || s.Hash.String() != CNFTHashes[profile] {
		return nil, errors.New("CNFT source script mismatch")
	}
	return AuthenticatedDatum(u)
}
func cnftActor(address string) (string, error) {
	a, e := Address(address, "mainnet", true)
	if e != nil {
		return "", e
	}
	k, ok := a.PayloadPayload().(common.AddressPayloadKeyHash)
	if !ok {
		return "", errors.New("CNFT actor requires a payment-key wallet")
	}
	return k.Hash.String(), nil
}
func CNFTMintRequirement(policy, name string, q *big.Int) (CNFTMint, error) {
	bad := errors.New("unauthenticated CNFT mint requirement")
	program := cnftMintPrograms[policy]
	if program == "" || q == nil || q.Sign() == 0 || !q.IsInt64() {
		return CNFTMint{}, bad
	}
	if policy == CNFTBidPolicy {
		if q.Sign() > 0 || name != CNFTEscrowHash {
			return CNFTMint{}, bad
		}
	} else if name != CNFTActivityName {
		return CNFTMint{}, bad
	}
	index := uint64(0)
	if q.Sign() < 0 {
		index = 1
	}
	return CNFTMint{Policy: policy, Name: name, Quantity: new(big.Int).Set(q), CBOR: program, Language: "PlutusV1", Redeemer: cnftConstr(index)}, nil
}
func cnftScriptAddress(hash string) string {
	a, _ := common.NewAddressFromParts(common.AddressTypeScriptNone, common.AddressNetworkMainnet, cnftBytes(hash), nil)
	return a.String()
}
func cnftHashOutput(d any, v CNFTValue, label string) (CNFTOutput, error) {
	raw, e := Encode(d)
	if e != nil {
		return CNFTOutput{}, e
	}
	hash := blake2b.Sum256(raw)
	return CNFTOutput{Address: cnftScriptAddress(CNFTExchangerHash), Value: cnftClone(v), Datum: d, DatumCBOR: hex.EncodeToString(raw), DatumHash: hex.EncodeToString(hash[:]), Label: label}, nil
}
func cnftBase(profile, action, owner, actor string, source CNFTValue) *CNFTPlan {
	return &CNFTPlan{Profile: profile, Action: action, Owner: owner, Actor: actor, SourceValue: cnftClone(source), Redeemer: cnftConstr(0), RequiredSigner: actor, RequiresSingleSigner: true, RequiresSingleScriptInput: true, ForbidsInlineDatums: true, ForbidsReferenceInputs: true, Migration: "two-step"}
}
func cnftFinish(p *CNFTPlan, payouts []CNFTPayout, extra ...CNFTOutput) (*CNFTPlan, error) {
	merged := map[string]CNFTValue{}
	for _, v := range payouts {
		old := merged[v.Key]
		if old == nil {
			old = CNFTValue{}
		}
		next, e := cnftAggregateAdd(old, v.Value)
		if e != nil {
			return nil, e
		}
		merged[v.Key] = next
	}
	keys := []string{}
	for k := range merged {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := merged[k]
		if !cnftPositive(v) {
			continue
		}
		a, e := FromKeys(k, "", "mainnet")
		if e != nil {
			return nil, e
		}
		label := "Protocol payout"
		if k == p.Owner {
			label = "Owner payout"
		} else if k == p.Actor {
			label = "Actor payout"
		}
		physical, e := cnftPhysicalPayouts(k, v)
		if e != nil {
			return nil, e
		}
		for _, value := range physical {
			p.Outputs = append(p.Outputs, CNFTOutput{Address: a, Value: value, Label: label})
		}
	}
	p.Outputs = append(p.Outputs, extra...)
	owed := CNFTValue{}
	for _, o := range p.Outputs {
		var e error
		owed, e = cnftAggregateAdd(owed, o.Value)
		if e != nil {
			return nil, e
		}
	}
	available := cnftClone(p.SourceValue)
	for _, m := range p.Mint {
		u := m.Policy + m.Name
		available[u] = new(big.Int).Add(cnftQuantity(available, u), m.Quantity)
	}
	p.ExternalFunding = CNFTValue{}
	for u, q := range owed {
		d := new(big.Int).Sub(q, cnftQuantity(available, u))
		if d.Sign() > 0 {
			p.ExternalFunding[u] = d
		}
	}
	for u, q := range available {
		if cnftQuantity(owed, u).Cmp(q) < 0 {
			return nil, errors.New("CNFT plan leaves source Value without a destination")
		}
	}
	return p, nil
}
func cnftNFT(unit string, q *big.Int) error {
	if !Unit.MatchString(unit) || unit != strings.ToLower(unit) || q.Cmp(big.NewInt(1)) != 0 {
		return errors.New("CNFT requires one explicit NFT identifier")
	}
	for _, prefix := range []string{"000643b0", "0014df10", "001bc280"} {
		if strings.HasPrefix(unit[56:], prefix) {
			return errors.New("CNFT reference or fungible-token identifier is not supported")
		}
	}
	return nil
}

// PlanCNFTDirectSpend reconstructs all destinations from the source datum and
// the actor's own payment key; operator data cannot replace recipient authority.
func PlanCNFTDirectSpend(u UTxO, network, actorAddress, action, selectedUnit string, validFrom, validTo *big.Int, selections ...[]Asset) (*CNFTPlan, error) {
	raw, e := AuthenticateCNFTSource(u, "cnft-v3-direct", network)
	if e != nil {
		return nil, e
	}
	d, e := ParseCNFTDirectDatum(raw)
	if e != nil {
		return nil, e
	}
	signer, e := cnftActor(actorAddress)
	if e != nil {
		return nil, e
	}
	source, e := CNFTSourceValue(u)
	if e != nil {
		return nil, e
	}
	p := cnftBase("cnft-v3-direct", action, d.Owner, signer, source)
	switch action {
	case "cancel", "close", "emergency-close":
		if action == "cancel" && signer != d.Owner || action == "emergency-close" && (d.Close == nil || signer != d.Close.EmergencyKey) {
			return nil, errors.New("CNFT recovery signer differs from datum authority")
		}
		index := uint64(0)
		if action != "cancel" {
			if d.Close == nil {
				return nil, errors.New("CNFT close is not configured")
			}
			if _, e = cnftSubtract(source, d.Close.Value); e != nil {
				return nil, e
			}
			index = 3
		}
		if action == "close" {
			if d.Close.Timeout == nil || validFrom == nil || !validFrom.IsUint64() || validFrom.Cmp(d.Close.Timeout) <= 0 {
				return nil, errors.New("CNFT close requires an expired authenticated timeout")
			}
			p.ValidFromMs = new(big.Int).Set(validFrom)
			index = 2
		}
		p.Redeemer = cnftConstr(index)
		p.SourceTransfers = []CNFTPayout{{Key: d.Owner, Value: source, Label: "Full source refund"}}
		return cnftFinish(p, p.SourceTransfers)
	case "buy", "accept":
	default:
		return nil, errors.New("unsupported CNFT DirectSale action")
	}
	if signer == d.Owner {
		return nil, errors.New("CNFT trade requires distinct maker and taker")
	}
	if d.ActivityPolicy != CNFTActivityPolicy || d.ActivityName != CNFTActivityName {
		return nil, errors.New("CNFT Activity policy does not authenticate this DirectSale deployment")
	}
	if d.Close != nil && d.Close.Timeout != nil {
		if validTo == nil || !validTo.IsUint64() || validTo.Cmp(d.Close.Timeout) > 0 {
			return nil, errors.New("CNFT buy interval exceeds its authenticated expiry")
		}
		p.ValidToMs = new(big.Int).Set(validTo)
	}
	if validFrom != nil {
		if !validFrom.IsUint64() || p.ValidToMs != nil && validFrom.Cmp(p.ValidToMs) >= 0 {
			return nil, errors.New("invalid CNFT validity interval")
		}
		p.ValidFromMs = new(big.Int).Set(validFrom)
	}
	requested, e := cnftSum(d.Payouts)
	if e != nil {
		return nil, e
	}
	boostUnit := d.BoostPolicy + d.BoostName
	boost := cnftOne(boostUnit, cnftQuantity(source, boostUnit))
	remainder, e := cnftSubtract(source, boost)
	if e != nil {
		return nil, e
	}
	delivery, ownerResidual := CNFTValue{}, CNFTValue{}
	if action == "buy" {
		delivery, e = cnftSelectedReceives(remainder, selectedUnit, selections)
		if e != nil {
			return nil, e
		}
		if !cnftPositive(delivery) {
			return nil, errors.New("CNFT buy requires an explicit nonempty source asset selection")
		}
		ownerPaid := false
		for _, pay := range d.Payouts {
			if pay.Key == d.Owner && cnftPositive(pay.Value) {
				ownerPaid = true
			}
		}
		if len(selections) == 0 && cnftQuantity(requested, selectedUnit).Sign() != 0 || !ownerPaid {
			return nil, errors.New("CNFT ask has no distinct positive owner consideration")
		}
		ownerResidual, e = cnftSubtract(remainder, delivery)
		if e != nil {
			return nil, e
		}
	} else {
		if len(selections) == 0 {
			if e = cnftNFT(selectedUnit, cnftQuantity(requested, selectedUnit)); e != nil {
				return nil, e
			}
		}
		ownerNFT := false
		for _, pay := range d.Payouts {
			if pay.Key == d.Owner && cnftQuantity(pay.Value, selectedUnit).Cmp(big.NewInt(1)) == 0 {
				ownerNFT = true
			}
		}
		if len(selections) == 0 && (cnftQuantity(source, selectedUnit).Sign() != 0 || !ownerNFT) {
			return nil, errors.New("CNFT offer must request its explicit NFT for the maker")
		}
		delivery, e = cnftSubtract(remainder, cnftOne("", cnftQuantity(requested, "")))
		if e != nil {
			return nil, e
		}
		if !cnftPositive(delivery) {
			return nil, errors.New("CNFT offer has no positive taker proceeds")
		}
		if len(selections) > 0 {
			selected, err := cnftSelectedReceives(remainder, "", selections)
			if err != nil {
				return nil, err
			}
			selected[""] = cnftQuantity(delivery, "")
			ownerResidual, e = cnftSubtract(delivery, selected)
			if e != nil {
				return nil, e
			}
			delivery = selected
		}
	}
	unlocker := []CNFTPayout{{Key: signer, Value: delivery, Label: "Source consideration delivered to taker"}}
	if cnftPositive(ownerResidual) {
		unlocker = append(unlocker, CNFTPayout{Key: d.Owner, Value: ownerResidual, Label: "Source residual returned to maker"})
	}
	if cnftPositive(boost) {
		unlocker = append(unlocker, CNFTPayout{Key: d.BoostKey, Value: boost, Label: "Source boost forwarded"})
	}
	total, e := cnftSum(unlocker)
	if e != nil {
		return nil, e
	}
	if _, e = cnftSubtract(source, total); e != nil {
		return nil, e
	}
	p.SourceTransfers = append(p.SourceTransfers, unlocker...)
	if action == "accept" {
		for _, pay := range d.Payouts {
			if q := cnftQuantity(pay.Value, ""); q.Sign() > 0 {
				p.SourceTransfers = append(p.SourceTransfers, CNFTPayout{Key: pay.Key, Value: cnftOne("", q), Label: "Source ADA used for fixed offer payout"})
			}
		}
	}
	red := []any{}
	for _, pay := range unlocker {
		red = append(red, cnftConstr(0, cnftBytes(pay.Key), CNFTValueData(pay.Value)))
	}
	p.Redeemer = cnftConstr(1, red)
	amount := new(big.Int).Quo(cnftQuantity(requested, ""), big.NewInt(20_000_000))
	if amount.Sign() == 0 {
		amount.SetInt64(1)
	}
	m, e := CNFTMintRequirement(CNFTActivityPolicy, CNFTActivityName, new(big.Int).Mul(amount, big.NewInt(2)))
	if e != nil {
		return nil, e
	}
	p.Mint = []CNFTMint{m}
	extra := []CNFTOutput{}
	for _, k := range []string{d.Owner, signer} {
		v := CNFTValue{"": big.NewInt(2_000_000), CNFTActivityPolicy + CNFTActivityName: new(big.Int).Set(amount)}
		o, e := cnftHashOutput(cnftConstr(0, cnftConstr(0, cnftBytes(k))), v, "Activity escrow")
		if e != nil {
			return nil, e
		}
		extra = append(extra, o)
	}
	return cnftFinish(p, append(append([]CNFTPayout{}, d.Payouts...), unlocker...), extra...)
}
func PlanCNFTEscrowCancel(u UTxO, network, ownerAddress string) (*CNFTPlan, error) {
	raw, e := AuthenticateCNFTSource(u, "cnft-v3-escrow", network)
	if e != nil {
		return nil, e
	}
	d, e := ParseCNFTEscrowDatum(raw)
	if e != nil {
		return nil, e
	}
	signer, e := cnftActor(ownerAddress)
	if e != nil {
		return nil, e
	}
	if signer != d.Owner {
		return nil, errors.New("CNFT Escrow cancel requires its datum owner")
	}
	v, e := CNFTSourceValue(u)
	if e != nil {
		return nil, e
	}
	p := cnftBase("cnft-v3-escrow", "cancel", d.Owner, signer, v)
	p.ForbiddenOutputPolicies = []string{d.WitnessPolicy}
	witnesses := []string{}
	for unit, q := range v {
		if len(unit) >= 56 && unit[:56] == d.WitnessPolicy && q.Sign() > 0 {
			witnesses = append(witnesses, unit)
		}
	}
	refund := v
	if len(witnesses) > 0 {
		if d.WitnessPolicy != CNFTBidPolicy || len(witnesses) != 1 || witnesses[0][56:] != CNFTEscrowHash {
			return nil, errors.New("CNFT Escrow witness burn is not authenticated")
		}
		unit := witnesses[0]
		m, e := CNFTMintRequirement(d.WitnessPolicy, unit[56:], new(big.Int).Neg(cnftQuantity(v, unit)))
		if e != nil {
			return nil, e
		}
		p.Mint = []CNFTMint{m}
		refund, e = cnftSubtract(v, cnftOne(unit, cnftQuantity(v, unit)))
		if e != nil {
			return nil, e
		}
	}
	p.SourceTransfers = []CNFTPayout{{Key: d.Owner, Value: refund, Label: "Full source refund excluding burned bid witness"}}
	return cnftFinish(p, p.SourceTransfers)
}
func PlanCNFTExchange(counter UTxO, escrows []UTxO, network, actorAddress string) (*CNFTPlan, error) {
	raw, e := AuthenticateCNFTSource(counter, "cnft-v3-exchanger", network)
	if e != nil {
		return nil, e
	}
	d, e := ParseCNFTExchangerDatum(raw)
	if e != nil || d.Kind != "counter" {
		return nil, errors.New("CNFT exchange requires its authenticated counter datum")
	}
	if d.ActivityName != CNFTActivityName || (d.ActivityPolicy != CNFTActivityPolicy && d.ActivityPolicy != CNFTIncompatibleActivityPolicy) {
		return nil, errors.New("CNFT exchange Activity burn policy is unauthenticated")
	}
	cv, e := CNFTSourceValue(counter)
	if e != nil {
		return nil, e
	}
	if cnftQuantity(cv, CNFTCounterUnit).Cmp(big.NewInt(1)) != 0 || len(escrows) == 0 || len(escrows) > 32 {
		return nil, errors.New("CNFT exchange requires one counter NFT and bounded Activity escrows")
	}
	signer, e := cnftActor(actorAddress)
	if e != nil {
		return nil, e
	}
	p := cnftBase("cnft-v3-exchanger", "exchange", "", signer, cv)
	activityUnit := d.ActivityPolicy + d.ActivityName
	payouts := []CNFTPayout{}
	burn := new(big.Int)
	seen := map[string]bool{counter.TxHash + ":" + new(big.Int).SetUint64(uint64(counter.Index)).String(): true}
	for _, u := range escrows {
		ref := u.TxHash + ":" + new(big.Int).SetUint64(uint64(u.Index)).String()
		if seen[ref] {
			return nil, errors.New("duplicate CNFT exchange source")
		}
		seen[ref] = true
		raw, e := AuthenticateCNFTSource(u, "cnft-v3-exchanger", network)
		if e != nil {
			return nil, e
		}
		ed, e := ParseCNFTExchangerDatum(raw)
		if e != nil || ed.Kind != "escrow" {
			return nil, errors.New("CNFT exchange requires Activity escrow datums")
		}
		v, e := CNFTSourceValue(u)
		if e != nil {
			return nil, e
		}
		q := cnftQuantity(v, activityUnit)
		if q.Sign() <= 0 || cnftQuantity(v, CNFTCounterUnit).Sign() != 0 {
			return nil, errors.New("CNFT exchange escrow lacks Activity or contains counter NFT")
		}
		burn.Add(burn, q)
		if !burn.IsUint64() {
			return nil, errors.New("CNFT exchange amount overflow")
		}
		refund, e := cnftSubtract(v, cnftOne(activityUnit, q))
		if e != nil {
			return nil, e
		}
		payout, e := cnftAggregateAdd(refund, cnftOne(CNFTRewardUnit, q))
		if e != nil {
			return nil, e
		}
		payouts = append(payouts, CNFTPayout{Key: ed.Owner, Value: payout})
		p.SourceTransfers = append(p.SourceTransfers, CNFTPayout{Key: ed.Owner, Value: payout, Label: "Activity residual and counter rewards delivered to owner"})
		p.SourceValue, e = cnftAggregateAdd(p.SourceValue, v)
		if e != nil {
			return nil, e
		}
	}
	continued, e := cnftSubtract(cv, cnftOne(CNFTRewardUnit, burn))
	if e != nil {
		return nil, e
	}
	p.SourceTransfers = append(p.SourceTransfers, CNFTPayout{Key: CNFTExchangerHash, Value: continued, Label: "Counter residual retained at Exchanger"})
	count := new(big.Int).Add(d.Count, burn)
	out, e := cnftHashOutput(cnftConstr(1, cnftConstr(0, count, cnftBytes(d.ActivityPolicy), cnftBytes(d.ActivityName))), continued, "Updated Activity counter")
	if e != nil {
		return nil, e
	}
	m, e := CNFTMintRequirement(d.ActivityPolicy, d.ActivityName, new(big.Int).Neg(burn))
	if e != nil {
		return nil, e
	}
	p.Mint = []CNFTMint{m}
	p.RequiresSingleScriptInput = false
	return cnftFinish(p, payouts, out)
}

type CNFTLegacyDatum struct {
	Owner, RoyaltyKey      string
	Price, RoyaltyPerMille *big.Int
	RefundInputAda         bool
}

// The last field is Bool C0=False/C1=True, rather than a Maybe datum field.
func ParseCNFTLegacyDatum(raw any, profile string) (*CNFTLegacyDatum, error) {
	bad := errors.New("unsupported CNFT legacy datum")
	count := 3
	if profile == "cnft-v2" {
		count = 4
	} else if profile != "cnft-v1" {
		return nil, bad
	}
	f, ok := legacyFields(raw, 0, count)
	if !ok {
		return nil, bad
	}
	d := &CNFTLegacyDatum{Owner: hexField(f[0], 28), RoyaltyPerMille: new(big.Int)}
	if d.Owner == "" {
		return nil, bad
	}
	if _, ok := legacyFields(f[count-1], 1, 0); ok {
		d.RefundInputAda = true
	} else if _, ok := legacyFields(f[count-1], 0, 0); !ok {
		return nil, bad
	}
	if profile == "cnft-v1" {
		d.Price = legacyNumber(f[1], false)
	} else {
		pf, ok := legacyFields(f[2], 0, 2)
		if !ok {
			return nil, bad
		}
		d.Price, d.RoyaltyPerMille, d.RoyaltyKey = legacyNumber(pf[0], false), legacyNumber(pf[1], true), hexField(f[1], 28)
		if d.RoyaltyPerMille == nil || d.RoyaltyPerMille.Cmp(big.NewInt(1000)) > 0 || d.RoyaltyKey == "" {
			return nil, bad
		}
	}
	if d.Price == nil {
		return nil, bad
	}
	return d, nil
}
func PlanCNFTLegacySpend(u UTxO, profile, network, actorAddress, action, selectedUnit string, selections ...[]Asset) (*CNFTPlan, error) {
	raw, e := AuthenticateCNFTSource(u, profile, network)
	if e != nil {
		return nil, e
	}
	d, e := ParseCNFTLegacyDatum(raw, profile)
	if e != nil {
		return nil, e
	}
	signer, e := cnftActor(actorAddress)
	if e != nil {
		return nil, e
	}
	source, e := CNFTSourceValue(u)
	if e != nil {
		return nil, e
	}
	p := cnftBase(profile, action, d.Owner, signer, source)
	if action == "cancel" {
		if signer != d.Owner {
			return nil, errors.New("CNFT cancellation requires owner signer and ordinary owner input")
		}
		p.RequiresOwnerInput = true
		p.SourceTransfers = []CNFTPayout{{Key: d.Owner, Value: source, Label: "Full source refund"}}
		return cnftFinish(p, p.SourceTransfers)
	}
	if action != "buy" {
		return nil, errors.New("unsupported CNFT legacy action")
	}
	if signer == d.Owner {
		return nil, errors.New("CNFT buy requires distinct maker and taker")
	}
	delivery, e := cnftSelectedReceives(source, selectedUnit, selections)
	if e != nil {
		return nil, e
	}
	if !cnftPositive(delivery) {
		return nil, errors.New("CNFT legacy buy requires an explicit nonempty source asset selection")
	}
	fee := new(big.Int).Quo(d.Price, big.NewInt(40))
	if fee.Cmp(big.NewInt(1_000_000)) < 0 {
		fee.SetInt64(1_000_000)
	}
	royalty := new(big.Int).Quo(new(big.Int).Mul(new(big.Int).Sub(d.Price, fee), d.RoyaltyPerMille), big.NewInt(1000))
	if royalty.Sign() > 0 && royalty.Cmp(big.NewInt(1_000_000)) < 0 {
		royalty.SetInt64(1_000_000)
	}
	seller := new(big.Int).Sub(new(big.Int).Sub(d.Price, fee), royalty)
	if d.RefundInputAda {
		seller.Add(seller, cnftQuantity(source, ""))
	}
	if seller.Sign() <= 0 || !seller.IsUint64() || royalty.Sign() < 0 || !royalty.IsUint64() {
		return nil, errors.New("CNFT exact seller payout is not positive bounded ADA")
	}
	a, _ := FromKeys(d.Owner, "", "mainnet")
	fa, _ := FromKeys(CNFTFeeKey, "", "mainnet")
	prefix := []CNFTOutput{{Address: a, Value: cnftOne("", seller), Label: "Exact seller payout"}, {Address: fa, Value: cnftOne("", fee), Label: "Exact venue fee"}}
	if d.RoyaltyPerMille.Sign() > 0 {
		if royalty.Sign() == 0 {
			return nil, errors.New("CNFT zero royalty output cannot meet ledger minimum ADA")
		}
		ra, _ := FromKeys(d.RoyaltyKey, "", "mainnet")
		prefix = append(prefix, CNFTOutput{Address: ra, Value: cnftOne("", royalty), Label: "Exact collection royalties"})
	}
	p.ExactPayoutCount = len(prefix)
	p.Redeemer = cnftConstr(1)
	residual, e := cnftSubtract(source, delivery)
	if e != nil {
		return nil, e
	}
	p.SourceTransfers = []CNFTPayout{{Key: signer, Value: delivery, Label: "Source NFT delivered to taker"}, {Key: d.Owner, Value: residual, Label: "Full source residual returned to maker"}}
	later := cnftClone(residual)
	if d.RefundInputAda {
		later[""] = new(big.Int)
	}
	p, e = cnftFinish(p, []CNFTPayout{{Key: signer, Value: delivery}, {Key: d.Owner, Value: later}}, prefix...)
	if e != nil {
		return nil, e
	}
	n := len(p.Outputs) - len(prefix)
	p.Outputs = append(append([]CNFTOutput{}, p.Outputs[n:]...), p.Outputs[:n]...)
	return p, nil
}
