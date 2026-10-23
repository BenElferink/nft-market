package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/jackc/pgx/v5"
)

// Bound Offering orders name an original ask. The retained exact outref proves
// the NFT preimage even after that ask is spent, permitting safe cancellation.
func (e *Engine) tokenRiotOriginalTarget(ctx context.Context, source cardano.UTxO) (*cardano.UTxO, error) {
	order, err := cardano.AuthenticateTokenRiotCompleteOrder(source, e.Provider.Config.Public.Network)
	if err != nil || order.Datum.Kind != "offer" || order.Datum.Target == nil {
		return nil, err
	}
	target := *order.Datum.Target
	if e.historyEnabled() && e.DB != nil {
		var row provider.Match
		err = e.DB.Pool.QueryRow(ctx, `SELECT t.body FROM chain_history_outputs t JOIN chain_history_outputs o ON o.outref=$2 WHERE t.outref=$1 AND t.created_tx_index IS NOT NULL AND o.created_tx_index IS NOT NULL AND (t.created_slot,t.created_tx_index)<(o.created_slot,o.created_tx_index)`, target.String(), source.Ref.String()).Scan(&row)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, errors.New("Token Riot original target preimage is unavailable")
		}
		if err != nil {
			return nil, err
		}
		u := row.UTxO()
		if u.Ref != target {
			return nil, errors.New("Token Riot target outref differs")
		}
		return &u, nil
	}
	row, err := e.marketLiveRef(ctx, target)
	if err != nil {
		return nil, err
	}
	if len(row) != 1 {
		return nil, errors.New("Token Riot target preimage is unavailable")
	}
	u := row[0]
	if u.Ref != target || u.CreatedSlot <= 0 || source.CreatedSlot <= u.CreatedSlot {
		return nil, errors.New("Token Riot target ordering is unavailable")
	}
	return &u, nil
}

// Only complete canonical successful transaction metadata can authenticate a
// pair. Every source is resolved by exact retained outref; no live substitute.
func (e *Engine) tokenRiotHistoricalPair(ctx context.Context, m provider.Match) (*cardano.UTxO, *cardano.UTxO, error) {
	if !e.historyEnabled() || e.DB == nil || m.Spent == nil {
		return nil, nil, nil
	}
	tx, err := e.DB.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SET LOCAL statement_timeout='20s'"); err != nil {
		return nil, nil, err
	}
	var slot int64
	var ordinal *int32
	var success bool
	var refsRaw, redsRaw, signersRaw json.RawMessage
	err = tx.QueryRow(ctx, `SELECT slot,transaction_index,spends_inputs,spending_inputs,spending_redeemers,required_extra_signatories FROM chain_history_transactions WHERE transaction_id=$1`, m.Spent.TxHash).Scan(&slot, &ordinal, &success, &refsRaw, &redsRaw, &signersRaw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	refs, ok := canonicalSpendingRefs(refsRaw, m.UTxO().Ref)
	if !ok || !success || ordinal == nil || slot != m.Spent.Slot {
		return nil, nil, nil
	}
	var redeemers map[string]string
	var signers []string
	if len(redsRaw) > 8192 || json.Unmarshal(redsRaw, &redeemers) != nil || len(redeemers) != 2 || len(signersRaw) > 16000 || json.Unmarshal(signersRaw, &signers) != nil {
		return nil, nil, nil
	}
	for key, raw := range redeemers {
		index, e := strconv.Atoi(key)
		if e != nil || strconv.Itoa(index) != key || index < 0 || index >= len(refs) {
			return nil, nil, nil
		}
		red, e := cardano.ParseTokenRiotRedeemer(raw)
		if e != nil || red.Kind != "acceptOffer" && red.Kind != "completeOffer" {
			return nil, nil, nil
		}
	}
	// Canonical successful execution of the pinned program proves exactly two
	// inline inputs. Both script outrefs must resolve; ordinary non-redeemer
	// funding refs need not be retained by the market history index.
	rows, err := tx.Query(ctx, `SELECT outref,body,created_slot,created_tx_index,spent_tx_index FROM chain_history_outputs WHERE outref=ANY($1::text[]) ORDER BY outref LIMIT 257`, refs)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var ask, offer *cardano.UTxO
	var askRedeemer, offerRedeemer *cardano.TokenRiotRedeemer
	inlineCount := 0
	found := false
	for rows.Next() {
		var outref string
		var row provider.Match
		var created int64
		var createdOrdinal, spentOrdinal *int32
		if err = rows.Scan(&outref, &row, &created, &createdOrdinal, &spentOrdinal); err != nil {
			return nil, nil, err
		}
		u := row.UTxO()
		if u.Ref.String() != outref || row.Created == nil || row.Created.Slot != created || createdOrdinal == nil || !historyPositionBefore(created, *createdOrdinal, slot, *ordinal) || spentOrdinal == nil || *spentOrdinal != *ordinal || row.Spent == nil || row.Spent.TxHash != m.Spent.TxHash || row.Spent.Slot != slot || row.Spent.Hash != m.Spent.Hash {
			return nil, nil, nil
		}
		index := -1
		for i, ref := range refs {
			if ref == outref {
				index = i
			}
		}
		if index < 0 {
			return nil, nil, nil
		}
		raw, scriptInput := redeemers[strconv.Itoa(index)]
		if outref == m.UTxO().Ref.String() {
			found = raw == m.Spent.Redeemer && row.Spent.Redeemer == m.Spent.Redeemer
		}
		if u.DatumType == "inline" {
			inlineCount++
			if u.Address != m.Address {
				return nil, nil, nil
			}
		}
		if !scriptInput {
			if _, err := cardano.Address(u.Address, e.Provider.Config.Public.Network, true); err != nil {
				return nil, nil, nil
			}
			continue
		}
		if u.Address != m.Address || row.Spent.Redeemer != raw || row.Spent.InputIndex == nil || int(*row.Spent.InputIndex) != index {
			return nil, nil, nil
		}
		auth, e := cardano.AuthenticateTokenRiotCompleteOrder(u, e.Provider.Config.Public.Network)
		if e != nil {
			return nil, nil, nil
		}
		red, e := cardano.ParseTokenRiotRedeemer(raw)
		if e != nil {
			return nil, nil, nil
		}
		copy := u
		if auth.Datum.Kind == "ask" {
			if ask != nil {
				return nil, nil, nil
			}
			ask = &copy
			askRedeemer = red
		} else {
			if offer != nil {
				return nil, nil, nil
			}
			offer = &copy
			offerRedeemer = red
		}
	}
	if err = rows.Err(); err != nil {
		return nil, nil, err
	}
	if !found || inlineCount != 2 || ask == nil || offer == nil || askRedeemer == nil || askRedeemer.Kind != "acceptOffer" || askRedeemer.Offer == nil || *askRedeemer.Offer != offer.Ref || offerRedeemer == nil || offerRedeemer.Kind != "completeOffer" {
		return nil, nil, nil
	}
	auth, err := cardano.AuthenticateTokenRiotCompleteOrder(*ask, e.Provider.Config.Public.Network)
	if err != nil {
		return nil, nil, nil
	}
	signed := false
	for _, key := range signers {
		if key == auth.Datum.Owner.Payment {
			signed = true
		}
	}
	if !signed {
		return nil, nil, nil
	}
	return ask, offer, nil
}
