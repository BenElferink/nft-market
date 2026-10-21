package indexer

import (
	"math/big"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/cardano"
)

// The exact V1 program proves the successful branch and its single signer.
// Observable delivery and complete payment minima independently distinguish a
// purchase from owner recovery. Native authorization receipts are additional
// output assets, never the datum's sold NFT and never required for old sales.
func (e *Engine) legacyAskSaleEvidence(input cardano.UTxO, branch uint64, fieldCount int, outputs map[uint32]cardano.UTxO) SpendEvidence {
	none := SpendEvidence{}
	if branch != 0 || fieldCount != 0 {
		return none
	}
	network := e.Provider.Config.Public.Network
	datum, err := cardano.DecodeLegacyMarket(input, network)
	if err != nil {
		return none
	}
	plan, err := cardano.PlanLegacyBuy(datum, input)
	if err != nil {
		return none
	}
	unit := datum.Sale.Policy + datum.Sale.Name
	if e.isFeeReceiptPolicy(datum.Sale.Policy) {
		return none
	}
	owner, _ := cardano.FromKeys(datum.Owner, "", network)
	required, paid := map[string]*big.Int{}, map[string]*big.Int{}
	for _, role := range []struct {
		key    string
		amount *big.Int
	}{{datum.Owner, plan.SellerLovelace}, {datum.Sale.FeeKey, plan.VenueFeeLovelace}, {datum.Sale.RoyaltyKey, plan.RoyaltyLovelace}} {
		if role.amount.Sign() == 0 {
			continue
		}
		address, _ := cardano.FromKeys(role.key, "", network)
		if required[address] == nil {
			required[address] = new(big.Int)
		}
		required[address].Add(required[address], role.amount)
	}
	moved := false
	for _, out := range outputs {
		address := ""
		if _, err := cardano.Address(out.Address, network, true); err == nil {
			address = cardano.Enterprise(out.Address)
		}
		if quantity := out.Quantity(unit); quantity.Sign() != 0 {
			if moved || quantity.Cmp(big.NewInt(1)) != 0 || address == "" || address == owner {
				return none
			}
			moved = true
		}
		if required[address] != nil {
			if paid[address] == nil {
				paid[address] = new(big.Int)
			}
			paid[address].Add(paid[address], coins(out))
		}
	}
	if !moved {
		return none
	}
	for address, minimum := range required {
		if minimum.Sign() > 0 && (paid[address] == nil || paid[address].Cmp(minimum) < 0) {
			return none
		}
	}
	return SpendEvidence{Action: "buy", Unit: unit, PriceLovelace: plan.Price.String()}
}

// Combine each address's expected maps before Covers so a repeated recipient
// cannot reuse ADA, an exact token, or wildcard quantity for two payouts.
func legacyExpectedPayouts(order *cardano.ForeignOrder) map[string]cardano.ExpectedValue {
	required := map[string]cardano.ExpectedValue{}
	for _, payout := range order.Payouts {
		if required[payout.Address] == nil {
			required[payout.Address] = cardano.ExpectedValue{}
		}
		for policy, expected := range payout.Expected {
			combined, exists := required[payout.Address][policy]
			if !exists {
				combined = cardano.ExpectedPolicy{Wildcard: new(big.Int), Tokens: map[string]*big.Int{}}
			}
			combined.Wildcard.Add(combined.Wildcard, expected.Wildcard)
			for name, amount := range expected.Tokens {
				if combined.Tokens[name] == nil {
					combined.Tokens[name] = new(big.Int)
				}
				combined.Tokens[name].Add(combined.Tokens[name], amount)
			}
			required[payout.Address][policy] = combined
		}
	}
	return required
}

func (e *Engine) legacyJPGExpectedSaleEvidence(input cardano.UTxO, branch uint64, fieldCount int, outputs map[uint32]cardano.UTxO, actor string) SpendEvidence {
	none := SpendEvidence{}
	if branch != 1 || fieldCount != 0 {
		return none
	}
	network := e.Provider.Config.Public.Network
	order, err := cardano.ParseLegacyJPGOrder(input, network)
	if err != nil || e.isFeeReceiptPolicy(order.Policy) {
		return none
	}
	ada, assets := sumForeignOutputs(outputs)
	required := legacyExpectedPayouts(order)
	for address, expected := range required {
		if ada[address] == nil || !expected.Covers(ada[address], assets[address]) {
			return none
		}
	}
	if order.Kind == "ask" {
		unit, moved := order.Policy+order.Name, false
		for _, out := range outputs {
			if quantity := out.Quantity(unit); quantity.Sign() != 0 {
				if moved || quantity.Cmp(input.Quantity(unit)) != 0 || SameWallet(out.Address, order.Seller) {
					return none
				}
				if _, err := cardano.Address(out.Address, network, true); err != nil {
					return none
				}
				moved = true
			}
		}
		if moved {
			return SpendEvidence{Action: "buy", Unit: unit, PriceLovelace: order.Price.String()}
		}
		return none
	}
	actorAddress, err := cardano.FromKeys(actor, "", network)
	if err != nil || actor != strings.ToLower(actor) || SameWallet(actorAddress, order.Seller) {
		return none
	}
	unit := ""
	for _, out := range outputs {
		if out.Address != order.Seller {
			continue
		}
		if _, err := cardano.Address(out.Address, network, true); err != nil {
			return none
		}
		for _, asset := range out.Assets {
			if len(asset.Unit) < 56 || asset.Unit[:56] != order.Policy || !cardano.IsNFT(asset.Unit, asset.Quantity) || (order.Kind == "asset" && asset.Unit != order.Policy+order.Name) {
				continue
			}
			if unit != "" {
				return none
			}
			unit = asset.Unit
		}
	}
	if unit == "" {
		return none
	}
	for _, out := range outputs {
		if quantity := out.Quantity(unit); quantity.Sign() != 0 && (out.Address != order.Seller || quantity.Cmp(big.NewInt(1)) != 0) {
			return none
		}
	}
	requested := new(big.Int)
	for _, payout := range order.Payouts {
		requested.Add(requested, payout.Lovelace)
	}
	residual := new(big.Int).Sub(coins(input), requested)
	if residual.Sign() <= 0 {
		return none
	}
	paid, expected := new(big.Int), new(big.Int)
	for address, amount := range ada {
		if !SameWallet(address, actorAddress) {
			continue
		}
		if _, err := cardano.Address(address, network, true); err != nil {
			continue
		}
		paid.Add(paid, amount)
		if value, exists := required[address][""]; exists && value.Tokens[""] != nil {
			expected.Add(expected, value.Tokens[""])
		}
	}
	if paid.Cmp(new(big.Int).Add(residual, expected)) >= 0 {
		return SpendEvidence{Action: "accept", Unit: unit, PriceLovelace: order.Price.String()}
	}
	return none
}
