package cardano

import (
	"errors"
	"math/big"
	"strings"

	"github.com/fxamacker/cbor/v2"
)

const FliprMarketplaceKey = "ffdb13373ff4a2ca98657a357176967b4533799f74607b9bf31ed194"

type FliprPurchaseDatum struct {
	Profile, Owner, Policy, Name, RoyaltyKey, ExtraFeeKey string
	Price, RoyaltyParameter, ExtraFeeParameter            *big.Int
}
type FliprBuyPlan struct {
	*LegacyBuyPlan
	FixedVenueFeeLovelace, ExtraFeeLovelace  *big.Int
	ExtraFeeKey                              string
	RequiresSourceNFT, RequiresBuyerDelivery bool
}

// ParseFliprPurchaseDatum recognizes the ADA purchase subset, separately from
// the wider recovery ABI. A parsed datum alone does not authenticate its source.
func ParseFliprPurchaseDatum(raw any, profile, network string) (*FliprPurchaseDatum, error) {
	if network != "mainnet" || (profile != "flipr-v1" && profile != "flipr-v2") {
		return nil, errors.New("unproven Flipr purchase deployment")
	}
	v, err := Datum(raw)
	if err != nil {
		return nil, err
	}
	count := 6
	if profile == "flipr-v2" {
		count = 10
	}
	f, ok := legacyFields(v, 0, count)
	if !ok {
		return nil, errors.New("unsupported Flipr purchase datum")
	}
	name, nameOK := legacyName(f[3])
	d := &FliprPurchaseDatum{Profile: profile, Owner: hexField(f[0], 28), Price: legacyNumber(f[1], false), Policy: hexField(f[2], 28), Name: name, RoyaltyKey: hexField(f[4], 28), RoyaltyParameter: legacyNumber(f[5], true), ExtraFeeKey: FliprMarketplaceKey, ExtraFeeParameter: new(big.Int)}
	if d.Owner == "" || d.Price == nil || d.Policy == "" || !nameOK || d.RoyaltyKey == "" || d.RoyaltyParameter == nil || d.RoyaltyParameter.Cmp(big.NewInt(980)) > 0 {
		return nil, errors.New("unsupported Flipr purchase datum")
	}
	if profile == "flipr-v2" {
		p, pOK := f[6].([]byte)
		n, nOK := f[7].([]byte)
		d.ExtraFeeKey = hexField(f[8], 28)
		d.ExtraFeeParameter = legacyNumber(f[9], true)
		if !pOK || len(p) != 0 || !nOK || len(n) != 0 || d.ExtraFeeKey == "" || d.ExtraFeeParameter == nil || d.ExtraFeeParameter.Cmp(big.NewInt(20)) > 0 {
			return nil, errors.New("unsupported Flipr ADA purchase datum")
		}
	}
	return d, nil
}

// PlanFliprBuy independently implements V1 rational ceilings and V2 integer
// floors. Neither deployed program has a one-ADA fee floor. Final construction
// must include actual output minima in the reviewed debit.
func PlanFliprBuy(d *FliprPurchaseDatum, u UTxO) (*FliprBuyPlan, error) {
	validKey := func(k string) bool { return Policy.MatchString(k) && k == strings.ToLower(k) }
	validNumber := func(n *big.Int, positive bool) bool { return n != nil && n.IsUint64() && (!positive || n.Sign() > 0) }
	if d == nil || (d.Profile != "flipr-v1" && d.Profile != "flipr-v2") || !validKey(d.Owner) || !validKey(d.Policy) || !validKey(d.RoyaltyKey) || !validKey(d.ExtraFeeKey) || !validNumber(d.Price, true) || !validNumber(d.RoyaltyParameter, false) || d.RoyaltyParameter.Cmp(big.NewInt(980)) > 0 || !validNumber(d.ExtraFeeParameter, false) || d.ExtraFeeParameter.Cmp(big.NewInt(20)) > 0 || (d.Profile == "flipr-v1" && (d.ExtraFeeParameter.Sign() != 0 || d.ExtraFeeKey != FliprMarketplaceKey)) {
		return nil, errors.New("invalid Flipr purchase parameters")
	}
	coins, assets, err := legacyInputValue(u)
	if err != nil {
		return nil, err
	}
	if len(assets) != 1 || assets[0].Unit != d.Policy+d.Name || !IsNFT(assets[0].Unit, assets[0].Quantity) {
		return nil, errors.New("Flipr buy requires exactly its datum NFT")
	}
	round := func(parameter *big.Int) *big.Int {
		n := new(big.Int).Mul(d.Price, parameter)
		if d.Profile == "flipr-v1" {
			return legacyCeil(n, big.NewInt(1000))
		}
		return n.Quo(n, big.NewInt(1000))
	}
	fixed := round(new(big.Int).Sub(big.NewInt(20), d.ExtraFeeParameter))
	extra := round(d.ExtraFeeParameter)
	royalty := round(d.RoyaltyParameter)
	minimum := round(new(big.Int).Sub(big.NewInt(980), d.RoyaltyParameter))
	aliased := new(big.Int)
	if d.Owner == FliprMarketplaceKey {
		aliased = legacyMax(aliased, fixed)
		fixed = new(big.Int)
	}
	if d.Owner == d.ExtraFeeKey {
		aliased = legacyMax(aliased, extra)
		extra = new(big.Int)
	}
	if d.Owner == d.RoyaltyKey {
		aliased = legacyMax(aliased, royalty)
		royalty = new(big.Int)
	}
	fee := new(big.Int).Add(fixed, extra)
	seller := legacyMax(aliased, legacyMax(minimum, new(big.Int).Sub(new(big.Int).Sub(d.Price, fee), royalty)))
	total := new(big.Int).Add(new(big.Int).Add(seller, fee), royalty)
	if seller.Sign() <= 0 || !seller.IsUint64() || !fee.IsUint64() || !royalty.IsUint64() || !total.IsUint64() {
		return nil, errors.New("Flipr seller proceeds must be positive")
	}
	address := func(k string) string { a, _ := FromKeys(k, "", "mainnet"); return a }
	payouts := []ForeignPayout{{Address: address(d.Owner), Lovelace: seller, Label: "Seller"}}
	if fixed.Sign() > 0 {
		payouts = append(payouts, ForeignPayout{Address: address(FliprMarketplaceKey), Lovelace: fixed, Label: "Venue fee"})
	}
	if extra.Sign() > 0 {
		payouts = append(payouts, ForeignPayout{Address: address(d.ExtraFeeKey), Lovelace: extra, Label: "Venue fee"})
	}
	if royalty.Sign() > 0 {
		payouts = append(payouts, ForeignPayout{Address: address(d.RoyaltyKey), Lovelace: royalty, Label: "Collection royalties"})
	}
	payouts = append(payouts, ForeignPayout{Address: address(d.Owner), Lovelace: new(big.Int).Set(coins), Label: "Source escrow returned to owner"})
	datum := fliprMarketDatum(d)
	// Both safeguards are mandatory in independent settlement: V1 does not check
	// its own NFT input; V2 does not authenticate a buyer or NFT destination.
	plan := &LegacyBuyPlan{Datum: datum, NominalPrice: new(big.Int).Set(d.Price), Price: total, ValidatorSellerMinimum: minimum, SellerLovelace: seller, RoyaltyLovelace: royalty, VenueFeeLovelace: fee, DepositLovelace: coins, Payouts: payouts, Redeemer: cbor.Tag{Number: 121, Content: []any{}}, RequiresSingleSigner: true, AggroFeeSignerCompatible: false, RequiresSingleScriptInput: true, ForbidsInlineDatums: true, ForbidsReferenceInputs: true}
	return &FliprBuyPlan{LegacyBuyPlan: plan, FixedVenueFeeLovelace: fixed, ExtraFeeLovelace: extra, ExtraFeeKey: d.ExtraFeeKey, RequiresSourceNFT: true, RequiresBuyerDelivery: true}, nil
}

func fliprMarketDatum(d *FliprPurchaseDatum) *LegacyMarketDatum {
	return &LegacyMarketDatum{Profile: d.Profile, Owner: d.Owner, Flipr: d, Sale: &LegacySale{Policy: d.Policy, Name: d.Name, Price: new(big.Int).Set(d.Price), FeeKey: FliprMarketplaceKey, FeeParameter: big.NewInt(20), RoyaltyKey: d.RoyaltyKey, RoyaltyParameter: new(big.Int).Set(d.RoyaltyParameter)}}
}

// PlanFliprPurchase authenticates the original mainnet hash datum before math.
// This does not enable a catalog action or approve a final transaction body.
func PlanFliprPurchase(u UTxO, network string) (*FliprBuyPlan, error) {
	profile, err := LegacyMarketProfileForAddress(u.Address, network)
	if err != nil {
		return nil, err
	}
	if (profile != "flipr-v1" && profile != "flipr-v2") || u.DatumType != "hash" {
		return nil, errors.New("Flipr purchase requires its exact mainnet hash-datum deployment")
	}
	raw, err := AuthenticatedDatum(u)
	if err != nil {
		return nil, err
	}
	datum, err := ParseFliprPurchaseDatum(raw, profile, network)
	if err != nil {
		return nil, err
	}
	return PlanFliprBuy(datum, u)
}
