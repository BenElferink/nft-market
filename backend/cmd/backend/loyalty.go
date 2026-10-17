package main

import (
	"context"
	"errors"
	"strconv"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/indexer"
	"github.com/benelferink/nft-market/backend/internal/loyalty"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

// Activation is an explicit operator write, never an API side effect. Binding
// it to the authenticated current history cursor avoids importing past trades.
func activateLoyalty(ctx context.Context, db *store.DB, engine *indexer.Engine, args []string, rewind bool) (store.Document, error) {
	if len(args) != 3 || len(args[0]) < 1 || len(args[0]) > 120 || !cardano.Hash.MatchString(args[2]) {
		return nil, errors.New("loyalty command requires PROGRAM_ID STABLE_SLOT STABLE_BLOCK_HASH")
	}
	slot, err := strconv.ParseInt(args[1], 10, 64)
	if err != nil || slot < 1 {
		return nil, errors.New("invalid loyalty activation slot")
	}
	point, err := engine.HistoryPoint(ctx)
	if err != nil {
		return nil, err
	}
	if point.Slot != slot || point.Hash != args[2] {
		return nil, errors.New("loyalty point must equal the authenticated current stable history cursor")
	}
	network := engine.Provider.Config.Public.Network
	err = db.WithTx(ctx, func(tx pgx.Tx) error {
		var actual int64
		var hash string
		if err := tx.QueryRow(ctx, `SELECT slot,block_hash FROM chain_history_cursor WHERE chain='cardano' FOR UPDATE`).Scan(&actual, &hash); err != nil {
			return err
		}
		if actual != slot || hash != point.Hash {
			return errors.New("history cursor advanced; recheck the activation point")
		}
		if rewind {
			var activation int64
			var activationHash string
			if err := tx.QueryRow(ctx, `SELECT activation_slot,activation_hash FROM loyalty_programs WHERE id=$1 AND network=$2 AND enabled AND health='suspended' FOR UPDATE`, args[0], network).Scan(&activation, &activationHash); err != nil {
				return errors.New("rewind requires the enabled suspended program")
			}
			if slot < activation {
				return errors.New("rewind point precedes immutable program activation")
			}
			if slot == activation && hash != activationHash {
				return errors.New("immutable program activation block was rolled back")
			}
			if err := loyalty.Rollback(ctx, tx, network, slot, hash); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, `UPDATE loyalty_programs SET health='healthy',stable_updated_at=clock_timestamp() WHERE id=$1 AND network=$2`, args[0], network)
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO loyalty_programs(id,network,activation_slot,activation_hash,enabled,health,stable_slot,stable_hash,stable_updated_at) VALUES($1,$2,$3,$4,true,'healthy',$3,$4,clock_timestamp())`, args[0], network, slot, hash)
		return err
	})
	if err != nil {
		return nil, err
	}
	return store.Document{"programId": args[0], "network": network, "stableSlot": slot, "stableHash": point.Hash, "rewound": rewind}, nil
}
