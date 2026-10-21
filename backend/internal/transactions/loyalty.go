package transactions

import (
	"context"
	"errors"

	"github.com/benelferink/nft-market/backend/internal/loyalty"
)

// feeOperation fingerprints only the operation, never balancing inputs, change,
// presentation payouts or a client-claimed tier. Settlement independently checks
// the entire operation against the live inputs and finished ledger outputs.
func feeOperation(r Request, registry *RegistryOperation) (string, int, error) {
	var operation any
	count := 1
	if registry != nil {
		if registry.Action == "initialize" {
			return "", 0, nil
		}
		operation = registry
	} else {
		if r.Intent.Build == nil {
			return "", 0, errors.New("fee operation is missing")
		}
		operation = r.Intent.Build
		switch r.Intent.Build.Action {
		case "list":
			count = len(r.Intent.Build.Items)
		case "buy", "unlist":
			count = len(r.Intent.Build.Listings)
		}
	}
	if count < 1 || count > 10 {
		return "", 0, errors.New("fee operation must contain one to ten assets")
	}
	fingerprint, err := loyalty.Fingerprint(operation)
	return fingerprint, count, err
}

func (s Service) feeQuote(ctx context.Context, r Request, registry *RegistryOperation, bodyHash string, ttl uint64) (loyalty.ValidatedQuote, error) {
	needsService, policyErr := serviceRequired(r, registry)
	if policyErr != nil {
		return loyalty.ValidatedQuote{}, policyErr
	}
	if !needsService || s.Loyalty == nil {
		return loyalty.ValidatedQuote{}, nil
	}
	fingerprint, count, err := feeOperation(r, registry)
	if err != nil {
		return loyalty.ValidatedQuote{}, err
	}
	return s.Loyalty.ValidateQuote(ctx, r.FeeQuoteID, s.Network, s.Release.ID, r.Wallet.ChangeAddress, fingerprint, count, bodyHash, int64(ttl))
}
