package indexer

import (
	"context"
	"math/big"
	"sort"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
)

// jpgGeneralHistoricalEvidence tries the complete-Value proof, then the ordinary
// buy proof. Buyer wallet outputs are not retained history, and the contract
// does not require the listing's own ADA to return to the seller, so real buys
// rarely satisfy the first.
func (e *Engine) jpgGeneralHistoricalEvidence(ctx context.Context, match provider.Match, branch uint64, fields int, produced []provider.Match) (SpendEvidence, error) {
	proof, err := e.jpgStrictGeneralEvidence(ctx, match, branch, fields, produced)
	if err != nil || proof.Action != "" {
		return proof, err
	}
	// Without funding the canonical spending map still names every script input.
	_, inputs, _, complete, err := e.jpgV2HistoricalInputs(ctx, match)
	if err != nil || !complete {
		return SpendEvidence{}, err
	}
	var source *cardano.UTxO
	scripts := 0
	for i, input := range inputs {
		if _, err := cardano.Address(input.Address, e.Provider.Config.Public.Network, true); err == nil {
			continue
		}
		scripts++
		if input.Ref == match.UTxO().Ref {
			source = &inputs[i]
		}
	}
	var empty bool
	err = e.DB.Pool.QueryRow(ctx, `SELECT COALESCE(transaction_mint::jsonb='{}'::jsonb,false) FROM chain_history_transactions WHERE transaction_id=$1`, match.Spent.TxHash).Scan(&empty)
	if err != nil || !empty || scripts != 1 || source == nil {
		return SpendEvidence{}, err
	}
	outputs, valid := externalOutputMap(match, produced)
	if !valid {
		return SpendEvidence{}, nil
	}
	return e.jpgGeneralSaleEvidence(*source, branch, fields, outputs, nil), nil
}

func (e *Engine) jpgStrictGeneralEvidence(ctx context.Context, match provider.Match, branch uint64, fields int, produced []provider.Match) (SpendEvidence, error) {
	_, inputs, _, complete, err := e.jpgV2HistoricalInputs(ctx, match, true)
	if err != nil || !complete {
		return SpendEvidence{}, err
	}
	scripts := 0
	var source *cardano.UTxO
	for i, input := range inputs {
		if _, err := cardano.Address(input.Address, e.Provider.Config.Public.Network, true); err == nil {
			continue
		}
		scripts++
		if input.Ref == match.UTxO().Ref {
			source = &inputs[i]
		}
	}
	if scripts != 1 || source == nil {
		return SpendEvidence{}, nil
	}
	outputs, valid := externalOutputMap(match, produced)
	if !valid {
		return SpendEvidence{}, nil
	}
	return e.jpgGeneralSaleEvidence(*source, branch, fields, outputs, inputs), nil
}

// Ordered obligations are summed only for their exact full recipient. Native
// wildcard residuals remain additive after named requirements. Neither owner
// refunds nor output-minimum funding becomes economic consideration.
func (e *Engine) jpgGeneralSaleEvidence(source cardano.UTxO, branch uint64, fields int, outputs map[uint32]cardano.UTxO, inputs []cardano.UTxO) SpendEvidence {
	none := SpendEvidence{}
	if branch != 1 || fields != 0 {
		return none
	}
	order, err := cardano.ParseJPGGeneralValue(source, e.Provider.Config.Public.Network)
	if err != nil {
		return none
	}
	manifest := order.Manifest
	wanted, paid := map[string]map[string]*big.Int{}, map[string]map[string]*big.Int{}
	wildcards := map[string]map[string]*big.Int{}
	recipients := map[string]bool{}
	add := func(into map[string]map[string]*big.Int, address, unit string, quantity *big.Int) {
		if into[address] == nil {
			into[address] = map[string]*big.Int{}
		}
		if into[address][unit] == nil {
			into[address][unit] = new(big.Int)
		}
		into[address][unit].Add(into[address][unit], quantity)
	}
	for _, payout := range manifest.Obligations {
		if a, err := cardano.Address(payout.Address, "mainnet", true); err == nil {
			recipients[a.PaymentKeyHash().String()] = true
		}
		amount, _ := new(big.Int).SetString(payout.Exact.Lovelace, 10)
		add(wanted, payout.Address, "", amount)
		for _, asset := range payout.Exact.Assets {
			if e.isFeeReceiptPolicy(asset.Unit[:56]) {
				return none
			}
			q, _ := new(big.Int).SetString(asset.Quantity, 10)
			add(wanted, payout.Address, asset.Unit, q)
		}
		for _, policy := range payout.Wildcards {
			if e.isFeeReceiptPolicy(policy.PolicyID) {
				return none
			}
			q, _ := new(big.Int).SetString(policy.Quantity, 10)
			add(wildcards, payout.Address, policy.PolicyID, q)
		}
	}
	// Nil inputs select the ordinary buy proof: datum payouts only, for one NFT
	// sold for ADA.
	if inputs != nil {
		coins, _ := new(big.Int).SetString(source.Lovelace, 10)
		add(wanted, manifest.RefundAddress, "", coins)
	}
	for _, out := range outputs {
		if !fliprNativeValidOutputValue(out) {
			return none
		}
		if out.DatumType == "inline" || out.DatumHash != "" || out.Datum != nil || out.ReferenceScript != nil {
			continue
		}
		if wanted[out.Address] != nil {
			add(paid, out.Address, "", out.Quantity("lovelace"))
			for _, asset := range out.Assets {
				q, _ := new(big.Int).SetString(asset.Quantity, 10)
				add(paid, out.Address, asset.Unit, q)
			}
		}

	}
	price := map[string]*big.Int{}
	for address, value := range wanted {
		for unit, q := range value {
			if q.Sign() > 0 && (paid[address] == nil || paid[address][unit] == nil || paid[address][unit].Cmp(q) < 0) {
				return none
			}
			if unit != "" {
				if price[unit] == nil {
					price[unit] = new(big.Int)
				}
				price[unit].Add(price[unit], q)
			}
		}
		for policy, wildcard := range wildcards[address] {
			residual := new(big.Int)
			for unit, amount := range paid[address] {
				if len(unit) < 56 || unit[:56] != policy {
					continue
				}
				q := new(big.Int).Set(amount)
				if named := value[unit]; named != nil {
					q.Sub(q, named)
				}
				if q.Sign() < 0 {
					return none
				}
				residual.Add(residual, q)
				if price[unit] == nil {
					price[unit] = new(big.Int)
				}
				price[unit].Add(price[unit], q)
			}
			if residual.Cmp(wildcard) != 0 {
				return none
			}
		}
	}
	assets := []cardano.Asset{}
	for unit, q := range price {
		if q.Sign() > 0 {
			assets = append(assets, cardano.Asset{Unit: unit, Quantity: q.String()})
		}
	}
	sort.Slice(assets, func(i, j int) bool { return assets[i].Unit < assets[j].Unit })
	recipients[manifest.MakerAuthority] = true
	if inputs == nil {
		if len(assets) > 0 || order.Price.Sign() <= 0 || !deliveredToNewKey(e.Provider.Config.Public.Network, manifest.Offered, outputs, recipients) {
			return none
		}
	} else if _, valid := marketOrderNetBuyer(source, inputs, outputs, manifest.Offered, assets, recipients); !valid {
		return none
	}
	if order.Price.Sign() == 0 && !validNativeConsideration(assets) {
		return none
	}
	return SpendEvidence{Action: "buy", Unit: manifest.Offered[0].Unit, OrderID: manifest.OrderID, Members: append([]cardano.Asset{}, manifest.Offered...), PriceLovelace: order.Price.String(), PriceAssets: assets}
}

// deliveredToNewKey proves delivery without the buyer's inputs: the source holds
// the only copy of one NFT, which must reach a key that is neither the maker nor
// a payee.
func deliveredToNewKey(network string, offered []cardano.Asset, outputs map[uint32]cardano.UTxO, excluded map[string]bool) bool {
	if len(offered) != 1 || offered[0].Quantity != "1" {
		return false
	}
	delivered := 0
	for _, out := range outputs {
		q := out.Quantity(offered[0].Unit)
		if q.Sign() == 0 {
			continue
		}
		a, err := cardano.Address(out.Address, network, true)
		if err != nil || q.Cmp(big.NewInt(1)) != 0 || excluded[a.PaymentKeyHash().String()] {
			return false
		}
		delivered++
	}
	return delivered == 1
}
