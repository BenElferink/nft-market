package indexer

import (
	"context"
	"errors"
)

// historyDatumDependencySQL returns the datum hashes of a retained transaction's
// own outputs, the outputs it spent or referenced, and the datums carried in its
// output bodies. Each branch is index-backed: transaction_id
// (evidence_archive_source_transactions), outref (primary key) and the
// transaction row itself.
//
// spend_tx has no index. Both of its writers (history and venue backfill) store
// the spending transaction's row in the same commit, and a successful
// transaction's spending_inputs lists every input, so its spent outputs are
// already found through refs. The spend_tx branch therefore runs only when that
// row is missing or records no inputs (a phase-2 failure spending collateral):
// its one-time filter skips the table scan otherwise. One OR across all three
// columns forced a sequential scan of chain_history_outputs on every call (#335).
const historyDatumDependencySQL = `WITH t AS(SELECT outputs,spending_inputs,reference_inputs,spends_inputs FROM chain_history_transactions WHERE transaction_id=$1),
refs AS(SELECT i->>'txHash'||'#'||(i->>'index') AS outref FROM t CROSS JOIN LATERAL jsonb_array_elements(COALESCE(t.spending_inputs,'[]'::jsonb)||COALESCE(t.reference_inputs,'[]'::jsonb)) i),
deps AS(
 SELECT o.body->>'datum_hash' AS hash FROM chain_history_outputs o WHERE o.transaction_id=$1
 UNION SELECT o.body->>'datum_hash' FROM chain_history_outputs o WHERE o.outref IN(SELECT outref FROM refs)
 UNION SELECT o.body->>'datum_hash' FROM chain_history_outputs o WHERE o.spend_tx=$1 AND NOT EXISTS(SELECT FROM t WHERE t.spends_inputs AND t.spending_inputs IS NOT NULL)
 UNION SELECT i->>'datum_hash' FROM t CROSS JOIN LATERAL jsonb_array_elements(t.outputs) i)
SELECT DISTINCT hash FROM deps WHERE hash ~ '^[a-f0-9]{64}$' ORDER BY hash LIMIT 8193`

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
		rows, err := e.DB.Pool.Query(ctx, historyDatumDependencySQL, transaction)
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
