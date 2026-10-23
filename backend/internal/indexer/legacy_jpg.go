package indexer

import (
	"math/big"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
)

func legacyJPGFee(price, perMille *big.Int) *big.Int {
	// Ledger amounts must meet rational fee minima, so round upward exactly.
	fee := legacyJPGFeeNumerator(price, perMille)
	return fee.Add(fee, big.NewInt(999)).Quo(fee, big.NewInt(1000))
}

func legacyJPGFeeNumerator(price, perMille *big.Int) *big.Int {
	fee := new(big.Int).Mul(price, perMille)
	if fee.Cmp(big.NewInt(1000000000)) < 0 {
		fee.SetInt64(1000000000)
	}
	return fee
}

func (e *Engine) legacyJPGSaleEvidence(m provider.Match, input cardano.UTxO, branch uint64, fieldCount int, produced []provider.Match) SpendEvidence {
	none := SpendEvidence{}
	if branch != 0 || fieldCount != 0 || m.Spent == nil || !cardano.Hash.MatchString(m.Spent.TxHash) || m.Spent.Slot <= 0 {
		return none
	}
	pinned := false
	for _, venue := range e.Venues {
		if venue.Venue == "jpg-v2" && venue.Address == cardano.LegacyJPGAddress {
			pinned = true
		}
	}
	if !pinned {
		return none
	}
	outputs, valid := externalOutputMap(m, produced)
	if !valid {
		return none
	}
	return e.legacyAskSaleEvidence(input, branch, fieldCount, outputs)
}
