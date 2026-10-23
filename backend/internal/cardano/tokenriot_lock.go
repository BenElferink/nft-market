package cardano

import (
	"errors"
	"math/big"
)

func TokenRiotCancelTimeLockRedeemer() any { return tokenRiotConstr(8) }

// TokenRiotPlanCancelTimeLock is paid C8 recovery, distinct from free C0.
// The entire source Value returns to its owner; the currently authenticated
// cancellation fee and any output funding must come from wallet inputs.
func TokenRiotPlanCancelTimeLock(order, configuration UTxO, walletAddress string, validity TokenRiotValidity, network string) (*TokenRiotPlan, error) {
	auth, err := AuthenticateTokenRiotOrder(order, network)
	if err != nil {
		return nil, err
	}
	config, err := AuthenticateTokenRiotConfig(configuration, network)
	if err != nil {
		return nil, err
	}
	wallet, err := TokenRiotPayToFromAddress(walletAddress)
	if err != nil {
		return nil, err
	}
	d := auth.Datum
	if d.Kind != "ask" || d.Time == nil || wallet.Payment != d.Owner.Payment {
		return nil, errors.New("Token Riot paid lock recovery requires its ask owner")
	}
	outside, err := TokenRiotOutsideTimeLock(*d.Time, validity)
	if err != nil {
		return nil, err
	}
	if outside {
		return nil, errors.New("unlocked Token Riot orders use ordinary removal")
	}
	if err := tokenRiotOneNFT(order); err != nil {
		return nil, err
	}
	escrow, _ := tokenRiotCoin(order.Lovelace)
	if escrow.Sign() <= 0 {
		return nil, errors.New("Token Riot source ADA must be positive")
	}
	fee := new(big.Int).Set(config.Config.CancellationFee)
	return &TokenRiotPlan{Kind: "unlist", RequiredSigner: wallet.Payment, Outputs: []TokenRiotOutput{tokenRiotOutput(d.Owner, escrow, append([]Asset(nil), order.Assets...), "Order returned", false), tokenRiotOutput(config.Config.Cashier, fee, nil, "Venue fee", false)}, Spends: []TokenRiotSpend{{Ref: order.Ref, Redeemer: TokenRiotCancelTimeLockRedeemer()}}, ConfigurationRef: &configuration.Ref, Price: new(big.Int), RoyaltyLovelace: new(big.Int), VenueFeeLovelace: fee, EscrowLovelace: escrow}, nil
}
