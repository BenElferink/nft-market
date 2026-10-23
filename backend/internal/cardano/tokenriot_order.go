package cardano

import (
	"errors"
	"math/big"

	"github.com/benelferink/nft-market/backend/internal/store"
)

// ParseForeignTokenRiot retains bound Offering terms without inventing a
// collection target. The exact target NFT is resolved before indexing/filling.
func ParseForeignTokenRiot(u UTxO, network string) (*ForeignOrder, error) {
	auth, err := AuthenticateTokenRiotCompleteOrder(u, network)
	if err != nil {
		return nil, err
	}
	d := auth.Datum
	owner, err := TokenRiotPayToAddress(d.Owner, network)
	if err != nil {
		return nil, err
	}
	if d.Kind == "offer" {
		return &ForeignOrder{TokenRiot: d, Owner: d.Owner.Payment, Seller: owner, Kind: "asset", Price: u.Quantity("lovelace"), Deposit: new(big.Int), Payouts: []ForeignPayout{}}, nil
	}
	if !tokenRiotCommercialPrice(d) {
		return ForeignTokenRiotValueOrder(u, nil, network)
	}
	asset, err := oneMarketNFT(u)
	if err != nil {
		return ForeignTokenRiotValueOrder(u, nil, network)
	}
	if d.Payment.Amount.Sign() <= 0 {
		return nil, errors.New("Token Riot ask price must be positive")
	}
	price := new(big.Int)
	if d.Payment.PolicyID == "" {
		if err := tokenRiotOrdinaryADA(d.Payment, true); err != nil {
			return nil, err
		}
		price.Set(d.Payment.Amount)
	}
	payouts := []ForeignPayout{{Address: owner, Lovelace: new(big.Int).Set(price), Label: "Seller"}}
	for _, r := range d.Royalties {
		a, err := TokenRiotPayToAddress(r.Recipient, network)
		if err != nil {
			return nil, err
		}
		payouts = append(payouts, ForeignPayout{Address: a, Lovelace: new(big.Int).Set(r.Lovelace), Label: "Collection royalties"})
	}
	return &ForeignOrder{TokenRiot: d, Owner: d.Owner.Payment, Seller: owner, Kind: "ask", Policy: asset.Unit[:56], Name: asset.Unit[56:], Price: price, Deposit: u.Quantity("lovelace"), Payouts: payouts}, nil
}

func TokenRiotNativePrice(d *TokenRiotDatum) *NativePrice {
	if d == nil || d.Kind != "ask" || d.Payment.PolicyID == "" || !tokenRiotCommercialPrice(d) {
		return nil
	}
	return &NativePrice{PolicyID: d.Payment.PolicyID, Name: d.Payment.AssetName, Quantity: d.Payment.Amount.String(), AnyToken: d.Payment.AnyToken.Sign() != 0}
}

func TokenRiotMarketDocuments(u UTxO, target *UTxO, network string) (store.Document, store.Document, error) {
	order, err := ParseForeignTokenRiot(u, network)
	if err != nil {
		return nil, nil, err
	}
	profile, err := MarketProfileForAddress(u.Address, network)
	if err != nil || profile.ID != "tokenriot-market" {
		return nil, nil, errors.New("wrong Token Riot order deployment")
	}
	order.Profile = profile
	if order.TokenRiotValue != nil {
		return TokenRiotValueMarketDocuments(u, target, network)
	}
	if order.Kind == "ask" {
		unit := order.Policy + order.Name
		listing := store.Document{"id": "tokenriot:" + u.Ref.String(), "venue": "tokenriot", "chain": "cardano", "utxo": u.Ref, "asset": store.Document{"policyId": order.Policy, "assetName": order.Name, "unit": unit, "quantity": "1"}, "name": DisplayName(order.Name, unit[len(unit)-16:]), "image": "", "priceLovelace": order.Price.String(), "seller": order.Seller, "collectionPolicyId": order.Policy, "marketOwnerKey": order.Owner, "marketProfile": profile.ID, "marketAddress": u.Address, "marketTerms": order.Terms()}
		if native := TokenRiotNativePrice(order.TokenRiot); native != nil {
			listing["nativePrice"] = native
			if !native.AnyToken {
				listing["priceAssets"] = []Asset{{Unit: native.PolicyID + native.Name, Quantity: native.Quantity}}
			}
		}
		return listing, nil, nil
	}
	if target == nil || order.TokenRiot.Target == nil || target.Ref != *order.TokenRiot.Target || target.Address != u.Address {
		return nil, nil, errors.New("Token Riot bound offer requires its original exact ask preimage")
	}
	original, err := AuthenticateTokenRiotCompleteOrder(*target, network)
	if err != nil || original.Datum.Kind != "ask" {
		return nil, nil, errors.New("Token Riot offer target is not an authenticated ask")
	}
	asset, err := oneMarketNFT(*target)
	if err != nil || !tokenRiotCommercialPrice(original.Datum) {
		return TokenRiotValueMarketDocuments(u, target, network)
	}
	offer := store.Document{"id": "tokenriot-offer:" + u.Ref.String(), "venue": "tokenriot", "chain": "cardano", "utxo": u.Ref, "kind": "asset", "policyId": asset.Unit[:56], "assetName": asset.Unit[56:], "targetListing": order.TokenRiot.Target, "amountLovelace": u.Lovelace, "offeror": order.Seller, "marketProfile": profile.ID, "marketAddress": u.Address, "marketTerms": order.Terms(), "recoveryOnly": order.TokenRiot.Flag.Sign() == 0 || target.SpentSlot > 0}
	if len(u.Assets) > 0 {
		offer["amountAssets"] = append([]Asset(nil), u.Assets...)
	}
	return nil, offer, nil
}
