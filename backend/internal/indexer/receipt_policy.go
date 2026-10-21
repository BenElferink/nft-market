package indexer

import (
	"strings"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/registry"
)

// Receipt units remain ledger assets and wallet value. Only their use as a
// market target is excluded, across all venue decoders and sale classifiers.
func (e *Engine) isFeeReceiptPolicy(policy string) bool {
	network := e.Provider.Config.Public.Network
	keys := registry.FeeAuthorizationKeys(network)
	if release := e.Provider.Config.Public.Release; release != nil && release.Network == network && release.ServiceFeeVersion == "holder-v1" {
		keys = append(keys, release.FeeAuthorizationKeyHash)
	}
	for _, key := range keys {
		pinned, err := cardano.LegacyFeeReceiptPolicy(key)
		if err == nil && pinned == strings.ToLower(policy) {
			return true
		}
	}
	return false
}
