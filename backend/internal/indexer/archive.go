package indexer

import (
	"context"
	"errors"
)

type historicalDatumPinner interface {
	PinHistoricalDatums(context.Context, []string) (func(), error)
}

// PinHistoryDatums resolves an exact transaction's retained input/reference and
// output datum closure before opening a SQL snapshot. The archive itself verifies
// originals. Release after closing that snapshot. A nil archive preserves the
// existing all-hot path; cold rows then fail closed at their original reader.
func (e *Engine) PinHistoryDatums(ctx context.Context, transaction string, extraHashes ...string) (func(), error) {
	pinner, ok := e.Evidence.(historicalDatumPinner)
	if !ok {
		if e.Evidence != nil {
			return nil, errors.New("historical evidence reader lacks datum dependency pins")
		}
		return func() {}, nil
	}
	hashes := append([]string(nil), extraHashes...)
	if transaction != "" {
		rows, err := e.DB.Pool.Query(ctx, `WITH t AS(SELECT outputs,spending_inputs,reference_inputs FROM chain_history_transactions WHERE transaction_id=$1), refs AS(SELECT i->>'txHash'||'#'||(i->>'index') AS outref FROM t CROSS JOIN LATERAL jsonb_array_elements(COALESCE(t.spending_inputs,'[]'::jsonb)||COALESCE(t.reference_inputs,'[]'::jsonb)) i), deps AS(SELECT o.body->>'datum_hash' AS hash FROM chain_history_outputs o WHERE o.transaction_id=$1 OR o.spend_tx=$1 OR o.outref IN(SELECT outref FROM refs) UNION SELECT i->>'datum_hash' FROM t CROSS JOIN LATERAL jsonb_array_elements(t.outputs) i) SELECT DISTINCT hash FROM deps WHERE hash ~ '^[a-f0-9]{64}$' ORDER BY hash LIMIT 8193`, transaction)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var hash string
			if err = rows.Scan(&hash); err != nil {
				rows.Close()
				return nil, err
			}
			hashes = append(hashes, hash)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
	}
	seen := map[string]bool{}
	filtered := make([]string, 0, len(hashes))
	for _, h := range hashes {
		if h != "" && !seen[h] {
			seen[h] = true
			filtered = append(filtered, h)
		}
	}
	if len(filtered) > 8192 {
		return nil, errors.New("historical datum dependency closure exceeds bound")
	}
	return pinner.PinHistoricalDatums(ctx, filtered)
}
