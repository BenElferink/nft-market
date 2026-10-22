package cardano

import (
	"encoding/hex"
	"errors"
	"math/big"
	"strings"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/fxamacker/cbor/v2"
)

type FliprNativeDatum struct {
	Owner, Policy, Name, PaymentPolicy, PaymentName, RoyaltyKey, ExtraFeeKey string
	Quantity, RoyaltyParameter, ExtraFeeParameter                            *big.Int
}
type FliprNativePayout struct {
	Address  string
	Lovelace *big.Int
	Assets   []Asset
	Label    string
}
type FliprNativeBuyPlan struct {
	Datum                                                                                                                                                      *FliprNativeDatum
	Source                                                                                                                                                     Ref
	RequiredSigner, BuyerAddress                                                                                                                               string
	NativePrice                                                                                                                                                *NativePrice
	PriceLovelace, NominalQuantity, Quantity, ValidatorSellerMinimum, SellerQuantity, RoyaltyQuantity, FixedVenueFeeQuantity, ExtraFeeQuantity                 *big.Int
	SourceLovelace, NFTDepositLovelace, FundingLovelace                                                                                                        *big.Int
	PriceAssets                                                                                                                                                []Asset
	Payouts                                                                                                                                                    []FliprNativePayout
	Redeemer                                                                                                                                                   any
	Receipt                                                                                                                                                    *LegacyFeeReceipt
	RequiresSingleSigner, RequiresSingleScriptInput, ForbidsInlineDatums, ForbidsReferenceInputs, RequiresSourceNFT, RequiresBuyerDelivery, RequiresFeeReceipt bool
	AggroFeeSignerCompatible                                                                                                                                   bool
}

// Only the exact v2 token-price ABI is admitted; the raw quantity is never an
// ADA price. Common datum validation reuses the separately pinned ADA parser.
func ParseFliprNativeDatum(raw any, network string) (*FliprNativeDatum, error) {
	if network != "mainnet" {
		return nil, errors.New("unproven Flipr native deployment")
	}
	v, err := Datum(raw)
	if err != nil {
		return nil, err
	}
	fields, ok := legacyFields(v, 0, 10)
	if !ok {
		return nil, errors.New("unsupported Flipr native datum")
	}
	policy, pOK := fields[6].([]byte)
	name, nOK := fields[7].([]byte)
	if !pOK || len(policy) != 28 || !nOK || len(name) > 32 {
		return nil, errors.New("Flipr native payment requires an exact policy/name")
	}
	copied := append([]any{}, fields...)
	copied[6], copied[7] = []byte{}, []byte{}
	common, err := ParseFliprPurchaseDatum(cbor.Tag{Number: 121, Content: copied}, "flipr-v2", network)
	if err != nil {
		return nil, err
	}
	return &FliprNativeDatum{Owner: common.Owner, Policy: common.Policy, Name: common.Name, PaymentPolicy: hex.EncodeToString(policy), PaymentName: hex.EncodeToString(name), Quantity: new(big.Int).Set(common.Price), RoyaltyKey: common.RoyaltyKey, RoyaltyParameter: new(big.Int).Set(common.RoyaltyParameter), ExtraFeeKey: common.ExtraFeeKey, ExtraFeeParameter: new(big.Int).Set(common.ExtraFeeParameter)}, nil
}

func PlanFliprNativeBuy(d *FliprNativeDatum, u UTxO, buyerAddress, network string) (*FliprNativeBuyPlan, error) {
	validKey := func(value string) bool { return Policy.MatchString(value) && value == strings.ToLower(value) }
	validName := func(value string) bool {
		decoded, err := hex.DecodeString(value)
		return err == nil && len(decoded) <= 32 && value == strings.ToLower(value)
	}
	validNumber := func(value *big.Int, zero bool) bool {
		return value != nil && value.IsUint64() && (zero || value.Sign() > 0)
	}
	if network != "mainnet" || d == nil || !validKey(d.Owner) || !validKey(d.Policy) || !validKey(d.PaymentPolicy) || !validKey(d.RoyaltyKey) || !validKey(d.ExtraFeeKey) || !validName(d.Name) || !validName(d.PaymentName) || !validNumber(d.Quantity, false) || !validNumber(d.RoyaltyParameter, true) || d.RoyaltyParameter.Cmp(big.NewInt(980)) > 0 || !validNumber(d.ExtraFeeParameter, true) || d.ExtraFeeParameter.Cmp(big.NewInt(20)) > 0 || !Hash.MatchString(u.Ref.TxHash) || u.Ref.TxHash != strings.ToLower(u.Ref.TxHash) || u.Ref.Index > 65535 {
		return nil, errors.New("invalid Flipr native purchase terms")
	}
	coins, assets, err := legacyInputValue(u)
	if err != nil {
		return nil, err
	}
	if len(assets) != 1 || assets[0].Unit != d.Policy+d.Name || !IsNFT(assets[0].Unit, assets[0].Quantity) {
		return nil, errors.New("Flipr native buy requires exactly its source NFT")
	}
	buyer, err := Address(buyerAddress, network, true)
	if err != nil {
		return nil, err
	}
	signer := buyer.PaymentKeyHash().String()
	if signer == d.Owner {
		return nil, errors.New("Flipr owners cannot buy their own listing")
	}
	floor := func(parameter *big.Int) *big.Int {
		return new(big.Int).Quo(new(big.Int).Mul(d.Quantity, parameter), big.NewInt(1000))
	}
	fixed, extra, royalty := floor(new(big.Int).Sub(big.NewInt(20), d.ExtraFeeParameter)), floor(d.ExtraFeeParameter), floor(d.RoyaltyParameter)
	minimum := floor(new(big.Int).Sub(big.NewInt(980), d.RoyaltyParameter))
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
	residual := new(big.Int).Sub(d.Quantity, new(big.Int).Add(new(big.Int).Add(fixed, extra), royalty))
	seller := legacyMax(aliased, legacyMax(minimum, residual))
	quantity := new(big.Int).Add(new(big.Int).Add(new(big.Int).Add(seller, fixed), extra), royalty)
	if seller.Sign() < 0 || !seller.IsUint64() || !quantity.IsUint64() {
		return nil, errors.New("Flipr native payout exceeds ledger range")
	}
	p := &FliprNativeBuyPlan{Datum: d, Source: u.Ref, RequiredSigner: signer, BuyerAddress: buyerAddress, NativePrice: &NativePrice{PolicyID: d.PaymentPolicy, Name: d.PaymentName, Quantity: d.Quantity.String()}, PriceLovelace: new(big.Int), NominalQuantity: new(big.Int).Set(d.Quantity), Quantity: quantity, ValidatorSellerMinimum: minimum, SellerQuantity: seller, RoyaltyQuantity: royalty, FixedVenueFeeQuantity: fixed, ExtraFeeQuantity: extra, SourceLovelace: coins, NFTDepositLovelace: new(big.Int), FundingLovelace: new(big.Int), PriceAssets: []Asset{{Unit: d.PaymentPolicy + d.PaymentName, Quantity: quantity.String()}}, Redeemer: cbor.Tag{Number: 121, Content: []any{}}, RequiresSingleSigner: true, RequiresSingleScriptInput: true, ForbidsInlineDatums: true, ForbidsReferenceInputs: true, RequiresSourceNFT: true, RequiresBuyerDelivery: true, RequiresFeeReceipt: true}
	pay := func(key string, value *big.Int, label string) {
		if value.Sign() == 0 {
			return
		}
		address, _ := FromKeys(key, "", network)
		p.Payouts = append(p.Payouts, FliprNativePayout{Address: address, Lovelace: new(big.Int), Assets: []Asset{{Unit: d.PaymentPolicy + d.PaymentName, Quantity: value.String()}}, Label: label})
	}
	pay(d.Owner, seller, "Seller")
	pay(FliprMarketplaceKey, fixed, "Venue fee")
	pay(d.ExtraFeeKey, extra, "Venue fee")
	pay(d.RoyaltyKey, royalty, "Collection royalties")
	owner, _ := FromKeys(d.Owner, "", network)
	p.Payouts = append(p.Payouts, FliprNativePayout{Address: owner, Lovelace: new(big.Int).Set(coins), Label: "Source escrow returned to owner"}, FliprNativePayout{Address: buyerAddress, Lovelace: new(big.Int), Assets: []Asset{{Unit: d.Policy + d.Name, Quantity: "1"}}, Label: "NFT delivery"})
	return p, nil
}

// AuthenticateFliprNativeOrder supports indexing without inventing a buyer.
func AuthenticateFliprNativeOrder(u UTxO, network string) (*FliprNativeDatum, error) {
	profile, err := LegacyMarketProfileForAddress(u.Address, network)
	if err != nil {
		return nil, err
	}
	if profile != "flipr-v2" || u.DatumType != "hash" {
		return nil, errors.New("Flipr native purchase requires its exact mainnet hash-datum deployment")
	}
	raw, err := AuthenticatedDatum(u)
	if err != nil {
		return nil, err
	}
	d, err := ParseFliprNativeDatum(raw, network)
	if err != nil {
		return nil, err
	}
	_, assets, err := legacyInputValue(u)
	if err != nil {
		return nil, err
	}
	if len(assets) != 1 || assets[0].Unit != d.Policy+d.Name || !IsNFT(assets[0].Unit, assets[0].Quantity) {
		return nil, errors.New("Flipr native buy requires exactly its source NFT")
	}
	return d, nil
}
func PlanFliprNativePurchase(u UTxO, buyerAddress, network string) (*FliprNativeBuyPlan, error) {
	d, err := AuthenticateFliprNativeOrder(u, network)
	if err != nil {
		return nil, err
	}
	return PlanFliprNativeBuy(d, u, buyerAddress, network)
}

func fliprNativeMinimum(output FliprNativePayout, rate *big.Int) (*big.Int, error) {
	address, err := common.NewAddress(output.Address)
	if err != nil {
		return nil, err
	}
	addressBytes, err := address.Bytes()
	if err != nil {
		return nil, err
	}
	candidate := new(big.Int).Set(output.Lovelace)
	for range 8 {
		if !candidate.IsUint64() {
			return nil, errors.New("Flipr native output ADA exceeds ledger range")
		}
		var amount any = candidate.Uint64()
		if len(output.Assets) > 0 {
			multi := map[cbor.ByteString]map[cbor.ByteString]*big.Int{}
			for _, asset := range output.Assets {
				if !Unit.MatchString(asset.Unit) || len(asset.Unit) < 56 {
					return nil, errors.New("invalid Flipr output asset")
				}
				q, ok := new(big.Int).SetString(asset.Quantity, 10)
				if !ok || q.Sign() <= 0 || !q.IsUint64() {
					return nil, errors.New("invalid Flipr output quantity")
				}
				policy, _ := hex.DecodeString(asset.Unit[:56])
				name, _ := hex.DecodeString(asset.Unit[56:])
				pk, nk := cbor.ByteString(policy), cbor.ByteString(name)
				if multi[pk] == nil {
					multi[pk] = map[cbor.ByteString]*big.Int{}
				}
				if multi[pk][nk] != nil {
					return nil, errors.New("duplicate Flipr output asset")
				}
				multi[pk][nk] = q
			}
			amount = []any{candidate.Uint64(), multi}
		}
		raw, err := Encode([]any{addressBytes, amount})
		if err != nil {
			return nil, err
		}
		minimum := new(big.Int).Mul(rate, big.NewInt(int64(160+len(raw))))
		if candidate.Cmp(minimum) >= 0 {
			return candidate, nil
		}
		candidate = minimum
	}
	return nil, errors.New("Flipr native output minimum did not converge")
}

// NormalizeFliprNativeBuy adds each actual output's ADA minimum and the exact
// native fee authorization receipt, retaining raw priceAssets independently.
func NormalizeFliprNativeBuy(source *FliprNativeBuyPlan, coinsPerUtxoByte, authorizationKey string) (*FliprNativeBuyPlan, error) {
	if source != nil && source.Receipt != nil {
		return nil, errors.New("regenerate pure Flipr native plan before current minima")
	}
	if source != nil && authorizationKey == source.RequiredSigner {
		return nil, errors.New("private fee authorization key cannot be the buyer signatory")
	}
	if source == nil || source.SourceLovelace == nil {
		return nil, errors.New("Flipr native plan missing")
	}
	rate, ok := new(big.Int).SetString(coinsPerUtxoByte, 10)
	if !ok || rate.Sign() <= 0 {
		return nil, errors.New("current minimum UTxO cost unavailable")
	}
	receipt, err := NewLegacyFeeReceipt(authorizationKey, source.Source)
	if err != nil {
		return nil, err
	}
	p := *source
	p.Payouts = nil
	p.Receipt = receipt
	p.NFTDepositLovelace = new(big.Int)
	total := new(big.Int)
	for _, output := range source.Payouts {
		copy := output
		copy.Assets = append([]Asset(nil), output.Assets...)
		if output.Label == "NFT delivery" {
			copy.Assets = append(copy.Assets, Asset{Unit: receipt.Unit, Quantity: "1"})
		}
		coins, err := fliprNativeMinimum(copy, rate)
		if err != nil {
			return nil, err
		}
		copy.Lovelace = coins
		p.Payouts = append(p.Payouts, copy)
		total.Add(total, coins)
		if output.Label == "NFT delivery" {
			p.NFTDepositLovelace.Add(p.NFTDepositLovelace, coins)
		}
	}
	p.FundingLovelace = new(big.Int).Sub(total, p.SourceLovelace)
	if p.FundingLovelace.Sign() < 0 || !p.FundingLovelace.IsUint64() || p.NFTDepositLovelace.Cmp(p.FundingLovelace) > 0 {
		return nil, errors.New("invalid Flipr native funding plan")
	}
	p.PriceLovelace = new(big.Int).Sub(p.FundingLovelace, p.NFTDepositLovelace)
	return &p, nil
}
