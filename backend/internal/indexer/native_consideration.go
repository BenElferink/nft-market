package indexer

import (
	"encoding/json"
	"math/big"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
)

func hasNativeConsideration(value any) bool {
	raw := store.JSON(value)
	if len(raw)>65536 { return false }
	var assets []cardano.Asset
	return json.Unmarshal(raw,&assets)==nil && len(assets)<=256 && validNativeConsideration(assets)
}

// Zero ADA sales require an explicit nonempty authenticated native amount.
// Asset quantities remain raw integers in their original policy/name unit.
func validNativeConsideration(value []cardano.Asset) bool {
	if len(value) == 0 {
		return false
	}
	seen := map[string]bool{}
	for _, asset := range value {
		n, ok := new(big.Int).SetString(asset.Quantity, 10)
		if !ok || n.Sign() <= 0 || !n.IsUint64() || n.String() != asset.Quantity || !cardano.Unit.MatchString(asset.Unit) || len(asset.Unit) < 56 || asset.Unit != strings.ToLower(asset.Unit) || seen[asset.Unit] {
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
