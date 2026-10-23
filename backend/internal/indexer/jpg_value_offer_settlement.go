package indexer

import (
	"context"
	"math/big"
	"sort"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
)

// ADA-only V2 offers have no traded source-native members. Reconstruct their
// requested members from complete canonical funding, never from a maker's gross
// output balance or a representative target. Unknown fees remain unknown sales.
func (e *Engine) jpgValueOfferHistoricalEvidence(ctx context.Context, match provider.Match, branch uint64, fieldCount int, produced []provider.Match) (SpendEvidence, error) {
	if branch != 1 || fieldCount != 0 {
		return SpendEvidence{}, nil
	}
	inputs, complete, err := e.singleValueHistoricalInputs(ctx, match, "jpg-v2-swap")
	if err != nil || !complete {
		return SpendEvidence{}, err
	}
	outputs, valid := externalOutputMap(match, produced)
	if !valid {
		return SpendEvidence{}, nil
	}
	fee, err := e.marketHistoricalFee(ctx, match)
	if err != nil || fee == nil {
		return SpendEvidence{}, err
	}
	for _, source := range inputs {
		if source.Ref == match.UTxO().Ref {
			return e.jpgValueOfferSaleEvidence(source, branch, fieldCount, outputs, inputs, fee), nil
		}
	}
	return SpendEvidence{}, nil
}

type jpgOfferNativeValue map[string]*big.Int

type jpgOfferRecipient struct {
	key       string
	addresses map[string]bool
	exact     jpgOfferNativeValue
	wildcards jpgOfferNativeValue
}

func addJPGOfferQuantity(value jpgOfferNativeValue, unit string, quantity *big.Int) {
	if value[unit] == nil {
		value[unit] = new(big.Int)
	}
	value[unit].Add(value[unit], quantity)
}

// The source program proves its ordered full-address obligations. Additional
// accounting proof establishes fresh net delivery to those recipient authorities
// and one distinct taker's net debit of every delivered raw unit. Exact and
// wildcard obligations are additive, even when they select the same unit.
func (e *Engine) jpgValueOfferSaleEvidence(source cardano.UTxO, branch uint64, fieldCount int, outputs map[uint32]cardano.UTxO, inputs []cardano.UTxO, fee *big.Int, ownerSource ...cardano.UTxO) SpendEvidence {
	none := SpendEvidence{}
	if branch != 1 || fieldCount != 0 || len(inputs) < 2 || len(inputs) > 256 || len(outputs) == 0 || len(outputs) > 256 || fee == nil || fee.Sign() < 0 || !fee.IsUint64() {
		return none
	}
	network := e.Provider.Config.Public.Network
	order, err := cardano.ParseJPGValueOffer(source, network)
	if err != nil {
		return none
	}

	var paired *cardano.UTxO
	pairOwner := ""
	if len(ownerSource) > 1 {
		return none
	}
	if len(ownerSource) == 1 {
		original := ownerSource[0]
		ask, e := cardano.ParseJPGPairedSource(original, network)
		if e != nil || original.Ref == source.Ref || ask.Manifest.MakerAuthority == order.Manifest.MakerAuthority {
			return none
		}
		paired, pairOwner = &original, ask.Manifest.MakerAuthority
	}
	foundPair := false
	// Keep address-specific contractual checks separate from authority-specific
	// net delivery. Two payout addresses sharing a key cannot reuse that key's
	// ordinary input balance as new consideration at either address.
	fullExact, fullWild := map[string]jpgOfferNativeValue{}, map[string]jpgOfferNativeValue{}
	fullADA := map[string]*big.Int{}
	takerADAObligations := map[string]*big.Int{}
	recipients := map[string]*jpgOfferRecipient{}
	excluded := map[string]bool{order.Manifest.MakerAuthority: true}
	for _, row := range order.Manifest.Obligations {
		if fullExact[row.Address] == nil {
			fullExact[row.Address], fullWild[row.Address], fullADA[row.Address] = jpgOfferNativeValue{}, jpgOfferNativeValue{}, new(big.Int)
		}
		fullADA[row.Address].Add(fullADA[row.Address], mustMarketQuantity(row.Exact.Lovelace))
		identity, key := "address:"+row.Address, ""
		if address, err := cardano.Address(row.Address, network, true); err == nil {
			key = address.PaymentKeyHash().String()
			identity = "key:" + key
			if len(row.Exact.Assets) > 0 || len(row.Wildcards) > 0 {
				excluded[key] = true
			} else {
				if takerADAObligations[key] == nil {
					takerADAObligations[key] = new(big.Int)
				}
				takerADAObligations[key].Add(takerADAObligations[key], mustMarketQuantity(row.Exact.Lovelace))
			}
		}
		if recipients[identity] == nil {
			recipients[identity] = &jpgOfferRecipient{key: key, addresses: map[string]bool{}, exact: jpgOfferNativeValue{}, wildcards: jpgOfferNativeValue{}}
		}
		recipient := recipients[identity]
		recipient.addresses[row.Address] = true
		for _, asset := range row.Exact.Assets {
			if e.isFeeReceiptPolicy(asset.Unit[:56]) {
				return none
			}
			q := mustMarketQuantity(asset.Quantity)
			addJPGOfferQuantity(fullExact[row.Address], asset.Unit, q)
			addJPGOfferQuantity(recipient.exact, asset.Unit, q)
		}
		for _, wildcard := range row.Wildcards {
			if e.isFeeReceiptPolicy(wildcard.PolicyID) {
				return none
			}
			q := mustMarketQuantity(wildcard.Quantity)
			addJPGOfferQuantity(fullWild[row.Address], wildcard.PolicyID, q)
			addJPGOfferQuantity(recipient.wildcards, wildcard.PolicyID, q)
		}
	}
	inputTotal, outputTotal := jpgOfferNativeValue{}, jpgOfferNativeValue{}
	inputADA, outputADA := new(big.Int), new(big.Int)
	walletInputs, walletOutputs := map[string]jpgOfferNativeValue{}, map[string]jpgOfferNativeValue{}
	seen, foundSource := map[cardano.Ref]bool{}, false
	for _, input := range inputs {
		if seen[input.Ref] || !fliprNativeValidOutputValue(input) {
			return none
		}
		seen[input.Ref] = true
		inputADA.Add(inputADA, input.Quantity("lovelace"))
		for _, asset := range input.Assets {
			addJPGOfferQuantity(inputTotal, asset.Unit, input.Quantity(asset.Unit))
		}
		if input.Ref == source.Ref {
			if string(store.JSON(input)) != string(store.JSON(source)) {
				return none
			}
			foundSource = true
			continue
		}

		key := ""
		if paired != nil && input.Ref == paired.Ref {
			if !tokenRiotSameHistoricalSource(input, *paired) {
				return none
			}
			key, foundPair = pairOwner, true
		} else {
			address, e := cardano.Address(input.Address, network, true)
			if e != nil {
				return none
			}
			key = address.PaymentKeyHash().String()
		}

		if walletInputs[key] == nil {
			walletInputs[key] = jpgOfferNativeValue{}
		}
		for _, asset := range input.Assets {
			addJPGOfferQuantity(walletInputs[key], asset.Unit, input.Quantity(asset.Unit))
		}
	}
	if !foundSource || paired != nil && !foundPair {
		return none
	}
	paid, paidADA := map[string]jpgOfferNativeValue{}, map[string]*big.Int{}
	for _, output := range outputs {
		if !fliprNativeValidOutputValue(output) {
			return none
		}
		outputADA.Add(outputADA, output.Quantity("lovelace"))
		for _, asset := range output.Assets {
			addJPGOfferQuantity(outputTotal, asset.Unit, output.Quantity(asset.Unit))
		}
		if !ordinaryValueOutput(output) {
			continue
		}
		if fullExact[output.Address] != nil {
			if paid[output.Address] == nil {
				paid[output.Address], paidADA[output.Address] = jpgOfferNativeValue{}, new(big.Int)
			}
			paidADA[output.Address].Add(paidADA[output.Address], output.Quantity("lovelace"))
			for _, asset := range output.Assets {
				addJPGOfferQuantity(paid[output.Address], asset.Unit, output.Quantity(asset.Unit))
			}
		}
		if address, err := cardano.Address(output.Address, network, true); err == nil {
			key := address.PaymentKeyHash().String()
			if walletOutputs[key] == nil {
				walletOutputs[key] = jpgOfferNativeValue{}
			}
			for _, asset := range output.Assets {
				addJPGOfferQuantity(walletOutputs[key], asset.Unit, output.Quantity(asset.Unit))
			}
		}
	}
	if new(big.Int).Sub(inputADA, outputADA).Cmp(fee) != 0 || len(inputTotal) != len(outputTotal) {
		return none
	}
	for unit, quantity := range inputTotal {
		if outputTotal[unit] == nil || outputTotal[unit].Cmp(quantity) != 0 {
			return none
		}
	}
	for address, exact := range fullExact {
		if paidADA[address] == nil || paidADA[address].Cmp(fullADA[address]) < 0 || !jpgOfferTargetsSatisfied(paid[address], exact, fullWild[address], false, nil) {
			return none
		}
	}
	members := jpgOfferNativeValue{}
	for _, recipient := range recipients {
		net := jpgOfferNativeValue{}
		if recipient.key != "" {
			// Ordinary change under another stake address still belongs to
			// the same authority. Credit it before subtracting all its inputs.
			for unit, q := range walletOutputs[recipient.key] {
				addJPGOfferQuantity(net, unit, q)
			}
		} else {
			for address := range recipient.addresses {
				for unit, q := range paid[address] {
					addJPGOfferQuantity(net, unit, q)
				}
			}
		}
		// Source native Value is empty by ParseJPGValueOffer. Subtract every
		// ordinary input at this payment authority, including another stake
		// address, before identifying newly acquired requested units.
		for unit, q := range walletInputs[recipient.key] {
			addJPGOfferQuantity(net, unit, new(big.Int).Neg(q))
		}
		if !jpgOfferTargetsSatisfied(net, recipient.exact, recipient.wildcards, true, members) {
			return none
		}
	}
	if len(members) == 0 || len(members) > 256 {
		return none
	}
	assets := make([]cardano.Asset, 0, len(members))
	for unit, q := range members {
		if q.Sign() <= 0 || q.Cmp(maxNativeEconomicQuantity) > 0 {
			return none
		}
		assets = append(assets, cardano.Asset{Unit: unit, Quantity: q.String()})
	}
	sort.Slice(assets, func(i, j int) bool { return assets[i].Unit < assets[j].Unit })
	taker, priced := "", false
	financialOutputs := jpgOfferFinancialOutputs(source, paired, pairOwner, outputs)
	for key, incoming := range walletInputs {

		requiredADA := new(big.Int).Set(order.Seller)
		// ADA-only obligations may legitimately pay the taker at another
		// original stake address. They are additive to residual proceeds;
		// neither one payout nor old wallet change can fund both roles.
		if aliased := takerADAObligations[key]; aliased != nil {
			requiredADA.Add(requiredADA, aliased)
		}
		if paired != nil {
			if key != pairOwner {
				continue
			}
			requiredADA.Add(requiredADA, paired.Quantity("lovelace"))
		}
		if excluded[key] {

			continue
		}
		complete := true
		for unit, required := range members {
			debit := new(big.Int)
			if incoming[unit] != nil {
				debit.Set(incoming[unit])
			}
			if walletOutputs[key][unit] != nil {
				debit.Sub(debit, walletOutputs[key][unit])
			}
			if debit.Cmp(required) < 0 {
				complete = false
				break
			}
		}
		if complete {
			if taker != "" {
				return none
			}
			taker = key
			priced = marketOrderNetADA(source, inputs, financialOutputs, key, fee, requiredADA)
		}
	}
	if taker == "" {
		return none
	}
	// Complete native acquisition and debit prove a C1 fill independently of
	// its financial price. Wallet-funded output minima can legitimately reduce
	// net ADA below the nominal seller allocation. Historical protocol parameters
	// are not retained, so neither padding nor arbitrary overpayment offsets it.
	if !priced {
		return SpendEvidence{Action: "accept-unpriced", Unit: assets[0].Unit, OrderID: order.Manifest.OrderID, Members: assets}
	}
	return SpendEvidence{Action: "accept", Unit: assets[0].Unit, OrderID: order.Manifest.OrderID, Members: assets, PriceLovelace: order.Price.String()}
}

// A wildcard quantity is additional to every exact unit. For historical member
// attribution its actual residual units must be unambiguous; excess raw units
// at a wildcard recipient are not silently counted as extra economic delivery.
func jpgOfferTargetsSatisfied(value, exact, wildcards jpgOfferNativeValue, identify bool, members jpgOfferNativeValue) bool {
	for unit, required := range exact {
		if value[unit] == nil || value[unit].Cmp(required) < 0 {
			return false
		}
		if identify {
			addJPGOfferQuantity(members, unit, required)
		}
	}
	for policy, required := range wildcards {
		total := new(big.Int)
		residuals := jpgOfferNativeValue{}
		for unit, quantity := range value {
			if unit[:56] != policy {
				continue
			}
			q := new(big.Int).Set(quantity)
			if exact[unit] != nil {
				q.Sub(q, exact[unit])
			}
			if q.Sign() < 0 {
				return false
			}
			if q.Sign() > 0 {
				total.Add(total, q)
				residuals[unit] = q
			}
		}
		if total.Cmp(required) < 0 || identify && total.Cmp(required) != 0 {
			return false
		}
		if identify {
			for unit, q := range residuals {
				addJPGOfferQuantity(members, unit, q)
			}
		}
	}
	return true
}
