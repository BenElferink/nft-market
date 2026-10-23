package indexer

import (
	"math/big"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/cardano"
)

func fliprNativeValidOutputValue(output cardano.UTxO) bool {
	coins, ok := new(big.Int).SetString(output.Lovelace, 10)
	if !ok || !coins.IsUint64() || coins.String() != output.Lovelace || len(output.Assets) > 256 {
		return false
	}
	seen := map[string]bool{}
	for _, asset := range output.Assets {
		quantity, ok := new(big.Int).SetString(asset.Quantity, 10)
		if !ok || quantity.Sign() <= 0 || !quantity.IsUint64() || quantity.String() != asset.Quantity || len(asset.Unit) < 56 || !cardano.Unit.MatchString(asset.Unit) || asset.Unit != strings.ToLower(asset.Unit) || seen[asset.Unit] {
			return false
		}
		seen[asset.Unit] = true
	}
	return true
}

// The exact V2 program authenticates neither a buyer signature nor NFT delivery
// nor the full ADA refund. Confirmed C0 alone is therefore insufficient: derive
// one ordinary buyer from the source NFT, reconstruct all native obligations,
// and independently prove the full source escrow at the datum owner's key.
// Native authorizer receipts are not required for historical third-party buys.
func (e *Engine) fliprNativeAskSaleEvidence(input cardano.UTxO, branch uint64, fieldCount int, outputs map[uint32]cardano.UTxO) SpendEvidence {
	none := SpendEvidence{}
	if branch != 0 || fieldCount != 0 || input.ReferenceScript != nil || len(input.Assets) != 1 {
		return none
	}
	network := e.Provider.Config.Public.Network
	datum, err := cardano.AuthenticateFliprNativeOrder(input, network)
	if err != nil || e.isFeeReceiptPolicy(datum.Policy) || e.isFeeReceiptPolicy(datum.PaymentPolicy) || datum.Policy+datum.Name == datum.PaymentPolicy+datum.PaymentName {
		return none
	}
	unit, payment := datum.Policy+datum.Name, datum.PaymentPolicy+datum.PaymentName
	owner, _ := cardano.FromKeys(datum.Owner, "", network)
	buyer := ""
	for _, output := range outputs {
		if !fliprNativeValidOutputValue(output) || output.DatumType == "inline" || output.ReferenceScript != nil {
			return none
		}
		if quantity := output.Quantity(unit); quantity.Sign() != 0 {
			if buyer != "" || quantity.Cmp(big.NewInt(1)) != 0 || output.Datum != nil || output.DatumHash != "" || output.DatumType != "" && output.DatumType != "none" {
				return none
			}
			if _, err := cardano.Address(output.Address, network, true); err != nil || cardano.Enterprise(output.Address) == owner {
				return none
			}
			buyer = output.Address
		}
	}
	if buyer == "" {
		return none
	}
	plan, err := cardano.PlanFliprNativeBuy(datum, input, buyer, network)
	if err != nil {
		return none
	}
	required, paid := map[string]*big.Int{}, map[string]*big.Int{}
	for _, payout := range plan.Payouts {
		if payout.Label == "Source escrow returned to owner" || payout.Label == "NFT delivery" {
			continue
		}
		address := cardano.Enterprise(payout.Address)
		if required[address] == nil {
			required[address] = new(big.Int)
		}
		for _, asset := range payout.Assets {
			if asset.Unit != payment {
				return none
			}
			quantity, ok := new(big.Int).SetString(asset.Quantity, 10)
			if !ok {
				return none
			}
			required[address].Add(required[address], quantity)
		}
	}
	refunded := new(big.Int)
	for _, output := range outputs {
		if _, err := cardano.Address(output.Address, network, true); err != nil {
			continue
		}
		address := cardano.Enterprise(output.Address)
		if address == owner {
			refunded.Add(refunded, coins(output))
		}
		if required[address] != nil {
			if paid[address] == nil {
				paid[address] = new(big.Int)
			}
			paid[address].Add(paid[address], output.Quantity(payment))
		}
	}
	if refunded.Cmp(plan.SourceLovelace) < 0 {
		return none
	}
	for address, minimum := range required {
		if minimum.Sign() > 0 && (paid[address] == nil || paid[address].Cmp(minimum) < 0) {
			return none
		}
	}
	// Nominal raw consideration is trade value. ADA minima, the source escrow,
	// native receipt and excess payment never become additional ADA volume.
	return SpendEvidence{Action: "buy", Unit: unit, PriceLovelace: "0", PriceAssets: []cardano.Asset{{Unit: payment, Quantity: datum.Quantity.String()}}}
}
