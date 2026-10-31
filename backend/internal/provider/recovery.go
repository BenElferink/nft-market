package provider

import (
	"context"
	"errors"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
)

// ExpiredUnspent proves non-settlement only at one acquired ledger snapshot
// after the body's TTL, with every spending input still unspent. A missing
// indexer transaction, local clock expiry or provider error is never that proof.
// https://ogmios.dev/mini-protocols/local-state-query/
func (c *Client) ExpiredUnspent(ctx context.Context, tx *cardano.Transaction) (bool, error) {
	if c.Remote != nil {
		return c.Remote.ExpiredUnspent(ctx, tx)
	}
	inputs := tx.Ledger.Inputs()
	if len(inputs) == 0 || len(inputs) > 200 || tx.Ledger.TTL() == 0 {
		return false, errors.New("invalid recovery transaction")
	}
	s, err := c.Connect(ctx)
	if err != nil {
		return false, err
	}
	defer s.Close()
	point, err := s.Call(ctx, "queryLedgerState/tip", store.Document{})
	if err != nil {
		return false, err
	}
	slot := store.Number(point, "slot")
	hash := store.String(point, "id")
	now, err := CurrentSlot(c.Config.Public.Network, time.Now())
	if err != nil || slot <= 0 || !cardano.Hash.MatchString(hash) || slot > now+30 || now-slot > 900 {
		return false, errors.New("recovery ledger point is unavailable or stale")
	}
	if uint64(slot) <= tx.Ledger.TTL() {
		return false, nil
	}
	acquired, err := s.Call(ctx, "acquireLedgerState", store.Document{"point": store.Document{"slot": slot, "id": hash}})
	if err != nil {
		return false, err
	}
	held, _ := acquired["point"].(map[string]any)
	if store.String(acquired, "acquired") != "ledgerState" || store.Number(held, "slot") != slot || store.String(held, "id") != hash {
		return false, errors.New("recovery acquired a different ledger point")
	}
	wanted := map[string]bool{}
	query := []store.Document{}
	for _, in := range inputs {
		ref := cardano.Ref{TxHash: in.Id().String(), Index: in.Index()}
		if wanted[ref.String()] {
			return false, errors.New("duplicate recovery input")
		}
		wanted[ref.String()] = true
		query = append(query, store.Document{"transaction": store.Document{"id": ref.TxHash}, "index": ref.Index})
	}
	var rows []store.Document
	if err = s.CallInto(ctx, "queryLedgerState/utxo", store.Document{"outputReferences": query}, &rows); err != nil {
		return false, err
	}
	if len(rows) != len(inputs) {
		return false, nil
	}
	resolved, err := c.decodeLedgerOutputs(rows, wanted, nil)
	if err != nil {
		return false, err
	}
	return len(resolved) == len(inputs), nil
}
