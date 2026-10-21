package indexer

import (
	"math/big"

	"github.com/benelferink/nft-market/backend/internal/cardano"
)

// Flipr V2 does not authenticate a buyer signer or NFT destination. Historical
// purchase evidence therefore derives the recipient from one confirmed NFT
// output and independently proves every payout. This makes no signer claim.
func (e *Engine) fliprAskSaleEvidence(input cardano.UTxO, branch uint64, fieldCount int, outputs map[uint32]cardano.UTxO) SpendEvidence {
	none := SpendEvidence{}
	if branch != 0 || fieldCount != 0 {
		return none
	}
	network := e.Provider.Config.Public.Network
	plan, err := cardano.PlanFliprPurchase(input, network)
	if err != nil || plan.Datum.Sale == nil || e.isFeeReceiptPolicy(plan.Datum.Sale.Policy) {
		return none
	}
	unit := plan.Datum.Sale.Policy + plan.Datum.Sale.Name
	owner, _ := cardano.FromKeys(plan.Datum.Owner, "", network)
	required, paid := map[string]*big.Int{}, map[string]*big.Int{}
	for _, payout := range plan.Payouts {
		// Old purchases need not return the escrow to the owner. Construction
		// now preserves that value, but it never increases historical price.
		if payout.Label == "Source escrow returned to owner" || payout.Lovelace.Sign() == 0 {
			continue
		}
		address := cardano.Enterprise(payout.Address)
		if required[address] == nil {
			required[address] = new(big.Int)
		}
		required[address].Add(required[address], payout.Lovelace)
	}
	moved := false
	for _, output := range outputs {
		address := ""
		if _, err := cardano.Address(output.Address, network, true); err == nil {
			address = cardano.Enterprise(output.Address)
		}
		if quantity := output.Quantity(unit); quantity.Sign() != 0 {
			if moved || quantity.Cmp(big.NewInt(1)) != 0 || address == "" || address == owner {
				return none
			}
			moved = true
		}
		if required[address] != nil {
			if paid[address] == nil {
				paid[address] = new(big.Int)
			}
			paid[address].Add(paid[address], coins(output))
		}
	}
	if !moved {
		return none
	}
	for address, minimum := range required {
		if paid[address] == nil || paid[address].Cmp(minimum) < 0 {
			return none
		}
	}
	// Datum price is the trade price. Rounding, output minimum ADA, returned
	// escrow and unrelated overpayment are funding, not additional sale value.
	return SpendEvidence{Action: "buy", Unit: unit, PriceLovelace: plan.NominalPrice.String()}
}
