package provider

import (
	"context"
	"errors"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
)

// OwnerSnapshot treats the exact-unit index response only as bounded outref
// hints. Ownership, value and datum come from one fresh acquired ledger point
// on a network-authenticated session, never from indexer addresses or metadata.
// An empty index response is unknown, not a proof that the asset has no owner.
func (c *Client) OwnerSnapshot(ctx context.Context, unit string) ([]cardano.UTxO, error) {
	if c.Remote != nil {
		return c.Remote.OwnerSnapshot(ctx, unit)
	}
	if !cardano.Unit.MatchString(unit) {
		return nil, errors.New("invalid owner asset unit")
	}
	hints, err := c.RawByUnit(ctx, unit)
	if err != nil {
		return nil, err
	}
	if len(hints) == 0 {
		return []cardano.UTxO{}, nil
	}
	if len(hints) > 4 {
		return nil, errors.New("owner candidate count exceeds bound")
	}
	refs := make([]cardano.Ref, len(hints))
	for i, hint := range hints {
		refs[i] = hint.Ref
	}
	outputs, _, err := c.holderSnapshot(ctx, refs, true)
	if err != nil {
		return nil, err
	}
	// A stale or incomplete hint set must not turn one remaining candidate into
	// an authoritative owner. The caller may retry after the index catches up.
	if len(outputs) != len(refs) {
		return nil, errors.New("owner candidates no longer available at ledger point")
	}
	for _, output := range outputs {
		if output.Quantity(unit).Sign() <= 0 {
			return nil, errors.New("owner ledger output does not hold asset")
		}
	}
	return outputs, nil
}

// Ownership needs exact ledger identity/value, not application decoding of an
// unrelated wallet datum or a reference script. Keep the signing decoder strict.
func (c *Client) decodeOwnerLedgerOutputs(rows []store.Document, wanted map[string]bool) ([]cardano.UTxO, error) {
	clean := make([]store.Document, len(rows))
	for i, row := range rows {
		clean[i] = store.Document{}
		for k, v := range row {
			if k != "datum" && k != "datumHash" && k != "script" {
				clean[i][k] = v
			}
		}
	}
	outputs, err := c.decodeLedgerOutputs(clean, wanted, nil)
	if err != nil {
		return nil, err
	}
	for i := range outputs {
		if _, err := cardano.Address(outputs[i].Address, c.Config.Public.Network, true); err == nil {
			continue
		}
		// Preserve bounded opaque ledger datum bytes for the API's recognized-venue
		// decoder. Unknown script custody never becomes a wallet ownership claim.
		datum := store.String(rows[i], "datum")
		if datum != "" {
			if _, err := cardano.Bytes(datum); err != nil {
				return nil, err
			}
			outputs[i].Datum = datum
			outputs[i].DatumType = "inline"
		} else if hash := store.String(rows[i], "datumHash"); hash != "" {
			if !cardano.Hash.MatchString(hash) {
				return nil, errors.New("invalid owner ledger datum hash")
			}
			outputs[i].DatumHash = hash
			outputs[i].DatumType = "hash"
		}
	}
	return outputs, nil
}
