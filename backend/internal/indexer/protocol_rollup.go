package indexer

import (
	"context"
	"log/slog"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
)

const (
	// ProtocolFactsInterval is the cadence of the node-head and covered-slot
	// refresh of the public protocol rollup.
	ProtocolFactsInterval = 15 * time.Second
	// ProtocolLiquidityInterval is the minimum age before the per-venue
	// aggregates are recomputed, cluster-wide. The listings-by-venue count
	// filters on an unindexed body key and reads every listing, so it runs
	// every ten minutes; a venue index is a tracked follow-up that would allow
	// a shorter cadence.
	ProtocolLiquidityInterval = 10 * time.Minute
)

// RunProtocolRollup keeps operations.home_rollups scope protocol:<chain> current
// for the anonymous GET /protocol read. It runs in the broker role, which holds
// the needed SQL access, so the public request path performs no provider call
// and no table scan. Each cycle failure is logged and retried on the next tick;
// the loop only ends when ctx is canceled. Safe with several broker replicas:
// writers are serialized by an advisory lock and only one computes liquidity per
// interval (see store.DB.RefreshProtocolLiquidity).
func RunProtocolRollup(ctx context.Context, db *store.DB, network string) error {
	ticker := time.NewTicker(ProtocolFactsInterval)
	defer ticker.Stop()
	for {
		protocolRollupCycle(ctx, db, network, time.Now())
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// protocolRollupCycle never panics or returns an error: a failed step leaves
// the previous row, which ages into stale/unknown on the read side.
func protocolRollupCycle(ctx context.Context, db *store.DB, network string, now time.Time) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("protocol rollup cycle panicked", "panic", r)
		}
	}()
	if err := db.RefreshProtocolFacts(ctx, network, now); err != nil && ctx.Err() == nil {
		slog.Warn("protocol rollup facts refresh failed", "error", err)
	}
	if _, err := db.RefreshProtocolLiquidity(ctx, network, ProtocolLiquidityInterval, now); err != nil && ctx.Err() == nil {
		slog.Warn("protocol rollup liquidity refresh failed", "error", err)
	}
}
