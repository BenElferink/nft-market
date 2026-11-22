package indexer

import (
	"context"
	"errors"
	"log/slog"
	"sort"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

const (
	collectionRefreshQueue = "chain-indexer-policy"
	collectionRefreshKind  = "collection-refresh"
	// collectionRefreshDelaySeconds debounces bursts of pulls into one job.
	collectionRefreshDelaySeconds = 15
)

var errInvalidCollectionRefresh = errors.New("invalid collection refresh work")

// scheduleCollectionRefresh defers the whole-collection aggregation (counts,
// title, standard, mint dates, floor, bid, volume, trait facets) out of the
// commit that changed the policy's assets. The caller holds the collection row lock, and the
// enqueue shares its transaction, so the request is durable exactly when the
// asset changes are. Logo, banner and latestMintUnit are kept current
// synchronously by store.RefreshLockedCollectionMedia on every path that calls this,
// never by the job alone.
//
// Setting syncCollectionRefresh (tests only) aggregates inline instead.
func (e *Engine) scheduleCollectionRefresh(ctx context.Context, tx pgx.Tx, policy string) error {
	if e.syncCollectionRefresh {
		return store.RefreshLockedCollection(ctx, tx, policy)
	}
	_, err := queue.Enqueue(ctx, tx, collectionRefreshQueue, Work{Kind: collectionRefreshKind, Policy: policy}, collectionRefreshKind+":"+policy, collectionRefreshDelaySeconds)
	return err
}

// refreshCollectionJob runs one debounced whole-collection aggregation.
//
// It deliberately does not take the global history advisory lock. Why that is
// safe: the job locks the collection row FOR UPDATE before aggregating, so it
// serializes against any discover commit that touched this policy (those hold
// the same row lock until they commit, and the job then sees their final rows).
// Discover's enqueue is a no-op while a job is still pending and inserts a new
// job once this one has finished, so a change that commits after the job read
// its snapshot always leaves a later job behind. The job holds only its own job
// row and one collection row, and discover takes collection rows in sorted order
// after the advisory lock, so no lock cycle can form.
func (e *Engine) refreshCollectionJob(ctx context.Context, j *queue.Job, w Work) error {
	if !cardano.Policy.MatchString(w.Policy) {
		return errInvalidCollectionRefresh
	}
	var delayMS, aggregateMS int64
	err := e.Queue.Commit(ctx, j, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT (EXTRACT(EPOCH FROM clock_timestamp()-created_at)*1000)::bigint FROM indexer_jobs WHERE id=$1::uuid`, j.ID).Scan(&delayMS); err != nil {
			return err
		}
		if err := store.EnsureCollection(ctx, tx, w.Policy); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `SELECT policy_id FROM collections WHERE chain='cardano' AND policy_id=$1 FOR UPDATE`, w.Policy); err != nil {
			return err
		}
		start := time.Now()
		err := store.RefreshLockedCollection(ctx, tx, w.Policy)
		aggregateMS = time.Since(start).Milliseconds()
		return err
	})
	if err == nil {
		slog.Info("collection refresh", "policy", w.Policy, "delay_ms", delayMS, "aggregate_ms", aggregateMS)
	}
	return err
}

func sortedPolicies(policies map[string]*policyMediaState) []string {
	ids := make([]string, 0, len(policies))
	for policy := range policies {
		ids = append(ids, policy)
	}
	sort.Strings(ids)
	return ids
}
