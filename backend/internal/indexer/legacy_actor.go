package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

// Only body required-signers name the V1 fill actor. Actual wallet/fee vkey
// witnesses are not body signers and cannot establish the seller's identity.
// Missing evidence on pre-retention rows leaves the fill unproven.
func (e *Engine) legacyFillActor(ctx context.Context, m provider.Match) (string, error) {
	if !e.historyEnabled() || e.DB == nil || m.Spent == nil || !cardano.Hash.MatchString(m.Spent.TxHash) || m.Spent.Slot <= 0 {
		return "", nil
	}
	tx, err := e.DB.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SET LOCAL statement_timeout='20s'"); err != nil {
		return "", err
	}
	var slot, created int64
	var ordinal *int32
	var successful bool
	var actors []string
	var actorJSON json.RawMessage
	var source provider.Match
	err = tx.QueryRow(ctx, `SELECT t.slot,t.transaction_index,t.spends_inputs,t.required_extra_signatories,o.created_slot,o.body
 FROM chain_history_transactions t JOIN chain_history_outputs o ON o.outref=$2
 AND o.spend_tx=t.transaction_id AND o.spent_slot=t.slot AND o.spent_tx_index=t.transaction_index
 AND o.created_tx_index IS NOT NULL AND (o.created_slot,o.created_tx_index)<(t.slot,t.transaction_index)
 WHERE t.transaction_id=$1`, m.Spent.TxHash, m.UTxO().Ref.String()).Scan(&slot, &ordinal, &successful, &actorJSON, &created, &source)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if len(actorJSON) > 128 || json.Unmarshal(actorJSON, &actors) != nil {
		return "", nil
	}
	if !successful || ordinal == nil || slot != m.Spent.Slot || len(actors) != 1 || !cardano.Policy.MatchString(actors[0]) || actors[0] != strings.ToLower(actors[0]) || source.Created == nil || source.Created.Slot != created || source.Spent == nil || source.Spent.TxHash != m.Spent.TxHash || source.Spent.Slot != slot || source.Spent.Hash != m.Spent.Hash || source.Spent.Redeemer != m.Spent.Redeemer || source.UTxO().Ref != m.UTxO().Ref || source.Address != m.Address || source.DatumHash != m.DatumHash || source.DatumType != m.DatumType || string(store.JSON(source.Value)) != string(store.JSON(m.Value)) {
		return "", nil
	}
	return actors[0], nil
}
