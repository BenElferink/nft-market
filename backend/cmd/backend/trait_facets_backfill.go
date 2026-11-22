package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/benelferink/nft-market/backend/internal/maintenance"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// collection-trait-facets-backfill fills the facet tables for collections the
// refresh job has not reached. It runs only the facet statement, one collection
// per transaction. Re-enqueueing every policy instead would rerun the whole
// aggregation on the single, backlogged policy worker and hold up live refreshes.
const (
	traitFacetsBackfill     = "collection-trait-facets-backfill"
	traitFacetsPage         = 500
	traitFacetsDefaultSleep = 50 * time.Millisecond
)

type traitFacetsOptions struct {
	Apply bool
	All   bool
	Sleep time.Duration
}

func parseTraitFacetsArguments(args []string) (traitFacetsOptions, error) {
	var opt traitFacetsOptions
	fs := flag.NewFlagSet(traitFacetsBackfill, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dry := fs.Bool("dry-run", false, "")
	fs.BoolVar(&opt.Apply, "apply", false, "")
	fs.BoolVar(&opt.All, "all", false, "")
	fs.DurationVar(&opt.Sleep, "sleep", traitFacetsDefaultSleep, "")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *dry && opt.Apply || opt.Sleep < 0 || opt.Sleep > mediaMaxSleep {
		return opt, errors.New(traitFacetsBackfill + " accepts [--dry-run|--apply] [--all] [--sleep 0..1m]")
	}
	return opt, nil
}

// Without --all only collections that have no computed set are selected, which
// makes a rerun resume where the last one stopped.
const traitFacetsPendingSQL = `SELECT policy_id FROM catalogue.collections c
 WHERE chain='cardano' AND policy_id>$1
 AND ($2 OR NOT EXISTS(SELECT FROM catalogue.collection_trait_facet_sets s WHERE s.chain=c.chain AND s.policy_id=c.policy_id))
 ORDER BY policy_id LIMIT $3`

// backfillTraitFacets refreshes one collection and reports whether it wrote.
func backfillTraitFacets(ctx context.Context, pool *pgxpool.Pool, fence maintenance.Fence, policy string, all bool) (bool, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(context.Background())
	for _, s := range []string{"SET LOCAL lock_timeout='" + mediaLockTimeout + "'", "SET LOCAL statement_timeout='120s'"} {
		if _, err := tx.Exec(ctx, s); err != nil {
			return false, err
		}
	}
	if _, err := tx.Exec(ctx, `SELECT operations.operator_assert_repair($1,$2)`, fence.Owner, fence.Token); err != nil {
		return false, err
	}
	// The refresh job's lock, in its own statement: what follows sees its commit.
	if _, err := tx.Exec(ctx, `SELECT policy_id FROM catalogue.collections WHERE chain='cardano' AND policy_id=$1 FOR UPDATE`, policy); err != nil {
		return false, err
	}
	if !all {
		var done bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM catalogue.collection_trait_facet_sets WHERE chain='cardano' AND policy_id=$1)`, policy).Scan(&done); err != nil || done {
			return false, err
		}
	}
	if err := store.RefreshLockedTraitFacets(ctx, tx, policy); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

func traitFacetsCounts(ctx context.Context, pool *pgxpool.Pool) (store.Document, error) {
	var collections, pending int64
	err := pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*),count(*) FILTER(WHERE NOT EXISTS(SELECT FROM catalogue.collection_trait_facet_sets s WHERE s.chain=c.chain AND s.policy_id=c.policy_id))
 FROM catalogue.collections c WHERE c.chain='cardano'`).Scan(&collections, &pending)
	})
	if err != nil {
		return nil, err
	}
	return store.Document{"collections": collections, "pending": pending}, nil
}

func runTraitFacetsBackfill(ctx context.Context, pool *pgxpool.Pool, o traitFacetsOptions, progress io.Writer) (store.Document, error) {
	var fence maintenance.Fence
	if o.Apply {
		var owned bool
		fence, owned = maintenance.OperationFromContext(ctx)
		if !owned || fence.Kind != "repair" {
			return nil, errors.New(traitFacetsBackfill + " --apply requires a fenced repair operation")
		}
	}
	result := store.Document{"operation": traitFacetsBackfill, "apply": o.Apply, "all": o.All, "tradingEnabled": false}
	before, err := traitFacetsCounts(ctx, pool)
	if err != nil {
		return nil, err
	}
	result["before"] = before
	if !o.Apply {
		return result, nil
	}
	var refreshed, skipped int64
	cursor := ""
	for {
		rows, err := pool.Query(ctx, traitFacetsPendingSQL, cursor, o.All, traitFacetsPage)
		if err != nil {
			return nil, err
		}
		policies, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return nil, err
		}
		for _, policy := range policies {
			var wrote bool
			for attempt := 1; ; attempt++ {
				wrote, err = backfillTraitFacets(ctx, pool, fence, policy, o.All)
				if err == nil || !retryableMediaError(err) || attempt >= mediaMaxAttempts {
					break
				}
				if err := sleepContext(ctx, time.Duration(attempt)*time.Second); err != nil {
					return nil, err
				}
			}
			if err != nil {
				return nil, fmt.Errorf("%s at policy %s: %w", traitFacetsBackfill, policy, err)
			}
			if wrote {
				refreshed++
			} else {
				skipped++
			}
			cursor = policy
			if err := sleepContext(ctx, o.Sleep); err != nil {
				return nil, err
			}
		}
		if progress != nil && len(policies) > 0 {
			fmt.Fprintf(progress, "%s cursor=%s refreshed=%d skipped=%d\n", traitFacetsBackfill, cursor, refreshed, skipped)
		}
		if len(policies) < traitFacetsPage {
			break
		}
	}
	after, err := traitFacetsCounts(ctx, pool)
	if err != nil {
		return nil, err
	}
	result["refreshed"], result["skipped"], result["after"] = refreshed, skipped, after
	return result, nil
}

func traitFacetsOperator(ctx context.Context, db *store.DB, args []string, progress io.Writer) (store.Document, error) {
	opt, err := parseTraitFacetsArguments(args)
	if err != nil {
		return nil, err
	}
	if !opt.Apply {
		return runTraitFacetsBackfill(ctx, db.Pool, opt, progress)
	}
	var value store.Document
	err = maintenance.Run(ctx, db.Pool, "repair", traitFacetsBackfill, func(work context.Context) error {
		var err error
		value, err = runTraitFacetsBackfill(work, db.Pool, opt, progress)
		return err
	})
	return value, err
}
