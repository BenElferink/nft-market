package cardano

import (
	"encoding/hex"
	"errors"
	"math/big"
	"strings"

	"github.com/fxamacker/cbor/v2"
)

const LegacyGenesisV1Hash = "cb40e79f9719a8cccfecce30f77461f456b492e5307231e66157c925"
const LegacyGenesisV4Hash = "ddfe3afc2489187680a006800475d7781341793ab1432bf7fefb37bf"

// ParseGenesisRemainingDatum recognizes each exact version's strict ABI.
// Authentication of the deployment and original hash datum is a caller duty.
// V1's six fields are calibrated against the actual mainnet program; V4's
// eight-field program differs from the published V3 AST in one trace only.
func ParseGenesisRemainingDatum(raw any, profile, network string) (*LegacyMarketDatum, error) {
	if network != "mainnet" || (profile != "genesis-v1" && profile != "genesis-v4") {
		return nil, errors.New("unproven Genesis deployment")
	}
	v, err := Datum(raw)
	if err != nil {
		return nil, err
	}
	count := 8
	if profile == "genesis-v1" {
		count = 6
	}
	f, ok := legacyFields(v, 0, count)
	if !ok {
		return nil, errors.New("unsupported Genesis datum arity")
	}
	name, nameOK := legacyName(f[1])
	d := &LegacyMarketDatum{Profile: profile, Owner: hexField(f[3], 28), Sale: &LegacySale{Policy: hexField(f[0], 28), Name: name, Price: legacyNumber(f[2], false), FeeParameter: legacyNumber(f[4], false), FeeKey: hexField(f[5], 28), RoyaltyParameter: new(big.Int)}}
	if count == 8 {
		d.Sale.RoyaltyParameter = legacyNumber(f[6], true)
		d.Sale.RoyaltyKey = hexField(f[7], 28)
	}
	if !nameOK || d.Owner == "" || d.Sale.Policy == "" || d.Sale.Price == nil || d.Sale.FeeParameter == nil || d.Sale.FeeKey == "" || d.Sale.RoyaltyParameter == nil || (count == 8 && d.Sale.RoyaltyKey == "") {
		return nil, errors.New("unsupported Genesis datum fields")
	}
	return d, nil
}

func GenesisRemainingRedeemer(profile, action string) (any, error) {
	if profile != "genesis-v1" && profile != "genesis-v4" {
		return nil, errors.New("unproven Genesis deployment")
	}
	switch action {
	case "buy":
		return cbor.Tag{Number: 121, Content: []any{}}, nil
	case "cancel":
		return cbor.Tag{Number: 122, Content: []any{}}, nil
	default:
		return nil, errors.New("Genesis has no native offer branch")
	}
}

// PlanGenesisRemainingBuy returns all source ADA separately from economic
// payouts. One body signer/source, exact NFT delivery, native fee receipts,
// original datum witnesses and current ledger output minima remain required
// at the final-body boundary, even where the old program is more permissive.
func PlanGenesisRemainingBuy(d *LegacyMarketDatum, u UTxO) (*LegacyBuyPlan, error) {
	if d == nil || d.Sale == nil || (d.Profile != "genesis-v1" && d.Profile != "genesis-v4") {
		return nil, errors.New("unsupported Genesis purchase datum")
	}
	s := d.Sale
	six := d.Profile == "genesis-v1"
	name, nameErr := hex.DecodeString(s.Name)
	validKey := func(k string) bool { return Policy.MatchString(k) && k == strings.ToLower(k) }
	validNumber := func(n *big.Int, positive bool) bool { return n != nil && n.IsUint64() && (!positive || n.Sign() > 0) }
	if nameErr != nil || len(name) > 32 || s.Name != strings.ToLower(s.Name) || !validKey(d.Owner) || !validKey(s.Policy) || !validKey(s.FeeKey) || (!six && !validKey(s.RoyaltyKey)) || !validNumber(s.Price, true) || !validNumber(s.FeeParameter, true) || !validNumber(s.RoyaltyParameter, false) || (six && (s.RoyaltyKey != "" || s.RoyaltyParameter.Sign() != 0)) {
		return nil, errors.New("invalid Genesis purchase parameters")
	}
	coins, assets, err := legacyInputValue(u)
	if err != nil {
		return nil, err
	}
	if len(assets) != 1 || assets[0].Unit != s.Policy+s.Name || !IsNFT(assets[0].Unit, assets[0].Quantity) {
		return nil, errors.New("Genesis buy requires exactly its datum NFT")
	}
	fee := legacyMax(big.NewInt(1_000_000), new(big.Int).Quo(new(big.Int).Mul(s.Price, big.NewInt(10)), s.FeeParameter))
	royalty := new(big.Int)
	if s.RoyaltyParameter.Sign() > 0 {
		royalty = legacyMax(big.NewInt(1_000_000), new(big.Int).Quo(new(big.Int).Mul(s.Price, big.NewInt(10)), s.RoyaltyParameter))
	}
	minimum := new(big.Int).Set(s.Price)
	if d.Owner != s.FeeKey {
		minimum.Sub(minimum, fee)
	}
	if d.Owner != s.RoyaltyKey {
		minimum.Sub(minimum, royalty)
	}
	minimum = legacyMax(big.NewInt(1_000_000), minimum)
	if six && d.Owner == s.FeeKey {
		minimum = legacyMax(big.NewInt(2_000_000), minimum)
	}
	aliasMinimum := new(big.Int)
	if d.Owner == s.FeeKey {
		aliasMinimum = legacyMax(aliasMinimum, fee)
		fee = new(big.Int)
	}
	if d.Owner == s.RoyaltyKey {
		aliasMinimum = legacyMax(aliasMinimum, royalty)
		royalty = new(big.Int)
	}
	seller := legacyMax(aliasMinimum, legacyMax(minimum, new(big.Int).Sub(new(big.Int).Sub(s.Price, fee), royalty)))
	total := new(big.Int).Add(new(big.Int).Add(seller, fee), royalty)
	if seller.Sign() <= 0 || !seller.IsUint64() || !fee.IsUint64() || !royalty.IsUint64() || !total.IsUint64() {
		return nil, errors.New("Genesis proceeds must be supported positive ADA")
	}
	address := func(k string) string { a, _ := FromKeys(k, "", "mainnet"); return a }
	payouts := []ForeignPayout{{Address: address(d.Owner), Lovelace: seller, Label: "Seller"}}
	if fee.Sign() > 0 {
		payouts = append(payouts, ForeignPayout{Address: address(s.FeeKey), Lovelace: fee, Label: "Venue fee"})
	}
	if royalty.Sign() > 0 {
		payouts = append(payouts, ForeignPayout{Address: address(s.RoyaltyKey), Lovelace: royalty, Label: "Collection royalties"})
	}
	payouts = append(payouts, ForeignPayout{Address: address(d.Owner), Lovelace: new(big.Int).Set(coins), Label: "Source escrow returned to owner"})
	redeemer, _ := GenesisRemainingRedeemer(d.Profile, "buy")
	return &LegacyBuyPlan{Datum: d, NominalPrice: new(big.Int).Set(s.Price), Price: total, ValidatorSellerMinimum: minimum, SellerLovelace: seller, VenueFeeLovelace: fee, RoyaltyLovelace: royalty, DepositLovelace: coins, Payouts: payouts, Redeemer: redeemer, RequiresSingleSigner: true, AggroFeeSignerCompatible: false, RequiresSingleScriptInput: true, ForbidsInlineDatums: true, ForbidsReferenceInputs: true}, nil
}
