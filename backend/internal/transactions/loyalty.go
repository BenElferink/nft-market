package transactions

import (
	"context"
	"errors"
	"sort"

	"github.com/benelferink/nft-market/backend/internal/cardano"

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
		count = BuildFeeAssetCount(r.Intent.Build)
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

// BuildFeeAssetCount counts source operations for trading and newly created
// Aggro asks for migration. Focused asset projections never multiply a fee.
func BuildFeeAssetCount(b *Build) int {
	if b == nil {
		return 0
	}
	switch b.Action {
	case "list":
		return len(b.Items)
	case "buy", "unlist":
		return len(b.Listings)
	case "migrate":
		if len(b.Items) > 0 {
			return len(b.Items)
		}
	}
	return 1
}

// OutgoingWalletUnits excludes every reviewed native payment/target from
// holder evidence before a quote. Final body validation independently proves
// retained holder assets and all actual transfer obligations.
func OutgoingWalletUnits(b *Build) []string {
	if b == nil {
		return nil
	}
	units := map[string]bool{}
	add := func(unit string) {
		if cardano.Unit.MatchString(unit) {
			units[unit] = true
		}
	}
	order := func(m *cardano.MarketOrderManifest) {
		if m == nil {
			return
		}
		for _, p := range m.Obligations {
			for _, a := range p.Exact.Assets {
				add(a.Unit)
			}
		}
		for _, p := range m.WalletFunding {
			for _, a := range p.Value.Assets {
				add(a.Unit)
			}
		}
	}
	switch b.Action {
	case "list", "migrate":
		for _, item := range b.Items {
			add(item.Unit)
		}
	case "buy":
		for _, l := range b.Listings {
			order(l.MarketOrder)
			for _, a := range l.PriceAssets {
				add(a.Unit)
			}
		}
	case "accept-offer":
		add(b.AssetUnit)
		if b.Offer != nil {
			order(b.Offer.MarketOrder)
		}
	}
	for _, p := range b.SelectedPayments {
		for _, a := range p.Assets {
			add(a.Unit)
		}
	}
	out := make([]string, 0, len(units))
	for unit := range units {
		out = append(out, unit)
	}
	sort.Strings(out)
	return out
}
