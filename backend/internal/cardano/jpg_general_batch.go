package cardano

import "errors"

// JPGGeneralBatchPaymentSelections gives each source its own original payout
// indexes. Wire indexes flatten obligations in the explicitly selected source
// order; a row can therefore satisfy exactly one source/payout/policy contract.
func JPGGeneralBatchPaymentSelections(manifests []MarketOrderManifest, selected []MarketOrderPaymentSelection) ([][]MarketOrderPaymentSelection, error) {
	if len(manifests) < 1 || len(manifests) > 2 {
		return nil, errors.New("JPG Value batch requires one or two exact sources")
	}
	result := make([][]MarketOrderPaymentSelection, len(manifests))
	seen := map[Ref]bool{}
	var count uint32
	for _, m := range manifests {
		if m.Network != "mainnet" || m.Profile != "jpg-v2-swap" || seen[m.Source.Ref] {
			return nil, errors.New("JPG Value batch repeats a source or mixes deployments")
		}
		if err := ValidateMarketOrderManifest(m); err != nil {
			return nil, err
		}
		seen[m.Source.Ref] = true
		count += uint32(len(m.Obligations))
	}
	for _, row := range selected {
		if row.PayoutIndex >= count {
			return nil, errors.New("JPG batch selection has no original source payout")
		}
		var offset uint32
		for i, m := range manifests {
			end := offset + uint32(len(m.Obligations))
			if row.PayoutIndex < end {
				copy := row
				copy.PayoutIndex -= offset
				copy.Assets = append([]Asset{}, row.Assets...)
				result[i] = append(result[i], copy)
				break
			}
			offset = end
		}
	}
	for i, m := range manifests {
		if _, err := ResolveMarketOrderPayments(m, result[i]); err != nil {
			return nil, err
		}
	}
	return result, nil
}
