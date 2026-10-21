package indexer

import (
	"math/big"
	"reflect"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
)

func foreignJabNewTreasuries(fields []any) bool {
	if len(fields) != 1 {
		return false
	}
	rows, ok := fields[0].([]any)
	return ok && len(rows) == 0
}
func foreignJabProvisionsPaid(plan *cardano.JabSettlementPlan, outputs map[uint32]cardano.UTxO) bool {
	used := map[uint32]bool{}
	for _, payment := range plan.Provisions {
		expected, err := cardano.Datum(payment.DatumCBOR)
		if err != nil {
			return false
		}
		found := false
		for index, out := range outputs {
			if used[index] || !cardano.JabTreasuryAddressIsValid(out.Address) || out.DatumType != "inline" || len(out.Assets) != 0 || coins(out).Cmp(payment.Lovelace) < 0 {
				continue
			}
			actual, err := cardano.AuthenticatedDatum(out)
			if err != nil || !reflect.DeepEqual(actual, expected) {
				continue
			}
			used[index] = true
			found = true
			break
		}
		if !found {
			return false
		}
	}
	return true
}
func sumForeignOutputs(outputs map[uint32]cardano.UTxO) (map[string]*big.Int, map[string][]cardano.Asset) {
	ada := map[string]*big.Int{}
	values := map[string]map[string]*big.Int{}
	for _, out := range outputs {
		if ada[out.Address] == nil {
			ada[out.Address] = new(big.Int)
		}
		ada[out.Address].Add(ada[out.Address], coins(out))
		if values[out.Address] == nil {
			values[out.Address] = map[string]*big.Int{}
		}
		for _, asset := range out.Assets {
			if values[out.Address][asset.Unit] == nil {
				values[out.Address][asset.Unit] = new(big.Int)
			}
			values[out.Address][asset.Unit].Add(values[out.Address][asset.Unit], out.Quantity(asset.Unit))
		}
	}
	assets := map[string][]cardano.Asset{}
	for address, value := range values {
		for unit, q := range value {
			assets[address] = append(assets[address], cardano.Asset{Unit: unit, Quantity: q.String()})
		}
	}
	return ada, assets
}
func (e *Engine) foreignOfferEvidence(order *cardano.ForeignOrder, input cardano.UTxO, branch uint64, fields []any, outputs map[uint32]cardano.UTxO) SpendEvidence {
	none := SpendEvidence{}
	network := e.Provider.Config.Public.Network
	unit := ""
	for _, out := range outputs {
		if out.Address != order.Seller {
			continue
		}
		for _, asset := range out.Assets {
			if len(asset.Unit) < 56 || asset.Unit[:56] != order.Policy || !cardano.IsNFT(asset.Unit, asset.Quantity) || order.Kind == "asset" && asset.Unit != order.Policy+order.Name {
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
	switch order.Profile.ABI {
	case "jpg-v2-swap":
		if branch != 1 || len(fields) != 0 {
			return none
		}
		ada, assets := sumForeignOutputs(outputs)
		required := map[string]*big.Int{}
		requested := new(big.Int)
		for _, payout := range order.Payouts {
			if ada[payout.Address] == nil || !payout.Expected.Covers(ada[payout.Address], assets[payout.Address]) {
				return none
			}
			if required[payout.Address] == nil {
				required[payout.Address] = new(big.Int)
			}
			required[payout.Address].Add(required[payout.Address], payout.Lovelace)
			requested.Add(requested, payout.Lovelace)
		}
		for address, q := range required {
			if ada[address].Cmp(q) < 0 {
				return none
			}
		}
		residual := new(big.Int).Sub(coins(input), requested)
		sellerPaid := false
		for address, q := range ada {
			if required[address] != nil || SameWallet(address, order.Seller) || q.Cmp(residual) < 0 {
				continue
			}
			if _, err := cardano.Address(address, network, true); err == nil {
				sellerPaid = true
			}
		}
		if !sellerPaid {
			return none
		}
	case "jab-v2-offer":
		if branch != 0 || !foreignJabNewTreasuries(fields) || order.JabOffer == nil {
			return none
		}
		sellerPaid := false
		for _, out := range outputs {
			if SameWallet(out.Address, order.Seller) || out.Datum != nil || out.DatumHash != "" || len(out.Assets) != 0 {
				continue
			}
			if _, err := cardano.Address(out.Address, network, true); err != nil {
				continue
			}
			plan, err := cardano.JabPlanAcceptOffer(order.JabOffer, coins(input), input.Assets, unit, out.Address, network)
			if err != nil || coins(out).Cmp(plan.SellerLovelace) < 0 || !foreignJabProvisionsPaid(plan, outputs) {
				continue
			}
			sellerPaid = true
			break
		}
		if !sellerPaid {
			return none
		}
	default:
		return none
	}
	return SpendEvidence{Action: "accept", Unit: unit}
}

func externalOutputMap(m provider.Match, produced []provider.Match) (map[uint32]cardano.UTxO, bool) {
	outputs := map[uint32]cardano.UTxO{}
	for _, row := range produced {
		out := row.UTxO()
		if out.Ref.TxHash != m.Spent.TxHash {
			return nil, false
		}
		if _, exists := outputs[out.Ref.Index]; exists {
			return nil, false
		}
		outputs[out.Ref.Index] = out
	}
	return outputs, true
}
