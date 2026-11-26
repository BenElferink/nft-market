package store

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"
)

// LockDatumRows locks the existing chain_history_datums rows for hashes in
// ascending hash order, before the caller writes any of them. Discovery's
// history commit reveals datums in ledger order and keeps the rows until it
// commits; taking them all up front puts it in the same hash order as
// PinHistoricalDatums. FOR UPDATE covers both the ON CONFLICT DO UPDATE tuple
// lock and a plain UPDATE, so no later statement has to upgrade the lock. Rows
// another writer commits afterwards are not covered, which is why the archive's
// datum selection never waits on a datum row (lockFreeDatumRows, NFT-461).
//
// The eviction guard is shared first, as every write to the datum table's
// statement trigger does: eviction holds the guard exclusively while it clears
// datum rows, so a row lock taken before the guard could wait on it in reverse.
func LockDatumRows(ctx context.Context, tx pgx.Tx, hashes []string) error {
	if len(hashes) == 0 {
		return nil
	}
	if err := archiveGuard(ctx, tx); err != nil {
		return err
	}
	sorted := slices.Compact(slices.Sorted(slices.Values(hashes)))
	_, err := tx.Exec(ctx, `SELECT FROM chain_history_datums WHERE hash=ANY($1) ORDER BY hash FOR UPDATE`, sorted)
	return err
}

// lockFreeDatumRows locks, in hash order, the rows for hashes that no other
// transaction holds, and returns which ones it locked. It never waits on a
// datum row, so a writer that holds some of them cannot be part of a cycle
// through this transaction's other datum rows.
func lockFreeDatumRows(ctx context.Context, tx pgx.Tx, hashes []string) (map[string]bool, error) {
	locked := map[string]bool{}
	if len(hashes) == 0 {
		return locked, nil
	}
	if err := archiveGuard(ctx, tx); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT hash FROM chain_history_datums WHERE hash=ANY($1) ORDER BY hash FOR UPDATE SKIP LOCKED`, hashes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var hash string
		if err = rows.Scan(&hash); err != nil {
			return nil, err
		}
		locked[hash] = true
	}
	return locked, rows.Err()
}
