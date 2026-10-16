package loyalty

import (
	"context"
	"errors"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

var ErrChainRegression = errors.New("loyalty stable cursor regressed; operator replay required")

// ObserveStable is part of the history cursor's lease-fenced database transaction.
// It sees every transaction, including those outside retained marketplace outputs.
func ObserveStable(ctx context.Context, tx pgx.Tx, network string, slot int64, hash string, successful, failed []string) error {
	var id, activationHash, health, previousHash string
	var activation, previous int64
	e := tx.QueryRow(ctx, `SELECT id,activation_slot,activation_hash,health,stable_slot,stable_hash FROM loyalty_programs WHERE network=$1 AND enabled FOR UPDATE`, network).Scan(&id, &activation, &activationHash, &health, &previous, &previousHash)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil
	}
	if e != nil {
		return e
	}
	if slot < activation {
		return nil
	}
	if slot < previous || slot == previous && previousHash != "" && previousHash != hash {
		return ErrChainRegression
	}
	if slot == activation {
		if hash != activationHash {
			_, e = tx.Exec(ctx, `UPDATE loyalty_programs SET health='suspended' WHERE id=$1`, id)
			return e
		}
		if health == "awaiting-activation" {
			health = "healthy"
		}
	}
	if health != "healthy" {
		return nil
	}
	if _, e = tx.Exec(ctx, `UPDATE loyalty_programs SET health='healthy',stable_slot=$2,stable_hash=$3,stable_updated_at=clock_timestamp() WHERE id=$1`, id, slot, hash); e != nil {
		return e
	}
	if len(successful) > 0 {
		_, e = tx.Exec(ctx, `WITH confirmed AS (UPDATE loyalty_candidates SET status='confirmed',stable_slot=$3,stable_hash=$4 WHERE program_id=$1 AND network=$2 AND body_hash=ANY($5::text[]) AND status='pending' AND $3::bigint>=$6::bigint AND $3::bigint<=expires_at_slot RETURNING *) INSERT INTO loyalty_credits(program_id,network,body_hash,actor,slot,block_hash) SELECT program_id,network,body_hash,actor,$3,$4 FROM confirmed WHERE identity_verified ON CONFLICT DO NOTHING`, id, network, slot, hash, successful, activation)
		if e != nil {
			return e
		}
	}
	if len(failed) > 0 {
		if _, e = tx.Exec(ctx, `UPDATE loyalty_candidates SET status='failed',stable_slot=$3,stable_hash=$4 WHERE program_id=$1 AND network=$2 AND body_hash=ANY($5::text[]) AND status='pending'`, id, network, slot, hash, failed); e != nil {
			return e
		}
	}
	_, e = tx.Exec(ctx, `UPDATE loyalty_candidates SET status='failed',stable_slot=$2,stable_hash=$3 WHERE program_id=$1 AND status='pending' AND expires_at_slot<$2`, id, slot, hash)
	return e
}

// Suspend invalidates discounts immediately on an unexpected canonical-chain
// failure. Recovery requires reviewed replay and explicit operator reactivation.
func Suspend(ctx context.Context, db *store.DB, network string) error {
	_, e := db.Pool.Exec(ctx, `UPDATE loyalty_programs SET health='suspended' WHERE network=$1 AND enabled`, network)
	return e
}

// Rollback removes credits after a verified rollback point and leaves the program
// suspended. Replayed candidates can be confirmed again exactly once.
func Rollback(ctx context.Context, tx pgx.Tx, network string, slot int64, hash string) error {
	if _, e := tx.Exec(ctx, `DELETE FROM loyalty_credits WHERE network=$1 AND slot>$2`, network, slot); e != nil {
		return e
	}
	if _, e := tx.Exec(ctx, `UPDATE loyalty_candidates SET status='pending',stable_slot=NULL,stable_hash=NULL WHERE network=$1 AND stable_slot>$2`, network, slot); e != nil {
		return e
	}
	_, e := tx.Exec(ctx, `UPDATE loyalty_programs SET health='suspended',stable_slot=$2,stable_hash=$3,stable_updated_at=NULL WHERE network=$1 AND enabled`, network, slot, hash)
	return e
}
