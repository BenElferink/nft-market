package provider

import (
	"context"
	"errors"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
	"strings"
)

// Resolve queries the node's current ledger, rather than using an indexer's
// potentially lagging availability view at the signing/submission boundary.
func (c *Client) Resolve(ctx context.Context, refs []cardano.Ref) ([]cardano.UTxO, error) {
	if c.Remote != nil {
		return c.Remote.Resolve(ctx, refs)
	}
	if len(refs) == 0 || len(refs) > 200 {
		return nil, errors.New("invalid ledger reference count")
	}
	wanted := map[string]bool{}
	query := []store.Document{}
	for _, r := range refs {
		if !cardano.Hash.MatchString(r.TxHash) || r.Index > 65535 || wanted[r.String()] {
			return nil, errors.New("invalid or duplicate ledger reference")
		}
		wanted[r.String()] = true
		query = append(query, store.Document{"transaction": store.Document{"id": r.TxHash}, "index": r.Index})
	}
	var rows []store.Document
	if err := c.RPC(ctx, "queryLedgerState/utxo", store.Document{"outputReferences": query}, &rows); err != nil {
		return nil, err
	}
	if len(rows) > len(refs) {
		return nil, errors.New("unexpected ledger outputs")
	}
	return c.decodeLedgerOutputs(rows, wanted, nil)
}

func (c *Client) decodeLedgerOutputs(rows []store.Document, wanted, addresses map[string]bool) ([]cardano.UTxO, error) {
	out := []cardano.UTxO{}
	seen := map[string]bool{}
	for _, r := range rows {
		transaction, _ := r["transaction"].(map[string]any)
		value, _ := r["value"].(map[string]any)
		ada, _ := value["ada"].(map[string]any)
		index, err := numberIndex(r["index"])
		if err != nil {
			return nil, err
		}
		u := cardano.UTxO{Ref: cardano.Ref{TxHash: store.String(transaction, "id"), Index: index}, Address: store.String(r, "address"), Lovelace: text(ada["lovelace"]), DatumHash: store.String(r, "datumHash"), Assets: []cardano.Asset{}}
		if (wanted != nil && !wanted[u.Ref.String()]) || (addresses != nil && !addresses[u.Address]) || seen[u.Ref.String()] || !cardano.Decimal.MatchString(u.Lovelace) || len(u.Lovelace) > 20 {
			return nil, errors.New("invalid ledger output identity or amount")
		}
		seen[u.Ref.String()] = true
		if _, err := cardano.Address(u.Address, c.Config.Public.Network, false); err != nil {
			return nil, err
		}
		if datum := store.String(r, "datum"); datum != "" {
			if _, err := cardano.Datum(datum); err != nil {
				return nil, err
			}
			u.Datum = datum
			u.DatumType = "inline"
		} else if u.DatumHash != "" {
			if !cardano.Hash.MatchString(u.DatumHash) {
				return nil, errors.New("invalid ledger datum hash")
			}
			u.DatumType = "hash"
		}
		if raw, present := r["script"]; present && raw != nil {
			script, ok := raw.(map[string]any)
			if !ok {
				return nil, errors.New("invalid ledger reference script")
			}
			ref := &cardano.Script{CBOR: store.String(script, "cbor"), Language: map[string]string{"native": "Native", "plutus:v1": "PlutusV1", "plutus:v2": "PlutusV2", "plutus:v3": "PlutusV3"}[store.String(script, "language")]}
			// Validate bounded bytes and the language before carrying the exact
			// reference script into continuation and minimum-value checks.
			if _, err := cardano.ScriptHash(ref); err != nil {
				return nil, err
			}
			u.ReferenceScript = ref
		}
		normalizedUnits := map[string]bool{}
		for p, raw := range value {
			if p == "ada" {
				continue
			}
			if !cardano.Policy.MatchString(p) {
				return nil, errors.New("invalid ledger asset policy")
			}
			assets, ok := raw.(map[string]any)
			if !ok {
				return nil, errors.New("invalid ledger assets")
			}
			for name, v := range assets {
				unit := strings.ToLower(p + name)
				quantity := text(v)
				if !cardano.Unit.MatchString(unit) || !cardano.Decimal.MatchString(quantity) || len(quantity) > 20 || normalizedUnits[unit] {
					return nil, errors.New("invalid ledger asset quantity")
				}
				normalizedUnits[unit] = true
				u.Assets = append(u.Assets, cardano.Asset{Unit: unit, Quantity: quantity})
			}
		}
		out = append(out, u)
	}
	return out, nil
}
func numberIndex(v any) (uint32, error) {
	raw := text(v)
	if !cardano.Decimal.MatchString(raw) {
		return 0, errors.New("invalid ledger output index")
	}
	var n uint64
	for _, c := range raw {
		n = n*10 + uint64(c-'0')
		if n > 65535 {
			return 0, errors.New("invalid ledger output index")
		}
	}
	return uint32(n), nil
}

// ResolveAddresses fetches a multi-address wallet in one authoritative ledger
// query rather than spending one public request (and hydration loop) per key.
func (c *Client) ResolveAddresses(ctx context.Context, addresses []string) ([]cardano.UTxO, error) {
	if c.Remote != nil {
		return c.Remote.ResolveAddresses(ctx, addresses)
	}
	if len(addresses) == 0 || len(addresses) > 200 {
		return nil, errors.New("invalid ledger address count")
	}
	allowed := map[string]bool{}
	for _, address := range addresses {
		if _, err := cardano.Address(address, c.Config.Public.Network, false); err != nil {
			return nil, err
		}
		if allowed[address] {
			return nil, errors.New("duplicate ledger address")
		}
		allowed[address] = true
	}
	var rows []store.Document
	if err := c.RPC(ctx, "queryLedgerState/utxo", store.Document{"addresses": addresses}, &rows); err != nil {
		return nil, err
	}
	if len(rows) > 5000 {
		return nil, errors.New("wallet lookup exceeds its safe limit")
	}
	return c.decodeLedgerOutputs(rows, nil, allowed)
}
