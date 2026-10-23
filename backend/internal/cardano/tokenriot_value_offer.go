package cardano

import (
	"encoding/hex"
	"errors"
	"math/big"
	"strings"
)

type TokenRiotValueOfferPlan struct {
	*TokenRiotPlan
	PriceAssets []Asset
}

func tokenRiotBytesMustLower(unit string) ([]byte, error) {
	b, err := hex.DecodeString(unit)
	if err != nil || unit != strings.ToLower(unit) {
		return nil, errors.New("Token Riot asset unit must be lowercase hex")
	}
	return b, nil
}

// C7+C4 exchanges both complete Values; Offering.Payment is not a price for
// this branch. PriceAssets and Price refer only to the actual offered Value.
func TokenRiotPlanValueOffer(ask, offer, configuration UTxO, walletAddress string, validity TokenRiotValidity, network string) (*TokenRiotValueOfferPlan, error) {
	return tokenRiotValueOfferSettlement(ask, offer, configuration, walletAddress, &validity, network)
}

// TokenRiotValueOfferSettlement checks retained successful transaction Values.
// Current lock/authority admission remains the responsibility of the live plan.
func TokenRiotValueOfferSettlement(ask, offer, configuration UTxO, walletAddress, network string) (*TokenRiotValueOfferPlan, error) {
	return tokenRiotValueOfferSettlement(ask, offer, configuration, walletAddress, nil, network)
}

func tokenRiotValueOfferSettlement(ask, offer, configuration UTxO, walletAddress string, validity *TokenRiotValidity, network string) (*TokenRiotValueOfferPlan, error) {
	listed, err := AuthenticateTokenRiotOrder(ask, network)
	if err != nil {
		return nil, err
	}
	bid, err := AuthenticateTokenRiotOrder(offer, network)
	if err != nil {
		return nil, err
	}
	reference, err := AuthenticateTokenRiotConfig(configuration, network)
	if err != nil {
		return nil, err
	}
	d, b := listed.Datum, bid.Datum
	if d.Kind != "ask" || b.Kind != "offer" || ask.Address != offer.Address || ask.Ref == offer.Ref || b.Target == nil || *b.Target != ask.Ref || b.Flag.Sign() == 0 {
		return nil, errors.New("Token Riot offer must bind its exact live ask and remove to its owner")
	}
	seller, err := TokenRiotPayToFromAddress(walletAddress)
	if err != nil {
		return nil, err
	}
	if seller.Payment != d.Owner.Payment || seller.Payment == b.Owner.Payment {
		return nil, errors.New("Token Riot offer requires its distinct ask owner's signature")
	}
	if validity != nil {
		if err := tokenRiotOutside(d, *validity); err != nil {
			return nil, err
		}
	}
	if err := tokenRiotOneNFT(ask); err != nil {
		return nil, err
	}
	price, _ := tokenRiotCoin(offer.Lovelace)
	escrow, _ := tokenRiotCoin(ask.Lovelace)
	total := new(big.Int).Add(price, escrow)
	if price.Sign() <= 0 || escrow.Sign() <= 0 || !total.IsUint64() {
		return nil, errors.New("Token Riot acceptance requires positive bounded source ADA")
	}
	assets := append([]Asset(nil), offer.Assets...)
	fee := new(big.Int).Set(reference.Config.ServiceFee)
	redeemer, err := TokenRiotAcceptOfferRedeemer(offer.Ref)
	if err != nil {
		return nil, err
	}
	plan := &TokenRiotPlan{Kind: "acceptOffer", RequiredSigner: seller.Payment, Outputs: []TokenRiotOutput{tokenRiotOutput(d.Owner, price, assets, "Seller", false), tokenRiotOutput(b.Owner, escrow, append([]Asset(nil), ask.Assets...), "NFT delivery", false), tokenRiotOutput(reference.Config.Cashier, fee, nil, "Venue fee", false)}, Spends: []TokenRiotSpend{{Ref: ask.Ref, Redeemer: redeemer}, {Ref: offer.Ref, Redeemer: TokenRiotCompleteOfferRedeemer()}}, ConfigurationRef: &configuration.Ref, Price: price, RoyaltyLovelace: new(big.Int), VenueFeeLovelace: fee, EscrowLovelace: total}
	return &TokenRiotValueOfferPlan{TokenRiotPlan: plan, PriceAssets: assets}, nil
}

func TokenRiotPlanCancelValueOffer(order UTxO, walletAddress, network string) (*TokenRiotPlan, error) {
	auth, err := AuthenticateTokenRiotOrder(order, network)
	if err != nil {
		return nil, err
	}
	wallet, err := TokenRiotPayToFromAddress(walletAddress)
	if err != nil {
		return nil, err
	}
	d := auth.Datum
	if d.Kind != "offer" || wallet.Payment != d.Owner.Payment {
		return nil, errors.New("Token Riot offer cancellation requires its owner")
	}
	escrow, _ := tokenRiotCoin(order.Lovelace)
	if escrow.Sign() <= 0 {
		return nil, errors.New("Token Riot offer ADA must be positive")
	}
	return &TokenRiotPlan{Kind: "cancelOffer", RequiredSigner: wallet.Payment, Outputs: []TokenRiotOutput{tokenRiotOutput(d.Owner, escrow, append([]Asset(nil), order.Assets...), "Order returned", false)}, Spends: []TokenRiotSpend{{Ref: order.Ref, Redeemer: TokenRiotRemoveRedeemer()}}, Price: new(big.Int), RoyaltyLovelace: new(big.Int), VenueFeeLovelace: new(big.Int), EscrowLovelace: escrow}, nil
}
