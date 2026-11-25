package store

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"
)

// LockDatumRows locks the existing chain_history_datums rows for hashes in
// ascending hash order, before the caller writes any of them. Discovery's
// history commit and the archive's datum selection both write several datum
// rows in one transaction; taking them all up front, in one order, while
// holding nothing the other waits on, keeps the two from deadlocking
// (NFT-461). FOR UPDATE covers both the ON CONFLICT DO UPDATE tuple lock and a
// plain UPDATE, so no later statement has to upgrade the lock. Rows that do not
// exist yet are not locked: only inserters can conflict on them.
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
