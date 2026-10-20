package indexer

import (
	"context"
	"errors"
	"net/url"
	"sort"
	"strconv"
	"time"

	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

var errUnsupportedMarketOutput = errors.New("unsupported market output")
var errMarketDatumUnavailable = errors.New("market datum is not available yet")

// Store only bounded diagnostics, never the attacker-controlled datum bytes.
// Rejection and the item's durable completion share the caller's fenced commit.
func (e *Engine) rejectMarketOutput(ctx context.Context, tx pgx.Tx, m provider.Match, venue, reason string) error {
	outref := m.UTxO().Ref.String()
	body := store.Document{"outref": outref, "venue": venue, "address": m.Address, "reason": reason}
	now := time.Now().UnixMilli()
	_, err := tx.Exec(ctx, `INSERT INTO index_sync_failures(id,chain,pipeline,entity_type,entity_key,venue_address,reason,retryable,attempts,first_failed_at,last_failed_at,resolved_at,body) VALUES($1,'cardano','market','market_output',$2,$3,$4,false,1,$5,$5,$5,$6::jsonb) ON CONFLICT(id) DO NOTHING`, "market-reject:"+outref, outref, m.Address, reason, now, store.JSON(body))
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE index_sync_failures SET retryable=false,resolved_at=$2 WHERE id=$1`, "market-datum:"+outref, now)
	}
	if err != nil {
		return err
	}
	// A repair or resync may encounter a row admitted by an older decoder.
	// Remove its unsupported book projection and refresh the affected quotes in
	// this same fenced transaction; historical activity/sales are independent.
	removed, err := store.Documents(ctx, tx, `WITH l AS(DELETE FROM listings WHERE chain='cardano' AND id=$1 RETURNING collection_policy_id AS policy),o AS(DELETE FROM offers WHERE chain='cardano' AND id=$2 RETURNING policy_id AS policy) SELECT jsonb_build_object('policy',policy) FROM l UNION SELECT jsonb_build_object('policy',policy) FROM o`, venue+":"+outref, venue+"-offer:"+outref)
	if err != nil {
		return err
	}
	policies := []string{}
	for _, d := range removed {
		policies = append(policies, store.String(d, "policy"))
	}
	sort.Strings(policies)
	for _, p := range policies {
		if err := store.RefreshMarketCollection(ctx, tx, p); err != nil {
			return err
		}
	}
	return nil
}

// A hash-only output may reveal its datum later. Its independent durable retry
// cannot hold unrelated immutable address matches in the original window.
func (e *Engine) deferMarketDatum(ctx context.Context, j *queue.Job, w Work, cause error) error {
	if w.Window == "" {
		return errMarketDatumUnavailable
	}
	return e.commitMarket(ctx, j, w, func(tx pgx.Tx) error {
		if err := e.enqueueMarketDatum(ctx, tx, w, cause); err != nil {
			return err
		}
		return e.completeMarket(ctx, tx, w)
	})
}

// enqueueMarketDatum does not complete the caller: a spend may detach many
// produced outputs and complete its one parent item atomically.
func (e *Engine) enqueueMarketDatum(ctx context.Context, tx pgx.Tx, w Work, cause error) error {
	outref := w.Match.UTxO().Ref.String()
	now := time.Now().UnixMilli()
	_, err := tx.Exec(ctx, `INSERT INTO index_sync_failures(id,chain,pipeline,entity_type,entity_key,venue_address,reason,retryable,attempts,first_failed_at,last_failed_at,body) VALUES($1,'cardano','market','market_datum',$2,$3,'market_datum_unavailable',true,1,$4,$4,$5::jsonb) ON CONFLICT(id) DO UPDATE SET retryable=true,resolved_at=NULL,last_failed_at=EXCLUDED.last_failed_at`, "market-datum:"+outref, outref, w.Address, now, store.JSON(store.Document{"outref": outref, "datumHash": w.Match.DatumHash}))
	if err != nil {
		return err
	}
	return e.enqueueMarketDatumRetry(ctx, tx, w, cause)
}

// The caller must first durably record the per-output repair in this transaction.
func (e *Engine) enqueueMarketDatumJob(ctx context.Context, tx pgx.Tx, w Work) error {
	return e.enqueueMarketDatumRetry(ctx, tx, w, nil)
}

func (e *Engine) enqueueMarketDatumRetry(ctx context.Context, tx pgx.Tx, w Work, cause error) error {
	outref := w.Match.UTxO().Ref.String()
	retry := w
	retry.Window, retry.Item, retry.Policy, retry.GapID = "", "", "", ""
	retry.Epoch = 0
	var available bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM chain_history_datums WHERE hash=$1)`, w.Match.DatumHash).Scan(&available); err != nil {
		return err
	}
	delay := int(datumLocalCheck / time.Second)
	var deferred *deferredDatum
	outage := errors.As(cause, &deferred)
	if outage {
		delay = int(datumOutageCheck / time.Second)
	}
	var accepted bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM accepted_unavailable_datums WHERE outref=$1 AND datum_hash=$2 AND address=$3)`, outref, w.Match.DatumHash, w.Address).Scan(&accepted); err != nil {
		return err
	}
	if accepted {
		// A dormant entry is ineligible until verified bytes exist. Zero delay
		// also handles a reveal committing before this new job becomes visible.
		delay = 0
	}
	if available {
		delay = 0
	}
	created, err := queue.Enqueue(ctx, tx, "market-indexer-item", retry, "market-datum:"+outref, delay)
	if err != nil {
		return err
	}
	if created && (outage || accepted) {
		// Preserve the original typed lookup cause without changing an existing
		// repair claim, retry time, or the shared missing/outage lookup state.
		message := "accepted unavailable datum; awaiting verified bytes"
		if outage {
			message = deferred.cause.Error()
		}
		_, err = tx.Exec(ctx, `UPDATE indexer_jobs SET last_error=$2,waiting_datum_hash=$3,waiting_datum_outref=CASE WHEN $4 THEN $5 ELSE NULL END WHERE queue='market-indexer-item' AND idempotency_key=$1 AND finished_at IS NULL`, "market-datum:"+outref, message, w.Match.DatumHash, accepted, outref)
	}
	return err
}

func (e *Engine) rejectRegistryOutput(ctx context.Context, j *queue.Job, w Work) error {
	return e.commitMarket(ctx, j, w, func(tx pgx.Tx) error {
		if err := e.rejectMarketOutput(ctx, tx, *w.Match, w.Venue, "unauthenticated_registry_output"); err != nil {
			return err
		}
		return e.completeMarket(ctx, tx, w)
	})
}

func (e *Engine) parkMarketWindow(ctx context.Context, j *queue.Job, w Work, start, end int64) error {
	gap := windowID("market-gap-"+w.Stream, w.Address+":"+w.Policy, start, end, w.Epoch)
	w.Start, w.End, w.GapID = start, end, gap
	return e.commitMarket(ctx, j, w, func(tx pgx.Tx) error {
		now := time.Now().UnixMilli()
		_, err := tx.Exec(ctx, `INSERT INTO index_sync_failures(id,chain,pipeline,entity_type,entity_key,policy_id,venue_address,reason,retryable,attempts,first_failed_at,last_failed_at,body) VALUES($1,'cardano','market','market_window',$1,NULLIF($2,''),$3,'market_window_parked',true,1,$4,$4,$5::jsonb) ON CONFLICT(id) DO UPDATE SET attempts=index_sync_failures.attempts+1,last_failed_at=EXCLUDED.last_failed_at,retryable=true,resolved_at=NULL`, gap, w.Policy, w.Address, now, store.JSON(w))
		if err != nil {
			return err
		}
		if err = e.updateMarket(ctx, tx, w, store.Document{w.Stream + "Span": end - start, w.Stream + "Gap": gap, "leaseUntil": time.Now().Add(30 * time.Minute).UnixMilli()}); err != nil {
			return err
		}
		if w.Policy != "" {
			_, err = queue.Enqueue(ctx, tx, "market-indexer", w, "retry:"+gap+":"+j.ID, 1800)
		}
		return err
	})
}

// One spent slot can include outputs created throughout chain history. Split
// that second dimension if needed; never use a partial response. Work and total
// output memory remain bounded, and irreducible leaves stay retryable.
func (e *Engine) spentMatches(ctx context.Context, address string, slot int64, txHash string) ([]provider.Match, error) {
	budget := 256
	seen := map[string]bool{}
	out := []provider.Match{}
	bytes := 0
	var fetch func(int64, int64, bool) error
	fetch = func(start, end int64, partition bool) error {
		budget--
		if budget < 0 {
			return provider.ErrMatchOverflow
		}
		q := url.Values{"spent": {""}, "spent_after": {strconv.FormatInt(slot-1, 10)}, "spent_before": {strconv.FormatInt(slot, 10)}}
		if partition {
			q.Set("created_after", strconv.FormatInt(start, 10))
			q.Set("created_before", strconv.FormatInt(end, 10))
		}
		rows, err := e.matches(ctx, address, q)
		if errors.Is(err, provider.ErrMatchOverflow) {
			if end-start <= 1 {
				return err
			}
			mid := start + (end-start)/2
			if err = fetch(start, mid, true); err != nil {
				return err
			}
			return fetch(mid, end, true)
		}
		if err != nil {
			return err
		}
		for _, m := range rows {
			if m.Spent == nil || m.Spent.TxHash != txHash || m.Spent.Slot != slot {
				continue
			}
			key := m.UTxO().Ref.String()
			if !seen[key] {
				seen[key] = true
				bytes += len(store.JSON(m))
				out = append(out, m)
				if len(out) > 20000 || bytes > 8000000 {
					return provider.ErrMatchOverflow
				}
			}
		}
		return nil
	}
	if err := fetch(0, slot, false); err != nil {
		return nil, err
	}
	return out, nil
}
