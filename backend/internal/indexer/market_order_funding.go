package indexer

import (
	"context"
	"encoding/json"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/jackc/pgx/v5"
	"strings"
)

// appendRetainedFunding resolves only missing canonical spending outrefs from
// their exact retained creator transaction. Selective output indexing need not
// duplicate ordinary wallet outputs already present in that immutable body.
// Missing creator retention remains missing evidence; no live lookup, inferred
// balance, address search or unrelated transaction can replace it.
func appendRetainedFunding(ctx context.Context, tx pgx.Tx, refs []string, inputs []cardano.UTxO, spentSlot int64, spentOrdinal int32, network string) ([]cardano.UTxO, bool, error) {
	if len(refs) == 0 || len(refs) > 256 || len(inputs) > len(refs) {
		return inputs, false, nil
	}
	known := map[string]bool{}
	for _, input := range inputs {
		known[input.Ref.String()] = true
	}
	missing := map[string]bool{}
	expected := map[string]bool{}
	creators := []string{}
	seenCreator := map[string]bool{}
	for _, ref := range refs {
		if known[ref] {
			continue
		}
		parts := strings.Split(ref, "#")
		if len(parts) != 2 || !cardano.Hash.MatchString(parts[0]) {
			return inputs, false, nil
		}
		missing[ref] = true
		expected[ref] = true
		if !seenCreator[parts[0]] {
			creators = append(creators, parts[0])
			seenCreator[parts[0]] = true
		}
	}
	if len(missing) == 0 {
		return inputs, true, nil
	}
	rows, err := tx.Query(ctx, `SELECT t.transaction_id,t.slot,t.transaction_index,t.spends_inputs,t.outputs FROM chain_history_transactions t WHERE t.transaction_id=ANY($1::text[]) ORDER BY t.transaction_id LIMIT 257`, creators)
	if err != nil {
		return inputs, false, err
	}
	defer rows.Close()
	size := 0
	for rows.Next() {
		var hash string
		var slot int64
		var ordinal *int32
		var successful bool
		var raw json.RawMessage
		if err = rows.Scan(&hash, &slot, &ordinal, &successful, &raw); err != nil {
			return inputs, false, err
		}
		size += len(raw)
		if size > 8000000 {
			return inputs, false, provider.ErrMatchOverflow
		}
		if !successful || ordinal == nil || !historyPositionBefore(slot, *ordinal, spentSlot, spentOrdinal) {
			return inputs, false, nil
		}
		var outputs []provider.Match
		if json.Unmarshal(raw, &outputs) != nil || len(outputs) > 65536 {
			return inputs, false, nil
		}
		found := map[string]bool{}
		for index, out := range outputs {
			ref := out.UTxO().Ref.String()
			if !expected[ref] {
				continue
			}
			if found[ref] || out.TxHash != hash || out.Index != uint32(index) || out.Created == nil || out.Created.Slot != slot || !cardano.Hash.MatchString(out.Created.Hash) || out.Spent != nil {
				return inputs, false, nil
			}
			found[ref] = true
			u := out.UTxO()
			if _, e := cardano.Address(u.Address, network, true); e != nil || !fliprNativeValidOutputValue(u) {
				return inputs, false, nil
			}
			inputs = append(inputs, u)
			delete(missing, ref)
		}
	}
	if err = rows.Err(); err != nil {
		return inputs, false, err
	}
	return inputs, len(missing) == 0 && len(inputs) == len(refs), nil
}
