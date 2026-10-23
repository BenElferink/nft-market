package indexer

import (
	"encoding/json"
	"math/big"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
)

var maxNativeEconomicQuantity = new(big.Int).Mul(new(big.Int).SetUint64(^uint64(0)), big.NewInt(256))

func hasNativeConsideration(value any) bool {
	raw := store.JSON(value)
	if len(raw) > 65536 {
		return false
	}
	var assets []cardano.Asset
	return json.Unmarshal(raw, &assets) == nil && len(assets) <= 256 && validNativeConsideration(assets)
}

// Zero ADA sales require an explicit nonempty authenticated native amount.
// Asset quantities remain raw integers in their original policy/name unit.
func validNativeConsideration(value []cardano.Asset) bool {
	if len(value) == 0 || len(value) > 256 {
		return false
	}
	seen := map[string]bool{}
	for _, asset := range value {
		// This is economic consideration across at most 256 ledger outputs,
		// not a single output Value. Bound text before bigint parsing while
		// retaining totals that are larger than one ledger Word64.
		if len(asset.Quantity) > 24 {
			return false
		}
		n, ok := new(big.Int).SetString(asset.Quantity, 10)
		if !ok || n.Sign() <= 0 || n.Cmp(maxNativeEconomicQuantity) > 0 || n.String() != asset.Quantity || !cardano.Unit.MatchString(asset.Unit) || len(asset.Unit) < 56 || asset.Unit != strings.ToLower(asset.Unit) || seen[asset.Unit] {
			return false
		}
		seen[asset.Unit] = true
	}
	return true
}

func proofConsideration(proof SpendEvidence, fallback any) bool {
	if len(proof.PriceAssets) > 0 && !validNativeConsideration(proof.PriceAssets) {
		return false
	}
	if proof.PriceLovelace == "" {
		return positiveAmount(fallback)
	}
	return positiveAmount(proof.PriceLovelace) || proof.PriceLovelace == "0" && validNativeConsideration(proof.PriceAssets)
}
