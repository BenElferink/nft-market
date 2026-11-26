// Package catalogueguard compares the catalogue's row counts from one daily
// backup to the next and reports a shrink the on-chain burns do not explain.
//
// It runs after a backup is complete and committed, so it can never stop a
// backup from being written. It is read-only against SQL and writes one small
// immutable JSON object into the backup run's own directory: no new table and
// no new database privilege.
package catalogueguard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"

	"github.com/benelferink/nft-market/backend/internal/objectstore"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// CountsName is the object written next to a run's manifest.
	CountsName = "catalogue-counts.json"
	// ExitCode is the process exit code for "backup complete, catalogue alert".
	ExitCode = 3

	countsVersion   = 1
	maxCountsBytes  = 64 << 10
	creditDays      = 7 // a burn's allowance expires after this many days
	lookbackRuns    = 5 // previous complete runs searched for counts
	statementLimit  = "120s"
	GuardTimeout    = 8 * time.Minute
	atTipSlots      = 4320 // cursor within this many slots of its coverage = caught up
	maxAlertReasons = 8
)

// Alert reasons. Each is its own failure so a reader can tell them apart.
const (
	ReasonCollections  = "collections_dropped"
	ReasonHistory      = "history_assets_dropped"
	ReasonAssets       = "assets_dropped_beyond_burns"
	ReasonAssetsAtTip  = "assets_dropped_while_caught_up"
	ReasonCountTimeout = "counts_timed_out"
	ReasonCountFailed  = "counts_unavailable"
	ReasonStoreFailed  = "counts_not_recorded"
)

// Credit is burn allowance not yet matched by a drop in asset rows. Projection
// can delete an asset a day or more after the ledger records the burn.
type Credit struct {
	Day    string `json:"day"`
	Amount int64  `json:"amount"`
}

// Counts is one day's snapshot, the object persisted per backup run.
type Counts struct {
	Version     int      `json:"version"`
	Day         string   `json:"day"`
	TakenAt     string   `json:"takenAt"`
	RunID       string   `json:"runId"`
	Collections int64    `json:"collections"`
	AssetRows   int64    `json:"assetRows"`
	HistoryRows int64    `json:"historyRows"`
	HistoryZero int64    `json:"historyZeroQuantity"`
	CoveredSlot int64    `json:"coveredSlot"`
	CursorSlot  int64    `json:"cursorSlot"`
	AtTip       bool     `json:"atTip"`
	Credits     []Credit `json:"credits"`
	Alerts      []string `json:"alerts"`
}

// Evaluate compares today's measurement with the previous snapshot (nil for the
// first) and returns today's snapshot with its credits carried and alerts set.
// Growth never alerts. There is deliberately no percentage slack: any drop in
// collections or history rows alerts, and asset rows may fall only by the burns
// recorded since earlier checks and not yet matched.
func Evaluate(prev *Counts, cur Counts) Counts {
	cur.Version, cur.Alerts, cur.Credits = countsVersion, nil, nil
	if prev == nil {
		return cur
	}
	credits := []Credit{}
	for _, c := range prev.Credits {
		if daysBetween(c.Day, cur.Day) <= creditDays && c.Amount > 0 {
			credits = append(credits, c)
		}
	}
	if zero := cur.HistoryZero - prev.HistoryZero; zero > 0 {
		credits = append(credits, Credit{Day: cur.Day, Amount: zero})
	}
	if cur.Collections < prev.Collections {
		cur.Alerts = append(cur.Alerts, fmt.Sprintf("%s: %d -> %d", ReasonCollections, prev.Collections, cur.Collections))
	}
	if cur.HistoryRows < prev.HistoryRows {
		cur.Alerts = append(cur.Alerts, fmt.Sprintf("%s: %d -> %d", ReasonHistory, prev.HistoryRows, cur.HistoryRows))
	}
	if drop := prev.AssetRows - cur.AssetRows; drop > 0 {
		for i := 0; i < len(credits) && drop > 0; i++ {
			used := min(drop, credits[i].Amount)
			credits[i].Amount -= used
			drop -= used
		}
		if drop > 0 {
			reason := ReasonAssets
			if cur.AtTip {
				// The caught-up prune legitimately deletes provider-derived assets
				// that have no ledger row, which no burn allowance covers.
				reason = ReasonAssetsAtTip
			}
			cur.Alerts = append(cur.Alerts, fmt.Sprintf("%s: %d -> %d (%d beyond burns)", reason, prev.AssetRows, cur.AssetRows, drop))
		}
	}
	for _, c := range credits {
		if c.Amount > 0 {
			cur.Credits = append(cur.Credits, c)
		}
	}
	return cur
}

func daysBetween(from, to string) int {
	a, e1 := time.Parse("2006-01-02", from)
	b, e2 := time.Parse("2006-01-02", to)
	if e1 != nil || e2 != nil {
		return creditDays + 1
	}
	return int(b.Sub(a).Hours() / 24)
}

// Measure counts the catalogue in one read-only transaction with bounded
// statements. A timeout is returned as ErrTimeout, never as a pass.
func Measure(ctx context.Context, pool *pgxpool.Pool) (Counts, error) {
	var c Counts
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return c, err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	for _, set := range []string{`SET LOCAL statement_timeout = '` + statementLimit + `'`, `SET LOCAL max_parallel_workers_per_gather = 0`} {
		if _, err = tx.Exec(ctx, set); err != nil {
			return c, err
		}
	}
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM catalogue.collections`).Scan(&c.Collections); err != nil {
		return c, err
	}
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM catalogue.assets`).Scan(&c.AssetRows); err != nil {
		return c, err
	}
	if err = tx.QueryRow(ctx, `SELECT count(*),count(*) FILTER (WHERE quantity=0) FROM catalogue.chain_history_assets`).Scan(&c.HistoryRows, &c.HistoryZero); err != nil {
		return c, err
	}
	err = tx.QueryRow(ctx, `SELECT slot,covered_slot FROM operations.chain_history_cursor WHERE chain='cardano' LIMIT 1`).Scan(&c.CursorSlot, &c.CoveredSlot)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return c, err
	}
	c.AtTip = c.CursorSlot > 0 && c.CursorSlot-c.CoveredSlot <= atTipSlots
	return c, nil
}

// ErrTimeout marks a counting statement that hit its limit.
var ErrTimeout = errors.New("catalogue counts timed out")

func isTimeout(err error) bool {
	var pg *pgconn.PgError
	return errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &pg) && pg.Code == "57014")
}

// Objects is the small part of the object store the guard needs.
type Objects interface {
	PutBytes(context.Context, string, []byte, string) (objectstore.Locator, error)
	ReadCurrent(context.Context, string, int64) ([]byte, error)
}

// Input names the run just completed.
type Input struct {
	RunID, Day, Bucket, Prefix string
	ManifestKey                string
	Now                        time.Time
}

// Run measures, evaluates against the latest earlier snapshot and records
// today's. It returns the snapshot; a non-empty Alerts is a catalogue alert.
// Failures to measure or record are alerts too, never silent passes.
func Run(ctx context.Context, objects Objects, in Input, recent func(context.Context) ([]string, error), measure func(context.Context) (Counts, error)) Counts {
	dir := path.Dir(in.ManifestKey)
	own := dir + "/" + CountsName
	if body, err := objects.ReadCurrent(ctx, own, maxCountsBytes); err == nil {
		var done Counts
		if json.Unmarshal(body, &done) == nil && done.Version == countsVersion && done.RunID == in.RunID {
			return done // a retry of the same run reports the same verdict
		}
	}
	fail := func(reason string) Counts {
		return Counts{Version: countsVersion, Day: in.Day, RunID: in.RunID, Alerts: []string{reason}}
	}
	cur, err := measure(ctx)
	if err != nil {
		if isTimeout(err) {
			return fail(ReasonCountTimeout)
		}
		return fail(ReasonCountFailed)
	}
	cur.Day, cur.RunID, cur.TakenAt = in.Day, in.RunID, in.Now.UTC().Format(time.RFC3339)
	prev, err := previous(ctx, objects, recent)
	if err != nil {
		return fail(ReasonCountFailed)
	}
	cur = Evaluate(prev, cur)
	body, err := json.Marshal(cur)
	if err == nil {
		_, err = objects.PutBytes(ctx, own, body, "application/json")
	}
	if err != nil {
		cur.Alerts = append(cur.Alerts, ReasonStoreFailed)
	}
	return cur
}

// previous returns the latest earlier complete run's snapshot, searching a few
// runs back so one missing snapshot does not break the chain. Nil means none.
func previous(ctx context.Context, objects Objects, recent func(context.Context) ([]string, error)) (*Counts, error) {
	keys, err := recent(ctx)
	if err != nil {
		return nil, err
	}
	for _, k := range keys {
		body, err := objects.ReadCurrent(ctx, path.Dir(k)+"/"+CountsName, maxCountsBytes)
		if errors.Is(err, objectstore.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		var c Counts
		if json.Unmarshal(body, &c) != nil || c.Version != countsVersion || strings.TrimSpace(c.Day) == "" {
			return nil, errors.New("previous catalogue counts invalid")
		}
		return &c, nil
	}
	return nil, nil
}

// Recent lists manifest keys of the latest complete daily runs before the
// current one, newest first. Qualification runs are never a baseline.
func Recent(pool *pgxpool.Pool, in Input) func(context.Context) ([]string, error) {
	return func(ctx context.Context) ([]string, error) {
		rows, err := pool.Query(ctx, `SELECT object_key FROM operations.backup_runs WHERE state='complete' AND id<>$1::uuid AND bucket=$2 AND left(object_key,length($3))=$3 AND object_key NOT LIKE $3||'qualification/%' ORDER BY completed_at DESC LIMIT $4`, in.RunID, in.Bucket, in.Prefix, lookbackRuns)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		keys := []string{}
		for rows.Next() {
			var k string
			if err = rows.Scan(&k); err != nil {
				return nil, err
			}
			keys = append(keys, k)
		}
		return keys, rows.Err()
	}
}
