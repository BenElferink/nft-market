package main

import (
	"context"
	"errors"
	"strconv"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/indexer"
	"github.com/benelferink/nft-market/backend/internal/maintenance"
	"github.com/benelferink/nft-market/backend/internal/store"
)

// Activation is an explicit operator write, never an API side effect. Binding
// it to the authenticated current history cursor avoids importing past trades.
func parseLoyaltyArguments(args []string) (int64, error) {
	if len(args) != 3 || len(args[0]) < 1 || len(args[0]) > 120 || !cardano.Hash.MatchString(args[2]) {
		return 0, errors.New("loyalty command requires PROGRAM_ID STABLE_SLOT STABLE_BLOCK_HASH")
	}
	slot, err := strconv.ParseInt(args[1], 10, 64)
	if err != nil || slot < 1 {
		return 0, errors.New("invalid loyalty activation slot")
	}
	return slot, nil
}

func activateLoyalty(ctx context.Context, db *store.DB, engine *indexer.Engine, args []string, rewind bool) (store.Document, error) {
	slot, err := parseLoyaltyArguments(args)
	if err != nil {
		return nil, err
	}
	point, err := engine.HistoryPoint(ctx)
	if err != nil {
		return nil, err
	}
	if point.Slot != slot || point.Hash != args[2] {
		return nil, errors.New("loyalty point must equal the authenticated current stable history cursor")
	}
	network := engine.Provider.Config.Public.Network
	fence, _ := maintenance.OperationFromContext(ctx)
	// The fixed capability rechecks the cursor and immutable activation under
	// locks, without granting operator UPDATE/DELETE on the underlying tables.
	_, err = db.Pool.Exec(ctx, `SELECT public.operator_loyalty_point($1,$2,$3,$4,$5,$6,$7)`, args[0], network, slot, point.Hash, rewind, fence.Owner, fence.Token)
	if err != nil {
		return nil, err
	}
	return store.Document{"programId": args[0], "network": network, "stableSlot": slot, "stableHash": point.Hash, "rewound": rewind}, nil
}
