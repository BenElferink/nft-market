package cardano

// Versioned Plutus V1 protocol facts. This module never enables a registry
// capability. See legacy-deployments.json and the independently executed vectors.

import (
	"encoding/hex"
	"errors"
	"math/big"
	"strings"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/fxamacker/cbor/v2"
)

const LegacyJPGOffersHash = "a55f409501bf65805bb0dc76f6f9ae90b61e19ed870bc00256813608"
const LegacyGenesisV3Hash = "85a51b82cf24be7053565d6189dbda829f16c9c1ebf1ce506965d54a"
const LegacyCNFTV2Hash = "483788748bd6129043bfc87fba9c0b5bc7e49b892efdc9dd783e3285"
const LegacyCNFTV3Hash = "cb08fd2cf22dc45b23a7ff9c03468d94c93133606ba2abfdc833a76a"
const LegacyFliprV1Hash = "ac036d365ea5d81f7cfbffc067a7c519041c79e47b68b0b883b7bd11"
const LegacyFliprV2Hash = "f16f90ccb2795b16c55e59898203b5126c506c729207192c9760e18d"

var legacyMarketHashes = map[string]string{
	"jpg-legacy-buysell": LegacyJPGScriptHash,
	"jpg-legacy-offers":  LegacyJPGOffersHash,
	"genesis-v3":         LegacyGenesisV3Hash,
	"cnft-v2":            LegacyCNFTV2Hash,
	"cnft-v3-direct":     LegacyCNFTV3Hash,
	"flipr-v1":           LegacyFliprV1Hash,
	"flipr-v2":           LegacyFliprV2Hash,
}

type LegacySale struct {
	Policy, Name, FeeKey, RoyaltyKey      string
	Price, FeeParameter, RoyaltyParameter *big.Int
}
type LegacyMarketDatum struct {
	Profile, Owner string
	Sale           *LegacySale
}
type LegacyRecoveryPlan struct {
	Datum                                           *LegacyMarketDatum
	RefundAddress                                   string
	InputLovelace                                   *big.Int
	InputAssets                                     []Asset
	Redeemer                                        any
	RequiresOwnerInput                              bool
	RequiresSingleSigner, RequiresSingleScriptInput bool
	ForbidsInlineDatums, ForbidsReferenceInputs     bool
	Migration                                       string
}
type LegacyBuyPlan struct {
	Datum                                                              *LegacyMarketDatum
	NominalPrice, Price, ValidatorSellerMinimum                        *big.Int
	SellerLovelace, RoyaltyLovelace, VenueFeeLovelace, DepositLovelace *big.Int
	Payouts                                                            []ForeignPayout
	Redeemer                                                           any
	RequiresSingleSigner                                               bool
	AggroFeeSignerCompatible                                           bool
}

func legacyFields(v any, index uint64, count int) ([]any, bool) {
	i, f, ok := Constr(v)
	if !ok {
		// Older builders encoded even small constructors using general tag
		// 102. Decode its semantics here without changing authenticated bytes.
		if tag, tagged := v.(cbor.Tag); tagged && tag.Number == 102 {
			if outer, valid := tag.Content.([]any); valid && len(outer) == 2 {
				if n := integer(outer[0]); n != nil && n.IsUint64() {
					i = n.Uint64()
					f, ok = outer[1].([]any)
				}
			}
		}
	}
	return f, ok && i == index && len(f) == count
}
func legacyNumber(v any, zero bool) *big.Int {
	n := integer(v)
	if n == nil || !n.IsUint64() || (!zero && n.Sign() == 0) {
		return nil
	}
	return n
}
func legacyName(v any) (string, bool) {
	b, ok := v.([]byte)
	if !ok || len(b) > 32 {
		return "", false
	}
	return hex.EncodeToString(b), true
}
func legacyValue(v any) bool {
	m, ok := dataMap(v)
	if !ok || len(m) > 64 {
		return false
	}
	for p, raw := range m {
		policy, ok := bytesKey(p)
		if !ok || (len(policy) != 0 && len(policy) != 28) {
			return false
		}
		tokens, ok := dataMap(raw)
		if !ok || len(tokens) == 0 || len(tokens) > 64 {
			return false
		}
		for n, amount := range tokens {
			name, ok := bytesKey(n)
			if !ok || len(name) > 32 || (len(policy) == 0 && len(name) != 0) || legacyNumber(amount, true) == nil {
				return false
			}
		}
	}
	return true
}
func legacyOption(v any, valid func(any) bool) bool {
	if _, ok := legacyFields(v, 1, 0); ok {
		return true
	}
	f, ok := legacyFields(v, 0, 1)
	return ok && valid(f[0])
}

// ParseLegacyMarketDatum authenticates the ABI only. Callers must separately
// authenticate the raw datum hash and exact deployment before trusting it.
func ParseLegacyMarketDatum(raw any, profile, network string) (*LegacyMarketDatum, error) {
	if network != "mainnet" || legacyMarketHashes[profile] == "" {
		return nil, errors.New("unproven legacy deployment")
	}
	v, err := Datum(raw)
	if err != nil {
		return nil, err
	}
	bad := errors.New("unsupported legacy datum form")
	result := &LegacyMarketDatum{Profile: profile}
	switch profile {
	case "flipr-v1", "flipr-v2":
		count := 6
		if profile == "flipr-v2" {
			count = 10
		}
		f, ok := legacyFields(v, 0, count)
		if !ok {
			return nil, bad
		}
		result.Owner = hexField(f[0], 28)
		royalty := legacyNumber(f[5], true)
		if result.Owner == "" || legacyNumber(f[1], false) == nil || hexField(f[2], 28) == "" || hexField(f[4], 28) == "" || royalty == nil || royalty.Cmp(big.NewInt(1000)) > 0 {
			return nil, bad
		}
		if _, ok := legacyName(f[3]); !ok {
			return nil, bad
		}
		if profile == "flipr-v2" {
			paymentPolicy, ok := f[6].([]byte)
			if !ok || (len(paymentPolicy) != 0 && len(paymentPolicy) != 28) {
				return nil, bad
			}
			paymentName, ok := legacyName(f[7])
			if !ok || (len(paymentPolicy) == 0 && paymentName != "") || hexField(f[8], 28) == "" || legacyNumber(f[9], true) == nil {
				return nil, bad
			}
		}
	case "jpg-legacy-buysell", "genesis-v3":
		jpg := profile == "jpg-legacy-buysell"
		count := 8
		if jpg {
			count = 6
		}
		f, ok := legacyFields(v, 0, count)
		if !ok {
			return nil, bad
		}
		ownerIndex, priceIndex, policyIndex, nameIndex, royaltyKeyIndex, royaltyIndex := 3, 2, 0, 1, 7, 6
		if jpg {
			ownerIndex, priceIndex, policyIndex, nameIndex, royaltyKeyIndex, royaltyIndex = 0, 1, 2, 3, 4, 5
		}
		result.Owner = hexField(f[ownerIndex], 28)
		name, nameOK := legacyName(f[nameIndex])
		sale := &LegacySale{Policy: hexField(f[policyIndex], 28), Name: name, Price: legacyNumber(f[priceIndex], false), RoyaltyKey: hexField(f[royaltyKeyIndex], 28), RoyaltyParameter: legacyNumber(f[royaltyIndex], true)}
		if jpg {
			sale.FeeKey, sale.FeeParameter = LegacyJPGMarketplaceKey, big.NewInt(20)
		} else {
			sale.FeeKey, sale.FeeParameter = hexField(f[5], 28), legacyNumber(f[4], false)
		}
		if result.Owner == "" || !nameOK || sale.Policy == "" || sale.Price == nil || sale.RoyaltyKey == "" || sale.RoyaltyParameter == nil || (jpg && sale.RoyaltyParameter.Cmp(big.NewInt(1000)) > 0) || sale.FeeKey == "" || sale.FeeParameter == nil {
			return nil, bad
		}
		result.Sale = sale
	case "jpg-legacy-offers":
		f, ok := legacyFields(v, 0, 2)
		if !ok {
			return nil, bad
		}
		result.Owner = hexField(f[0], 28)
		payouts, ok := f[1].([]any)
		if result.Owner == "" || !ok || len(payouts) == 0 || len(payouts) > 32 {
			return nil, bad
		}
		for _, payout := range payouts {
			p, ok := legacyFields(payout, 0, 2)
			if !ok {
				return nil, bad
			}
			// Match the browser's supported key/script stake forms; pointer
			// addresses cannot be represented losslessly by its current SDK.
			address, ok := legacyFields(p[0], 0, 2)
			if !ok {
				return nil, bad
			}
			if stake, some := legacyFields(address[1], 0, 1); some {
				if _, ok := legacyFields(stake[0], 0, 1); !ok {
					return nil, bad
				}
			}
			if _, err := DecodePlutusMarketAddress(p[0], network); err != nil {
				return nil, bad
			}
			if _, err := DecodeJPGExpectedValue(p[1]); err != nil {
				return nil, bad
			}
		}
	case "cnft-v2":
		f, ok := legacyFields(v, 0, 4)
		if !ok {
			return nil, bad
		}
		result.Owner = hexField(f[0], 28)
		price, priceOK := legacyFields(f[2], 0, 2)
		if result.Owner == "" || hexField(f[1], 28) == "" || !priceOK {
			return nil, bad
		}
		royalty := legacyNumber(price[1], true)
		if legacyNumber(price[0], false) == nil || royalty == nil || royalty.Cmp(big.NewInt(1000)) > 0 {
			return nil, bad
		}
		// Only the historically observed Nothing form is currently proven.
		if _, ok := legacyFields(f[3], 1, 0); !ok {
			return nil, bad
		}
	case "cnft-v3-direct":
		f, ok := legacyFields(v, 0, 8)
		if !ok {
			return nil, bad
		}
		result.Owner = hexField(f[0], 28)
		payouts, ok := f[1].([]any)
		if result.Owner == "" || !ok || len(payouts) == 0 || len(payouts) > 32 {
			return nil, bad
		}
		for _, payout := range payouts {
			p, ok := legacyFields(payout, 0, 2)
			if !ok || hexField(p[0], 28) == "" || !legacyValue(p[1]) {
				return nil, bad
			}
		}
		if !legacyOption(f[2], func(v any) bool {
			close, ok := legacyFields(v, 0, 3)
			return ok && legacyOption(close[0], func(v any) bool { return legacyNumber(v, true) != nil }) && legacyOption(close[1], func(v any) bool { return hexField(v, 28) != "" }) && legacyValue(close[2])
		}) {
			return nil, bad
		}
		if _, ok := legacyName(f[3]); !ok {
			return nil, bad
		}
		if _, ok := legacyName(f[5]); !ok {
			return nil, bad
		}
		if hexField(f[4], 28) == "" || hexField(f[6], 28) == "" || hexField(f[7], 28) == "" {
			return nil, bad
		}
	}
	return result, nil
}

func LegacyMarketProfileForAddress(address, network string) (string, error) {
	if network != "mainnet" {
		return "", errors.New("legacy deployments are mainnet only")
	}
	a, err := Address(address, network, false)
	if err != nil {
		return "", err
	}
	hash, ok := a.PayloadPayload().(common.AddressPayloadScriptHash)
	if !ok {
		return "", errors.New("legacy source requires a script payment credential")
	}
	for profile, expected := range legacyMarketHashes {
		if hash.Hash.String() == expected {
			return profile, nil
		}
	}
	return "", errors.New("unproven legacy script")
}
func LegacyMarketRedeemer(profile, action string) (any, error) {
	if legacyMarketHashes[profile] == "" {
		return nil, errors.New("unproven legacy deployment")
	}
	if action == "buy" {
		if profile != "jpg-legacy-buysell" && profile != "genesis-v3" {
			return nil, errors.New("legacy buy remains unverified")
		}
		return cbor.Tag{Number: 121, Content: []any{}}, nil
	}
	if action != "cancel" {
		return nil, errors.New("unsupported legacy action")
	}
	index := uint64(121)
	if profile == "jpg-legacy-buysell" || profile == "genesis-v3" || profile == "flipr-v1" || profile == "flipr-v2" {
		index++
	}
	return cbor.Tag{Number: index, Content: []any{}}, nil
}
func legacyInputValue(u UTxO) (*big.Int, []Asset, error) {
	coins, ok := new(big.Int).SetString(u.Lovelace, 10)
	if !ok || !Decimal.MatchString(u.Lovelace) || coins.Sign() <= 0 || !coins.IsUint64() || len(u.Assets) > 64 {
		return nil, nil, errors.New("invalid legacy source value")
	}
	assets := append([]Asset{}, u.Assets...)
	seen := map[string]bool{}
	for _, asset := range assets {
		quantity, ok := new(big.Int).SetString(asset.Quantity, 10)
		if !Unit.MatchString(asset.Unit) || asset.Unit != strings.ToLower(asset.Unit) || !Decimal.MatchString(asset.Quantity) || strings.HasPrefix(asset.Quantity, "0") || !ok || quantity.Sign() <= 0 || !quantity.IsUint64() || seen[asset.Unit] {
			return nil, nil, errors.New("invalid or duplicate legacy source asset")
		}
		seen[asset.Unit] = true
	}
	return coins, assets, nil
}

func DecodeLegacyMarket(u UTxO, network string) (*LegacyMarketDatum, error) {
	profile, err := LegacyMarketProfileForAddress(u.Address, network)
	if err != nil {
		return nil, err
	}
	if u.DatumType != "hash" || !Hash.MatchString(u.DatumHash) {
		return nil, errors.New("legacy source requires its original hash datum")
	}
	v, err := AuthenticatedDatum(u)
	if err != nil {
		return nil, err
	}
	return ParseLegacyMarketDatum(v, profile, network)
}

// LegacyMarketAskPrice quotes only single-NFT ADA asks. Flexible DirectSale
// offers and Flipr token-priced swaps are not interpreted as lovelace listings.
func LegacyMarketAskPrice(u UTxO, network string) (*big.Int, error) {
	datum, err := DecodeLegacyMarket(u, network)
	if err != nil {
		return nil, err
	}
	asset, err := oneMarketNFT(u)
	if err != nil {
		return nil, err
	}
	if datum.Sale != nil {
		if asset.Unit != datum.Sale.Policy+datum.Sale.Name {
			return nil, errors.New("legacy datum NFT differs from source")
		}
		return new(big.Int).Set(datum.Sale.Price), nil
	}
	v, err := AuthenticatedDatum(u)
	if err != nil {
		return nil, err
	}
	if datum.Profile == "jpg-legacy-offers" {
		order, err := parseJPGV2(u, network)
		if err != nil || order.Kind != "ask" {
			return nil, errors.New("legacy JPG output is not an ADA ask")
		}
		return new(big.Int).Set(order.Price), nil
	}
	if datum.Profile == "flipr-v1" || datum.Profile == "flipr-v2" {
		count := 6
		if datum.Profile == "flipr-v2" {
			count = 10
		}
		f, _ := legacyFields(v, 0, count)
		if hexField(f[2], 28)+hexField(f[3], -1) != asset.Unit {
			return nil, errors.New("Flipr datum NFT differs from source")
		}
		if datum.Profile == "flipr-v2" {
			if policy, _ := f[6].([]byte); len(policy) != 0 {
				return nil, errors.New("token-priced Flipr order is recovery-only")
			}
		}
		return legacyNumber(f[1], false), nil
	}
	if datum.Profile == "cnft-v2" {
		f, _ := legacyFields(v, 0, 4)
		price, _ := legacyFields(f[2], 0, 2)
		return legacyNumber(price[0], false), nil
	}
	f, _ := legacyFields(v, 0, 8)
	payouts := f[1].([]any)
	price := new(big.Int)
	ownerPaid := false
	for _, payout := range payouts {
		p, _ := legacyFields(payout, 0, 2)
		value, _ := dataMap(p[1])
		for key, raw := range value {
			policy, _ := bytesKey(key)
			if len(policy) != 0 {
				return nil, errors.New("CNFT DirectSale offer or token swap is recovery-only")
			}
			tokens, _ := dataMap(raw)
			for _, amount := range tokens {
				n := legacyNumber(amount, true)
				price.Add(price, n)
				if hexField(p[0], 28) == datum.Owner && n.Sign() > 0 {
					ownerPaid = true
				}
			}
		}
	}
	if !ownerPaid || price.Sign() <= 0 || !price.IsUint64() {
		return nil, errors.New("CNFT DirectSale output is not an ADA ask")
	}
	return price, nil
}

// The entire source value returns to the owner's full wallet address. Fees and
// minimum-output increases require additional ordinary wallet funding.
func PlanLegacyRecovery(u UTxO, network, ownerAddress string) (*LegacyRecoveryPlan, error) {
	datum, err := DecodeLegacyMarket(u, network)
	if err != nil {
		return nil, err
	}
	a, err := Address(ownerAddress, network, true)
	if err != nil {
		return nil, err
	}
	key, ok := a.PayloadPayload().(common.AddressPayloadKeyHash)
	if !ok || key.Hash.String() != datum.Owner {
		return nil, errors.New("legacy recovery must return to its owner")
	}
	coins, assets, err := legacyInputValue(u)
	if err != nil {
		return nil, err
	}
	redeemer, err := LegacyMarketRedeemer(datum.Profile, "cancel")
	if err != nil {
		return nil, err
	}
	return &LegacyRecoveryPlan{Datum: datum, RefundAddress: ownerAddress, InputLovelace: coins, InputAssets: assets, Redeemer: redeemer, RequiresOwnerInput: datum.Profile == "cnft-v2", RequiresSingleSigner: true, RequiresSingleScriptInput: true, ForbidsInlineDatums: true, ForbidsReferenceInputs: true, Migration: "two-step"}, nil
}

func legacyMax(x, y *big.Int) *big.Int {
	if x.Cmp(y) > 0 {
		return new(big.Int).Set(x)
	}
	return new(big.Int).Set(y)
}
func legacyCeil(n, d *big.Int) *big.Int {
	if n.Sign() < 0 {
		return new(big.Int).Quo(n, d)
	}
	return new(big.Int).Quo(new(big.Int).Add(n, new(big.Int).Sub(d, big.NewInt(1))), d)
}

// Pure arithmetic for deployed-program proofs. Charged Aggro buys currently
// require a second authorizer signer and cannot satisfy these one-signer buys.
// Aliased recipients deliberately remain recovery-only.
func PlanLegacyBuy(datum *LegacyMarketDatum, u UTxO) (*LegacyBuyPlan, error) {
	if datum == nil || datum.Sale == nil || (datum.Profile != "jpg-legacy-buysell" && datum.Profile != "genesis-v3") {
		return nil, errors.New("legacy ADA buy remains unverified")
	}
	sale := datum.Sale
	coins, assets, err := legacyInputValue(u)
	if err != nil {
		return nil, err
	}
	if len(assets) != 1 || assets[0].Unit != sale.Policy+sale.Name || !IsNFT(assets[0].Unit, assets[0].Quantity) {
		return nil, errors.New("legacy buy requires exactly its datum NFT")
	}
	if datum.Owner == sale.FeeKey || datum.Owner == sale.RoyaltyKey || sale.FeeKey == sale.RoyaltyKey {
		return nil, errors.New("legacy buy recipient aliases remain recovery-only")
	}
	if sale.Price == nil || sale.Price.Sign() <= 0 || !sale.Price.IsUint64() || sale.FeeParameter == nil || sale.FeeParameter.Sign() <= 0 || sale.RoyaltyParameter == nil || sale.RoyaltyParameter.Sign() < 0 {
		return nil, errors.New("invalid legacy buy parameters")
	}
	fee, royalty, minimum := new(big.Int), new(big.Int), new(big.Int)
	if datum.Profile == "jpg-legacy-buysell" {
		feeNumerator := legacyMax(big.NewInt(1_000_000_000), new(big.Int).Mul(sale.Price, big.NewInt(20)))
		royaltyNumerator := legacyMax(big.NewInt(1_000_000_000), new(big.Int).Mul(sale.Price, sale.RoyaltyParameter))
		fee = legacyCeil(feeNumerator, big.NewInt(1000))
		if sale.RoyaltyParameter.Sign() > 0 {
			royalty = legacyCeil(royaltyNumerator, big.NewInt(1000))
		}
		n := new(big.Int).Sub(new(big.Int).Sub(new(big.Int).Mul(sale.Price, big.NewInt(1000)), feeNumerator), royaltyNumerator)
		minimum = legacyMax(new(big.Int), legacyCeil(n, big.NewInt(1000)))
	} else {
		fee = legacyMax(big.NewInt(1_000_000), new(big.Int).Quo(new(big.Int).Mul(sale.Price, big.NewInt(10)), sale.FeeParameter))
		if sale.RoyaltyParameter.Sign() > 0 {
			royalty = legacyMax(big.NewInt(1_000_000), new(big.Int).Quo(new(big.Int).Mul(sale.Price, big.NewInt(10)), sale.RoyaltyParameter))
		}
		minimum = legacyMax(big.NewInt(1_000_000), new(big.Int).Sub(new(big.Int).Sub(sale.Price, fee), royalty))
	}
	seller := legacyMax(minimum, new(big.Int).Sub(new(big.Int).Sub(sale.Price, fee), royalty))
	if seller.Sign() <= 0 {
		return nil, errors.New("legacy seller proceeds must be positive")
	}
	address := func(key string) string { a, _ := FromKeys(key, "", "mainnet"); return a }
	payouts := []ForeignPayout{{Address: address(datum.Owner), Lovelace: seller, Label: "Seller"}, {Address: address(sale.FeeKey), Lovelace: fee, Label: "Venue fee"}}
	if royalty.Sign() > 0 {
		payouts = append(payouts, ForeignPayout{Address: address(sale.RoyaltyKey), Lovelace: royalty, Label: "Collection royalties"})
	}
	payouts = append(payouts, ForeignPayout{Address: address(datum.Owner), Lovelace: new(big.Int).Set(coins), Label: "Source escrow returned to owner"})
	redeemer, _ := LegacyMarketRedeemer(datum.Profile, "buy")
	return &LegacyBuyPlan{Datum: datum, NominalPrice: new(big.Int).Set(sale.Price), Price: new(big.Int).Add(new(big.Int).Add(seller, fee), royalty), ValidatorSellerMinimum: minimum, SellerLovelace: seller, RoyaltyLovelace: royalty, VenueFeeLovelace: fee, DepositLovelace: coins, Payouts: payouts, Redeemer: redeemer, RequiresSingleSigner: true, AggroFeeSignerCompatible: false}, nil
}
