package cardano

import (
	"errors"
	"math/big"
	"sort"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/fxamacker/cbor/v2"
)

// Cancellation decodes the whole native ABI but does not apply purchase-price
// or fee bounds to C1. The deployed owner branch never uses those economics.
func ParseFliprNativeRecoveryDatum(raw any, network string) (*FliprNativeDatum, error) {
	if network != "mainnet" {
		return nil, errors.New("Flipr native recovery requires mainnet")
	}
	v, err := Datum(raw)
	if err != nil {
		return nil, err
	}
	f, ok := legacyFields(v, 0, 10)
	if !ok {
		return nil, errors.New("unsupported typed Flipr native recovery datum")
	}
	owner, policy, royalty, payment, extra := hexField(f[0], 28), hexField(f[2], 28), hexField(f[4], 28), hexField(f[6], 28), hexField(f[8], 28)
	name, nOK := legacyName(f[3])
	paymentName, pnOK := legacyName(f[7])
	quantity, royaltyParameter, extraParameter := integer(f[1]), integer(f[5]), integer(f[9])
	if owner == "" || policy == "" || royalty == "" || payment == "" || extra == "" || !nOK || !pnOK || quantity == nil || royaltyParameter == nil || extraParameter == nil {
		return nil, errors.New("malformed typed Flipr native recovery fields")
	}
	return &FliprNativeDatum{Owner: owner, Policy: policy, Name: name, PaymentPolicy: payment, PaymentName: paymentName, RoyaltyKey: royalty, ExtraFeeKey: extra, Quantity: quantity, RoyaltyParameter: royaltyParameter, ExtraFeeParameter: extraParameter}, nil
}

func AuthenticateFliprNativeRecovery(u UTxO, network string) (*FliprNativeDatum, error) {
	profile, err := LegacyMarketProfileForAddress(u.Address, network)
	if err != nil || profile != "flipr-v2" || u.DatumType != "hash" || u.ReferenceScript != nil || !Hash.MatchString(u.TxHash) || u.TxHash != strings.ToLower(u.TxHash) || u.Index > 65535 {
		return nil, errors.New("Flipr native recovery requires its exact original V1 source")
	}
	raw, err := AuthenticatedDatum(u)
	if err != nil {
		return nil, err
	}
	if _, _, err = fliprNativeRecoveryValue(u); err != nil {
		return nil, err
	}
	return ParseFliprNativeRecoveryDatum(raw, network)
}

func fliprNativeRecoveryValue(u UTxO) (*big.Int, []Asset, error) {
	coins, ok := new(big.Int).SetString(u.Lovelace, 10)
	if !ok || !coins.IsUint64() || coins.Sign() <= 0 || coins.String() != u.Lovelace || len(u.Assets) > 256 {
		return nil, nil, errors.New("invalid native Flipr recovery Value")
	}
	assets := append([]Asset(nil), u.Assets...)
	seen := map[string]bool{}
	for _, asset := range assets {
		quantity, ok := new(big.Int).SetString(asset.Quantity, 10)
		if !ok || !quantity.IsUint64() || quantity.Sign() <= 0 || quantity.String() != asset.Quantity || !Unit.MatchString(asset.Unit) || len(asset.Unit) < 56 || asset.Unit != strings.ToLower(asset.Unit) || seen[asset.Unit] {
			return nil, nil, errors.New("invalid or duplicate native Flipr recovery asset")
		}
		seen[asset.Unit] = true
	}
	return coins, assets, nil
}

func PlanFliprNativeRecovery(u UTxO, network, ownerAddress string) (*LegacyRecoveryPlan, error) {
	d, err := AuthenticateFliprNativeRecovery(u, network)
	if err != nil {
		return nil, err
	}
	a, err := Address(ownerAddress, network, true)
	if err != nil || a.PaymentKeyHash().String() != d.Owner {
		return nil, errors.New("Flipr native recovery requires its owner payment key")
	}
	coins, assets, err := fliprNativeRecoveryValue(u)
	if err != nil {
		return nil, err
	}
	return &LegacyRecoveryPlan{Datum: &LegacyMarketDatum{Profile: "flipr-v2", Owner: d.Owner}, RefundAddress: ownerAddress, InputLovelace: coins, InputAssets: assets, Redeemer: cbor.Tag{Number: 122, Content: []any{}}, RequiresSingleSigner: true, RequiresSingleScriptInput: true, ForbidsInlineDatums: true, ForbidsReferenceInputs: true, Migration: "two-step"}, nil
}

func FliprNativePrice(d *FliprNativeDatum) *NativePrice {
	if d == nil || d.Quantity == nil || d.Quantity.Sign() <= 0 || !d.Quantity.IsUint64() {
		return nil
	}
	return &NativePrice{PolicyID: d.PaymentPolicy, Name: d.PaymentName, Quantity: d.Quantity.String()}
}

func ParseForeignFliprNative(u UTxO, network string) (*ForeignOrder, error) {
	d, err := AuthenticateFliprNativeRecovery(u, network)
	if err != nil {
		return nil, err
	}
	owner, _ := FromKeys(d.Owner, "", network)
	profile, err := MarketProfileForAddress(u.Address, network)
	if err != nil || profile.ID != "flipr-v2" || profile.PaymentHash != LegacyFliprV2Hash || profile.Language != "PlutusV1" {
		return nil, errors.New("Flipr native order deployment changed")
	}
	order := &ForeignOrder{FliprNative: d, Legacy: &LegacyMarketDatum{Profile: "flipr-v2", Owner: d.Owner}, Profile: profile, Owner: d.Owner, Seller: owner, Kind: "ask", Price: new(big.Int), Deposit: u.Quantity("lovelace"), Escrow: u.Quantity("lovelace"), Payouts: []ForeignPayout{}}
	if purchase, buyErr := AuthenticateFliprNativeOrder(u, network); buyErr == nil && purchase.Policy+purchase.Name != purchase.PaymentPolicy+purchase.PaymentName {
		order.FliprNative, order.Policy, order.Name = purchase, purchase.Policy, purchase.Name
		return order, nil
	}
	// This is an implemented C1-only form, not a capability-activation flag.
	assets := append([]Asset(nil), u.Assets...)
	sort.Slice(assets, func(i, j int) bool { return assets[i].Unit < assets[j].Unit })
	if len(assets) == 0 {
		return nil, errors.New("Flipr native owner recovery has no indexed asset")
	}
	picked := assets[0]
	for _, asset := range assets {
		if asset.Unit == d.Policy+d.Name || IsNFT(asset.Unit, asset.Quantity) {
			picked = asset
			if asset.Unit == d.Policy+d.Name {
				break
			}
		}
	}
	order.Policy, order.Name, order.RecoveryOnly = picked.Unit[:56], picked.Unit[56:], true
	return order, nil
}

func FliprNativeOrderTerms(order *ForeignOrder) store.Document {
	payouts := []store.Document{}
	if order == nil || order.FliprNative == nil {
		return nil
	}
	if !order.RecoveryOnly {
		d := order.FliprNative
		floor := func(parameter *big.Int) *big.Int {
			return new(big.Int).Quo(new(big.Int).Mul(d.Quantity, parameter), big.NewInt(1000))
		}
		fixed, extra, royalty := floor(new(big.Int).Sub(big.NewInt(20), d.ExtraFeeParameter)), floor(d.ExtraFeeParameter), floor(d.RoyaltyParameter)
		aliased := new(big.Int)
		if d.Owner == FliprMarketplaceKey {
			aliased, fixed = legacyMax(aliased, fixed), new(big.Int)
		}
		if d.Owner == d.ExtraFeeKey {
			aliased, extra = legacyMax(aliased, extra), new(big.Int)
		}
		if d.Owner == d.RoyaltyKey {
			aliased, royalty = legacyMax(aliased, royalty), new(big.Int)
		}
		residual := new(big.Int).Sub(d.Quantity, new(big.Int).Add(new(big.Int).Add(fixed, extra), royalty))
		seller := legacyMax(aliased, legacyMax(floor(new(big.Int).Sub(big.NewInt(980), d.RoyaltyParameter)), residual))
		for _, p := range []struct {
			key, label string
			quantity   *big.Int
		}{{d.Owner, "Seller", seller}, {FliprMarketplaceKey, "Venue fee", fixed}, {d.ExtraFeeKey, "Venue fee", extra}, {d.RoyaltyKey, "Collection royalties", royalty}} {
			if p.quantity.Sign() == 0 {
				continue
			}
			address, _ := FromKeys(p.key, "", "mainnet")
			payouts = append(payouts, store.Document{"address": address, "lovelace": "0", "label": p.label, "assets": []Asset{{Unit: d.PaymentPolicy + d.PaymentName, Quantity: p.quantity.String()}}})
		}
	}
	return store.Document{"payouts": payouts, "sellerLovelace": "0", "royaltyLovelace": "0", "venueFeeLovelace": "0", "depositLovelace": order.Deposit.String(), "escrowLovelace": order.Escrow.String(), "nftDepositLovelace": "0"}
}

func FliprNativeListingDocument(u UTxO, order *ForeignOrder) store.Document {
	unit := order.Policy + order.Name
	listing := store.Document{"id": "flipr:" + u.Ref.String(), "venue": "flipr", "chain": "cardano", "utxo": u.Ref, "asset": store.Document{"policyId": order.Policy, "assetName": order.Name, "unit": unit, "quantity": u.Quantity(unit).String()}, "name": DisplayName(order.Name, unit[max(0, len(unit)-16):]), "image": "", "seller": order.Seller, "collectionPolicyId": order.Policy, "marketOwnerKey": order.Owner, "marketProfile": "flipr-v2", "marketAddress": u.Address, "priceLovelace": "0", "marketTerms": FliprNativeOrderTerms(order)}
	if order.RecoveryOnly {
		listing["recoveryOnly"] = true
	} else {
		listing["nativePrice"] = FliprNativePrice(order.FliprNative)
		listing["priceAssets"] = []Asset{{Unit: order.FliprNative.PaymentPolicy + order.FliprNative.PaymentName, Quantity: order.FliprNative.Quantity.String()}}
	}
	return listing
}
