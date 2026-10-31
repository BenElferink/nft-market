package provider

import (
	"context"
	"errors"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
	"time"
)

// HolderSnapshot resolves every bounded holder hint at exactly one authenticated,
// acquired point. Closing the session releases acquired state even on cancellation.
func (c *Client) HolderSnapshot(ctx context.Context, refs []cardano.Ref, history ...Point) ([]cardano.UTxO, Point, error) {
	if c.Remote != nil {
		return c.Remote.HolderSnapshot(ctx, refs, history...)
	}
	var point Point
	if len(refs) < 1 || len(refs) > 4 {
		return nil, point, errors.New("invalid holder reference count")
	}
	wanted := map[string]bool{}
	query := []store.Document{}
	for _, r := range refs {
		if !cardano.Hash.MatchString(r.TxHash) || r.Index > 65535 || wanted[r.String()] {
			return nil, point, errors.New("invalid holder reference")
		}
		wanted[r.String()] = true
		query = append(query, store.Document{"transaction": store.Document{"id": r.TxHash}, "index": r.Index})
	}
	s, err := c.Connect(ctx)
	if err != nil {
		return nil, point, err
	}
	defer s.Close()
	if len(history) > 1 {
		return nil, point, errors.New("invalid history checkpoint")
	}
	if len(history) == 1 {
		checkpoint := history[0]
		if checkpoint.Slot <= 0 || !cardano.Hash.MatchString(checkpoint.Hash) {
			return nil, point, errors.New("invalid history checkpoint")
		}
		intersection, e := s.Call(ctx, "findIntersection", store.Document{"points": []any{store.Document{"slot": checkpoint.Slot, "id": checkpoint.Hash}}})
		if e != nil {
			return nil, point, e
		}
		held, _ := intersection["intersection"].(map[string]any)
		if store.Number(held, "slot") != checkpoint.Slot || store.String(held, "id") != checkpoint.Hash {
			return nil, point, errors.New("history checkpoint is not canonical")
		}
	}

	tip, err := s.Call(ctx, "queryLedgerState/tip", store.Document{})
	if err != nil {
		return nil, point, err
	}
	point.Slot = store.Number(tip, "slot")
	point.Hash = store.String(tip, "id")
	now, err := CurrentSlot(c.Config.Public.Network, time.Now())
	if len(history) == 1 && point.Slot < history[0].Slot {
		return nil, point, errors.New("holder point precedes canonical history")
	}
	if err != nil || point.Slot <= 0 || !cardano.Hash.MatchString(point.Hash) || point.Slot > now+30 || now-point.Slot > 900 {
		return nil, point, errors.New("holder ledger point stale")
	}
	acquired, err := s.Call(ctx, "acquireLedgerState", store.Document{"point": store.Document{"slot": point.Slot, "id": point.Hash}})
	if err != nil {
		return nil, point, err
	}
	held, _ := acquired["point"].(map[string]any)
	if store.String(acquired, "acquired") != "ledgerState" || store.Number(held, "slot") != point.Slot || store.String(held, "id") != point.Hash {
		return nil, point, errors.New("holder ledger point mismatch")
	}
	var rows []store.Document
	if err = s.CallInto(ctx, "queryLedgerState/utxo", store.Document{"outputReferences": query}, &rows); err != nil {
		return nil, point, err
	}
	if len(rows) > len(refs) {
		return nil, point, errors.New("unexpected holder outputs")
	}
	outputs, err := c.decodeLedgerOutputs(rows, wanted, nil)
	return outputs, point, err
}
