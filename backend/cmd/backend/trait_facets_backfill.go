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
	"github.com/jackc/pgx/v5/pgconn"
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

// errTraitFacetsIncomplete makes the exit nonzero after the fence is released
// and the result, which names the policies left, has been written.
var errTraitFacetsIncomplete = errors.New(traitFacetsBackfill + " left collections pending; see failed, then rerun the same command")

type traitFacetsOptions struct {
	Apply bool
	// RefreshedBefore also selects sets computed before that instant, which is
	// how sets left stale by a previous broker are repaired. Unlike a "redo
	// everything" switch, rerunning the same command resumes.
	RefreshedBefore *time.Time
	Sleep           time.Duration
}

func parseTraitFacetsArguments(args []string) (traitFacetsOptions, error) {
	var opt traitFacetsOptions
	fs := flag.NewFlagSet(traitFacetsBackfill, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dry := fs.Bool("dry-run", false, "")
	fs.BoolVar(&opt.Apply, "apply", false, "")
	before := fs.String("refreshed-before", "", "")
	fs.DurationVar(&opt.Sleep, "sleep", traitFacetsDefaultSleep, "")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *dry && opt.Apply || opt.Sleep < 0 || opt.Sleep > mediaMaxSleep {
		return opt, errors.New(traitFacetsBackfill + " accepts [--dry-run|--apply] [--refreshed-before RFC3339] [--sleep 0..1m]")
	}
	if *before != "" {
		at, err := time.Parse(time.RFC3339, *before)
		if err != nil || at.After(time.Now()) {
			return opt, errors.New(traitFacetsBackfill + " --refreshed-before requires a past RFC3339 instant")
		}
		opt.RefreshedBefore = &at
	}
	return opt, nil
}

// A collection is current when it has a set, no older than $1 if that is given.
const traitFacetsCurrentSQL = `EXISTS(SELECT FROM catalogue.collection_trait_facet_sets s
 WHERE s.chain=c.chain AND s.policy_id=c.policy_id AND ($1::timestamptz IS NULL OR s.refreshed_at>=$1::timestamptz))`

const traitFacetsPendingSQL = `SELECT policy_id FROM catalogue.collections c
 WHERE chain='cardano' AND policy_id>$2 AND NOT ` + traitFacetsCurrentSQL + `
 ORDER BY policy_id LIMIT $3`

// skippableTraitFacetsError is a failure confined to one collection: it is busy,
// or too expensive for the statement bound. Anything else (a lost fence, a full
// disk, a canceled run) stops the run.
func skippableTraitFacetsError(ctx context.Context, err error) bool {
	var pg *pgconn.PgError
	if ctx.Err() != nil || !errors.As(err, &pg) {
		return false
	}
	switch pg.Code {
	case "55P03", "40001", "40P01", "57014":
		return true
	}
	return false
}

// backfillTraitFacets refreshes one collection and reports whether it wrote.
func backfillTraitFacets(ctx context.Context, pool *pgxpool.Pool, fence maintenance.Fence, policy string, before *time.Time) (bool, error) {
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
	var done bool
	if err := tx.QueryRow(ctx, `SELECT `+traitFacetsCurrentSQL+` FROM catalogue.collections c WHERE c.chain='cardano' AND c.policy_id=$2`, before, policy).Scan(&done); err != nil || done {
		return false, err
	}
	if err := store.RefreshLockedTraitFacets(ctx, tx, policy); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, err
	}
	return true, nil
}

func traitFacetsCounts(ctx context.Context, pool *pgxpool.Pool, before *time.Time) (store.Document, error) {
	var collections, pending int64
	err := pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*),count(*) FILTER(WHERE NOT `+traitFacetsCurrentSQL+`)
 FROM catalogue.collections c WHERE c.chain='cardano'`, before).Scan(&collections, &pending)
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
	result := store.Document{"operation": traitFacetsBackfill, "apply": o.Apply, "refreshedBefore": o.RefreshedBefore, "tradingEnabled": false}
	before, err := traitFacetsCounts(ctx, pool, o.RefreshedBefore)
	if err != nil {
		return nil, err
	}
	result["before"] = before
	if !o.Apply {
		return result, nil
	}
	var refreshed, skipped int64
	failed := []string{}
	cursor := ""
	for {
		rows, err := pool.Query(ctx, traitFacetsPendingSQL, o.RefreshedBefore, cursor, traitFacetsPage)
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
				wrote, err = backfillTraitFacets(ctx, pool, fence, policy, o.RefreshedBefore)
				if err == nil || !retryableMediaError(err) || attempt >= mediaMaxAttempts {
					break
				}
				if err := sleepContext(ctx, time.Duration(attempt)*time.Second); err != nil {
					return nil, err
				}
			}
			switch {
			case err != nil && skippableTraitFacetsError(ctx, err):
				failed = append(failed, policy)
				if progress != nil {
					fmt.Fprintf(progress, "%s failed policy=%s: %v\n", traitFacetsBackfill, policy, err)
				}
			case err != nil:
				return nil, fmt.Errorf("%s at policy %s: %w", traitFacetsBackfill, policy, err)
			case wrote:
				refreshed++
			default:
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
	after, err := traitFacetsCounts(ctx, pool, o.RefreshedBefore)
	if err != nil {
		return nil, err
	}
	result["refreshed"], result["skipped"], result["failed"], result["after"] = refreshed, skipped, failed, after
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
	if err != nil {
		return nil, err
	}
	if failed, _ := value["failed"].([]string); len(failed) > 0 {
		return value, errTraitFacetsIncomplete
	}
	return value, nil
}
