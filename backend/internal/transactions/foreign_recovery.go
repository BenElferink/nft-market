package transactions

import (
	"errors"
	"math/big"
	"sort"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
)

func recoveryAction(order *cardano.ForeignOrder, action string) error {
	if order.RecoveryOnly && action != "unlist" && action != "cancel-offer" {
		return errors.New("this order form permits full-value owner recovery only")
	}
	return nil
}

func payoutAssetRows(value map[string]*big.Int) []cardano.Asset {
	if len(value) == 0 {
		return nil
	}
	rows := make([]cardano.Asset, 0, len(value))
	for unit, q := range value {
		rows = append(rows, cardano.Asset{Unit: unit, Quantity: q.String()})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Unit < rows[j].Unit })
	return rows
}

// Price zero denotes unavailable sale terms. It is never a zero-price buy.
func planForeignRecovery(u cardano.UTxO, order *cardano.ForeignOrder, action string, p provider.Protocol) (*foreignPlan, error) {
	if !order.RecoveryOnly || recoveryAction(order, action) != nil || action == "unlist" && order.Kind != "ask" || action == "cancel-offer" && order.Kind == "ask" {
		return nil, errors.New("owner recovery action differs from its live source")
	}
	value := inputAssets(u)
	coins, err := outputMinimum(order.Seller, mustAmount(u.Lovelace), value, nil, p.CoinsPerUtxoByte)
	if err != nil {
		return nil, err
	}
	return &foreignPlan{UTxO: u, Order: order, Terms: &MarketTerms{Payouts: []Payout{}, Seller: "0", Royalty: "0", VenueFee: "0", Deposit: coins.String(), Escrow: u.Lovelace, NFTDeposit: "0"}, Outputs: []foreignOutput{{Address: order.Seller, Coins: coins, Assets: value, Label: "Returned to you"}}, NFTDeposit: new(big.Int), Refund: new(big.Int).Set(coins)}, nil
}
