package indexer

import (
	"context"
	"github.com/benelferink/nft-market/backend/internal/provider"
)

// The same original C0 group can contain two ADA offers or one native source
// and one ADA offer. No offer target is treated as a returned source asset.
func (e *Engine) jpgOwnerCancelBatchHistoricalEvidence(ctx context.Context, match provider.Match, branch uint64, fields int, produced []provider.Match) (SpendEvidence, bool, error) {
	if branch != 0 || fields != 0 {
		return SpendEvidence{}, false, nil
	}
	history, handled, valid, err := e.jpgGeneralBatchHistoricalInputs(ctx, match, branch, true)
	if err != nil || !handled || !valid {
		return SpendEvidence{}, handled, err
	}
	hasADA := false
	for _, in := range history.Inputs {
		if _, ok := history.Sources[in.Ref]; ok && len(in.Assets) == 0 {
			hasADA = true
		}
	}
	if !hasADA {
		return SpendEvidence{}, false, nil
	}
	outputs, valid := externalOutputMap(match, produced)
	if !valid {
		return SpendEvidence{}, true, nil
	}
	fee, err := e.marketHistoricalFee(ctx, match)
	if err != nil || fee == nil {
		return SpendEvidence{}, true, err
	}
	proofs, valid := e.jpgGeneralBatchSaleEvidence(history, 0, outputs, fee)
	if !valid {
		return SpendEvidence{}, true, nil
	}
	return proofs[match.UTxO().Ref], true, nil
}
