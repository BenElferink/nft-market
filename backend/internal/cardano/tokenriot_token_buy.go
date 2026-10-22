package cardano

import (
	"errors"
	"math/big"
)

type TokenRiotTokenBuyPlan struct {
	*TokenRiotPlan
	PriceLovelace   *big.Int
	PriceAssets     []Asset
	PaymentUnit     string
	PaymentQuantity *big.Int
}

// TokenRiotPlanTokenBuy preserves raw native quantities, with no implicit ADA
// conversion. The seller output starts at zero ADA; actual ledger minimum
// funding is normalized and disclosed separately before signing.
func TokenRiotPlanTokenBuy(order, configuration UTxO, buyerAddress, selectedPaymentUnit string, validity TokenRiotValidity, network string) (*TokenRiotTokenBuyPlan, error) {
	return tokenRiotTokenBuySettlement(order, configuration, buyerAddress, selectedPaymentUnit, &validity, network)
}

// TokenRiotTokenBuySettlement verifies payout terms for retained successful chain
// evidence. It does not assert a current validity interval or spend authority.
func TokenRiotTokenBuySettlement(order, configuration UTxO, buyerAddress, selectedPaymentUnit, network string) (*TokenRiotTokenBuyPlan, error) {
	return tokenRiotTokenBuySettlement(order, configuration, buyerAddress, selectedPaymentUnit, nil, network)
}

func tokenRiotTokenBuySettlement(order, configuration UTxO, buyerAddress, selectedPaymentUnit string, validity *TokenRiotValidity, network string) (*TokenRiotTokenBuyPlan, error) {
	auth, err := AuthenticateTokenRiotOrder(order, network)
	if err != nil {
		return nil, err
	}
	reference, err := AuthenticateTokenRiotConfig(configuration, network)
	if err != nil {
		return nil, err
	}
	d := auth.Datum
	if d.Kind != "ask" || d.Payment.PolicyID == "" || d.Payment.Amount.Sign() == 0 {
		return nil, errors.New("Token Riot native purchase requires a positive token-priced ask")
	}
	buyer, err := TokenRiotPayToFromAddress(buyerAddress)
	if err != nil {
		return nil, err
	}
	if buyer.Payment == d.Owner.Payment {
		return nil, errors.New("Token Riot owners cannot buy their own listing")
	}
	if validity != nil {
		if err := tokenRiotOutside(d, *validity); err != nil {
			return nil, err
		}
	}
	if err := tokenRiotOneNFT(order); err != nil {
		return nil, err
	}
	escrow, _ := tokenRiotCoin(order.Lovelace)
	if escrow.Sign() <= 0 {
		return nil, errors.New("Token Riot source ADA must be positive")
	}
	exact := d.Payment.PolicyID + d.Payment.AssetName
	unit := exact
	if d.Payment.AnyToken.Sign() != 0 {
		unit = selectedPaymentUnit
	}
	if !Unit.MatchString(unit) || len(unit) < 56 || unit[:56] != d.Payment.PolicyID || (d.Payment.AnyToken.Sign() == 0 && selectedPaymentUnit != "" && selectedPaymentUnit != exact) {
		return nil, errors.New("select a payment token under the Token Riot price policy")
	}
	// All parser/authenticated values are lowercase. Match caller choices exactly.
	if _, err := tokenRiotBytesMustLower(unit); err != nil {
		return nil, err
	}
	assets := []Asset{{Unit: unit, Quantity: d.Payment.Amount.String()}}
	fee := new(big.Int).Set(reference.Config.ServiceFee)
	royalty := new(big.Int)
	outputs := []TokenRiotOutput{tokenRiotOutput(d.Owner, new(big.Int), assets, "Seller", false), tokenRiotOutput(buyer, escrow, append([]Asset(nil), order.Assets...), "NFT delivery", false), tokenRiotOutput(reference.Config.Cashier, fee, nil, "Venue fee", false)}
	for _, r := range d.Royalties {
		royalty.Add(royalty, r.Lovelace)
		outputs = append(outputs, tokenRiotOutput(r.Recipient, new(big.Int).Set(r.Lovelace), nil, "Collection royalties", false))
	}
	if !new(big.Int).Add(fee, royalty).IsUint64() {
		return nil, errors.New("Token Riot ADA obligations exceed the ledger range")
	}
	redeemer, err := TokenRiotBuyRedeemer(buyer, unit[56:])
	if err != nil {
		return nil, err
	}
	plan := &TokenRiotPlan{Kind: "buy", RequiredSigner: buyer.Payment, Outputs: outputs, Spends: []TokenRiotSpend{{Ref: order.Ref, Redeemer: redeemer}}, ConfigurationRef: &configuration.Ref, Price: new(big.Int), RoyaltyLovelace: royalty, VenueFeeLovelace: fee, EscrowLovelace: escrow}
	return &TokenRiotTokenBuyPlan{TokenRiotPlan: plan, PriceLovelace: new(big.Int), PriceAssets: assets, PaymentUnit: unit, PaymentQuantity: new(big.Int).Set(d.Payment.Amount)}, nil
}
