package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/benelferink/nft-market/backend/internal/maintenance"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// media-ref-backfill converts stored Pinata gateway media URLs to the ipfs://
// content reference the indexer writes since #251 (and back, for rollback).
// It is a pure string rewrite of a fixed set of fields. It never reads or
// changes body.metadata or any other key.
//
// The conversion is a literal prefix swap, never indexer.CanonicalMediaRef,
// which re-escapes paths and drops fragments and so is not lossless. Forward: a
// value starting with the Pinata gateway prefix becomes "ipfs://" plus the rest,
// byte for byte. Inverse: a value starting with "ipfs://" becomes the gateway
// prefix plus the rest. Every other value is left untouched, so forward then
// inverse restores identical bytes.
const (
	mediaGatewayPrefix = "https://gateway.pinata.cloud/ipfs/"
	mediaRefPrefix     = "ipfs://"

	mediaForwardRegex = `^https://gateway\.pinata\.cloud/ipfs/`
	mediaInverseRegex = `^ipfs://`

	mediaDefaultBatch = 1000
	mediaMaxBatch     = 5000
	mediaDefaultSleep = 200 * time.Millisecond
	mediaMaxSleep     = time.Minute
	// Each batch looks at a window of at most scan-rows primary keys, so every
	// statement's work is bounded by the window, not by how far away the next
	// eligible row is (#289: a sparse tail of a 3M-row table timed out).
	mediaDefaultScan = 5000
	mediaMaxScan     = 50000
)

// mediaLockTimeout bounds how long a batch waits for a row or the archive guard
// (an archive window holds it exclusively); mediaMaxAttempts bounds retries of a
// batch that hit a lock timeout, deadlock or serialization failure. Variables so
// tests can shorten them.
var (
	mediaLockTimeout = "5s"
	mediaMaxAttempts = 5
)

type mediaRefOptions struct {
	Apply     bool
	Inverse   bool
	BatchSize int
	ScanRows  int
	Sleep     time.Duration
}

func (o mediaRefOptions) scanRows() int {
	if o.ScanRows < 1 {
		return mediaDefaultScan
	}
	return o.ScanRows
}

func parseMediaRefArguments(args []string) (mediaRefOptions, error) {
	opt := mediaRefOptions{BatchSize: mediaDefaultBatch, ScanRows: mediaDefaultScan, Sleep: mediaDefaultSleep}
	fs := flag.NewFlagSet("media-ref-backfill", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dry := fs.Bool("dry-run", false, "")
	fs.BoolVar(&opt.Apply, "apply", false, "")
	fs.BoolVar(&opt.Inverse, "inverse", false, "")
	fs.IntVar(&opt.BatchSize, "batch-size", mediaDefaultBatch, "")
	fs.IntVar(&opt.ScanRows, "scan-rows", mediaDefaultScan, "")
	fs.DurationVar(&opt.Sleep, "sleep", mediaDefaultSleep, "")
	usage := errors.New("media-ref-backfill accepts [--dry-run|--apply] [--inverse] [--batch-size N] [--scan-rows N] [--sleep DURATION]")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *dry && opt.Apply {
		return opt, usage
	}
	if opt.BatchSize < 1 || opt.BatchSize > mediaMaxBatch || opt.Sleep < 0 || opt.Sleep > mediaMaxSleep {
		return opt, fmt.Errorf("media-ref-backfill batch size must be 1..%d and sleep 0..%s", mediaMaxBatch, mediaMaxSleep)
	}
	if opt.ScanRows < 1 || opt.ScanRows > mediaMaxScan {
		return opt, fmt.Errorf("media-ref-backfill scan rows must be 1..%d", mediaMaxScan)
	}
	return opt, nil
}

// mediaTable names one table and its rewritten fields. Every table is keyed by
// (chain, second).
type mediaTable struct {
	name    string
	second  string
	columns []string // text columns
	keys    []string // top-level body string keys
	files   bool     // body.files[].src
}

var mediaTables = []mediaTable{
	{name: "catalogue.assets", second: "unit", columns: []string{"image"}, keys: []string{"image"}, files: true},
	{name: "catalogue.listings", second: "id", keys: []string{"image"}, files: true},
	// No current writer puts media in offer bodies; kept for legacy rows and any
	// decorated offer a past version wrote.
	{name: "catalogue.offers", second: "id", keys: []string{"image"}, files: true},
	{name: "catalogue.sales", second: "id", keys: []string{"image"}},
	{name: "catalogue.activity", second: "id", keys: []string{"image"}},
	{name: "catalogue.collections", second: "policy_id", columns: []string{"logo", "banner"}, keys: []string{"logo", "banner", "latestMintImage"}},
}

// field is one targeted value and the SQL predicate that tests it with
// `op` (LIKE or ~) against parameter p.
type mediaField struct {
	name string
	test func(op, p string) string
}

func (t mediaTable) fields() []mediaField {
	var out []mediaField
	for _, c := range t.columns {
		c := c
		out = append(out, mediaField{c, func(op, p string) string { return fmt.Sprintf("%s %s %s", c, op, p) }})
	}
	for _, k := range t.keys {
		k := k
		out = append(out, mediaField{"body." + k, func(op, p string) string {
			return fmt.Sprintf("(jsonb_typeof(body->'%s')='string' AND (body->>'%s') %s %s)", k, k, op, p)
		}})
	}
	if t.files {
		out = append(out, mediaField{"body.files[].src", func(op, p string) string {
			return fmt.Sprintf("(jsonb_typeof(body->'files')='array' AND EXISTS(SELECT 1 FROM jsonb_array_elements(body->'files') f(v) WHERE jsonb_typeof(f.v)='object' AND jsonb_typeof(f.v->'src')='string' AND (f.v->>'src') %s %s))", op, p)
		}})
	}
	return out
}

// eligible is true when any targeted field matches the regular expression $1.
func (t mediaTable) eligible() string {
	parts := make([]string, 0, 4)
	for _, f := range t.fields() {
		parts = append(parts, f.test("~", "$1"))
	}
	return "(" + strings.Join(parts, " OR ") + ")"
}

// rewrite is the new value of one text expression, given regex $1 and the
// direction's replacement.
func mediaRewrite(x string, inverse bool) string {
	repl := fmt.Sprintf("'%s'||substr(%s,%d)", mediaRefPrefix, x, len(mediaGatewayPrefix)+1)
	if inverse {
		repl = fmt.Sprintf("'%s'||substr(%s,%d)", mediaGatewayPrefix, x, len(mediaRefPrefix)+1)
	}
	return fmt.Sprintf("CASE WHEN %s ~ $1 THEN %s ELSE %s END", x, repl, x)
}

// updateSQL rewrites the targeted fields of the rows named by the key arrays
// $3 (chain) and $4 (second key). body is only ever merged key by key, so
// body.metadata and every other key keep their stored value.
func (t mediaTable) updateSQL(inverse bool) string {
	var set []string
	for _, c := range t.columns {
		set = append(set, fmt.Sprintf("%s=%s", c, mediaRewrite(c, inverse)))
	}
	body := "body"
	if len(t.keys) > 0 {
		val := mediaRewrite("(e.value #>> '{}')", inverse)
		body += fmt.Sprintf(" || COALESCE((SELECT jsonb_object_agg(e.key, to_jsonb(%s)) FROM jsonb_each(body) e WHERE e.key=ANY($2::text[]) AND jsonb_typeof(e.value)='string' AND (e.value #>> '{}') ~ $1), '{}'::jsonb)", val)
	}
	if t.files {
		src := mediaRewrite("(f.v->>'src')", inverse)
		body += fmt.Sprintf(" || CASE WHEN %s THEN jsonb_build_object('files', (SELECT jsonb_agg(CASE WHEN jsonb_typeof(f.v)='object' AND jsonb_typeof(f.v->'src')='string' THEN f.v || jsonb_build_object('src', %s) ELSE f.v END ORDER BY f.ord) FROM jsonb_array_elements(body->'files') WITH ORDINALITY f(v,ord))) ELSE '{}'::jsonb END",
			t.fields()[len(t.fields())-1].test("~", "$1"), src)
	}
	// A body that is not an object (an array or scalar) cannot be merged key by
	// key: the text columns still convert and the body is left alone.
	set = append(set, "body=CASE WHEN jsonb_typeof(body)='object' THEN "+body+" ELSE body END")
	return fmt.Sprintf("UPDATE %s SET %s WHERE (chain,%s) IN (SELECT * FROM unnest($3::text[],$4::text[]))", t.name, strings.Join(set, ","), t.second)
}

// windowEndSQL returns the last primary key of the next window of $1 keys after
// the cursor (no row when fewer remain). It is an index-only key read.
// Separate texts for the first window and later ones keep the lower bound a
// plain range condition, so a generic plan still uses an index range scan.
func (t mediaTable) windowEndSQL(after bool) string {
	lower, n := "", "$1"
	if after {
		lower, n = fmt.Sprintf("WHERE (chain,%s)>($1,$2) ", t.second), "$3"
	}
	return fmt.Sprintf("SELECT chain,%[2]s FROM %[1]s %[3]sORDER BY chain,%[2]s OFFSET %[4]s::int-1 LIMIT 1", t.name, t.second, lower, n)
}

// selectSQL locks at most $2 eligible rows inside the window: after the cursor
// and up to the window end, both bounds on the primary key. $1 is the regex.
func (t mediaTable) selectSQL(after, bounded bool) string {
	var cond []string
	next := 3
	if after {
		cond = append(cond, fmt.Sprintf("(chain,%s)>($%d,$%d)", t.second, next, next+1))
		next += 2
	}
	if bounded {
		cond = append(cond, fmt.Sprintf("(chain,%s)<=($%d,$%d)", t.second, next, next+1))
	}
	cond = append(cond, t.eligible())
	return fmt.Sprintf("SELECT chain,%[2]s FROM %[1]s WHERE %[3]s ORDER BY chain,%[2]s LIMIT $2 FOR UPDATE", t.name, t.second, strings.Join(cond, " AND "))
}

func (o mediaRefOptions) regex() string {
	if o.Inverse {
		return mediaInverseRegex
	}
	return mediaForwardRegex
}

// mediaCounts reports, per targeted field, how many rows hold the gateway form,
// the ipfs:// form and how many hold the current direction's source form in a
// convertible form (current direction's source prefix). bodyGatewayOutsideMetadata is a cross-check over
// the whole body minus body.metadata; a nonzero count after a run names values
// in untargeted keys.
func (t mediaTable) counts(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, o mediaRefOptions) (store.Document, error) {
	re := o.regex()
	fields := t.fields()
	var sel []string
	sel = append(sel, "count(*)", "count(*) FILTER (WHERE "+t.eligible()+")", "count(*) FILTER (WHERE ("+mediaOutsideMetadata+")::text LIKE '%gateway.pinata.cloud/ipfs/%')", "count(*) FILTER (WHERE jsonb_typeof(body)<>'object')")
	for _, f := range fields {
		sel = append(sel, "count(*) FILTER (WHERE "+f.test("LIKE", "$2")+")", "count(*) FILTER (WHERE "+f.test("LIKE", "$3")+")")
	}
	query := fmt.Sprintf("SELECT %s FROM %s", strings.Join(sel, ","), t.name)
	dest := make([]int64, len(sel))
	ptr := make([]any, len(sel))
	for i := range dest {
		ptr[i] = &dest[i]
	}
	if err := q.QueryRow(ctx, query, re, mediaGatewayPrefix+"%", mediaRefPrefix+"%").Scan(ptr...); err != nil {
		return nil, err
	}
	out := store.Document{"rows": dest[0], "eligibleRows": dest[1], "bodyGatewayOutsideMetadata": dest[2], "nonObjectBodyRows": dest[3]}
	perField := store.Document{}
	for i, f := range fields {
		perField[f.name] = store.Document{"gatewayRows": dest[4+2*i], "ipfsRows": dest[5+2*i]}
	}
	out["fields"] = perField
	// Top-level body keys other than metadata that still contain a gateway URL,
	// by name and row count, so residue can be reviewed by key.
	rows, err := q.Query(ctx, fmt.Sprintf("SELECT e.key,count(*) FROM %s t, jsonb_each(CASE WHEN jsonb_typeof(t.body)='object' THEN t.body ELSE '{}'::jsonb END) e WHERE e.key<>'metadata' AND e.value::text LIKE '%%gateway.pinata.cloud/ipfs/%%' GROUP BY e.key ORDER BY e.key", t.name))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := store.Document{}
	for rows.Next() {
		var key string
		var n int64
		if err := rows.Scan(&key, &n); err != nil {
			return nil, err
		}
		keys[key] = n
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out["gatewayBodyKeys"] = keys
	return out, nil
}

func retryableMediaError(err error) bool {
	var pg *pgconn.PgError
	if !errors.As(err, &pg) {
		return false
	}
	switch pg.Code {
	case "55P03", "40001", "40P01": // lock_timeout, serialization failure, deadlock
		return true
	case "P0001":
		// The fence recheck takes pg_try_advisory_xact_lock; contention with
		// another admission or recovery raises this and passes on retry.
		return pg.Message == "maintenance owner is unavailable"
	}
	return false
}

// runBatch rewrites, in one short transaction that first rechecks the exact
// repair fence, at most batch-size eligible rows inside the next window of
// scan-rows primary keys after the cursor. It returns the rows changed, the next
// cursor (the last rewritten key when the batch filled, else the window end) and
// whether the table is exhausted. No statement reads past the window.
func (t mediaTable) runBatch(ctx context.Context, pool *pgxpool.Pool, fence maintenance.Fence, o mediaRefOptions, cursor []string) (int64, []string, bool, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return 0, nil, false, err
	}
	defer tx.Rollback(context.Background())
	for _, s := range []string{"SET LOCAL lock_timeout='" + mediaLockTimeout + "'", "SET LOCAL statement_timeout='120s'"} {
		if _, err := tx.Exec(ctx, s); err != nil {
			return 0, nil, false, err
		}
	}
	if _, err := tx.Exec(ctx, `SELECT operations.operator_assert_repair($1,$2)`, fence.Owner, fence.Token); err != nil {
		return 0, nil, false, err
	}
	re := o.regex()
	after := cursor != nil
	endArgs := []any{o.scanRows()}
	if after {
		endArgs = []any{cursor[0], cursor[1], o.scanRows()}
	}
	var end []string
	var c, k string
	switch err := tx.QueryRow(ctx, t.windowEndSQL(after), endArgs...).Scan(&c, &k); {
	case err == nil:
		end = []string{c, k}
	case !errors.Is(err, pgx.ErrNoRows):
		return 0, nil, false, err
	}
	args := []any{re, o.BatchSize}
	if after {
		args = append(args, cursor[0], cursor[1])
	}
	if end != nil {
		args = append(args, end[0], end[1])
	}
	rows, err := tx.Query(ctx, t.selectSQL(after, end != nil), args...)
	if err != nil {
		return 0, nil, false, err
	}
	var chains, ids []string
	for rows.Next() {
		var a, b string
		if err := rows.Scan(&a, &b); err != nil {
			rows.Close()
			return 0, nil, false, err
		}
		chains, ids = append(chains, a), append(ids, b)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, nil, false, err
	}
	var changed int64
	if len(ids) > 0 {
		tag, err := tx.Exec(ctx, t.updateSQL(o.Inverse), re, t.keys, chains, ids)
		if err != nil {
			return 0, nil, false, err
		}
		changed = tag.RowsAffected()
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, nil, false, err
	}
	if len(ids) == o.BatchSize {
		// The window may hold more eligible rows: continue after the last one.
		return changed, []string{chains[len(ids)-1], ids[len(ids)-1]}, false, nil
	}
	if end == nil {
		return changed, nil, true, nil
	}
	return changed, end, false, nil
}

func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// mediaOutsideMetadata is the body without body.metadata, safe for non-object bodies.
const mediaOutsideMetadata = "CASE WHEN jsonb_typeof(body)='object' THEN body-'metadata' ELSE body END"

// mediaCounts reads every table's counts inside one read-only transaction.
func mediaCounts(ctx context.Context, pool *pgxpool.Pool, o mediaRefOptions) (store.Document, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(context.Background())
	if _, err := tx.Exec(ctx, "SET TRANSACTION READ ONLY"); err != nil {
		return nil, err
	}
	out := store.Document{}
	for _, t := range mediaTables {
		c, err := t.counts(ctx, tx, o)
		if err != nil {
			return nil, err
		}
		out[t.name] = c
	}
	return out, tx.Commit(ctx)
}

// runMediaRefBackfill performs one pass. Dry-run only reads. Apply requires the
// fenced repair operation in ctx; every batch rechecks that owner and token.
func runMediaRefBackfill(ctx context.Context, pool *pgxpool.Pool, o mediaRefOptions, progress io.Writer) (store.Document, error) {
	var fence maintenance.Fence
	if o.Apply {
		var owned bool
		fence, owned = maintenance.OperationFromContext(ctx)
		if !owned || fence.Kind != "repair" || fence.Owner == "" || fence.Token < 1 {
			return nil, errors.New("media-ref-backfill --apply requires a fenced repair operation")
		}
	}
	direction := "forward"
	if o.Inverse {
		direction = "inverse"
	}
	result := store.Document{"operation": "media-ref-backfill", "direction": direction, "apply": o.Apply, "batchSize": o.BatchSize, "scanRows": o.scanRows(), "sleepMs": o.Sleep.Milliseconds(), "tradingEnabled": false}
	changed := store.Document{}
	before, err := mediaCounts(ctx, pool, o)
	if err != nil {
		return nil, err
	}
	result["before"] = before
	if !o.Apply {
		return result, nil
	}
	batches := 0
	for _, t := range mediaTables {
		var total int64
		var cursor []string
		for done := false; !done; {
			var n int64
			var next []string
			var err error
			for attempt := 1; ; attempt++ {
				n, next, done, err = t.runBatch(ctx, pool, fence, o, cursor)
				if err == nil || !retryableMediaError(err) || attempt == mediaMaxAttempts {
					break
				}
				if err := sleepContext(ctx, time.Duration(attempt)*time.Second); err != nil {
					return nil, err
				}
			}
			if err != nil {
				return nil, fmt.Errorf("%s: %w", t.name, err)
			}
			total += n
			batches++
			if next != nil {
				cursor = next
			}
			if progress != nil && n > 0 {
				fmt.Fprintf(progress, "media-ref-backfill %s batch=%d rows=%d total=%d\n", t.name, batches, n, total)
			}
			if !done {
				if err := sleepContext(ctx, o.Sleep); err != nil {
					return nil, err
				}
			}
		}
		changed[t.name] = total
	}
	after, err := mediaCounts(ctx, pool, o)
	if err != nil {
		return nil, err
	}
	result["changedRows"], result["after"], result["batches"] = changed, after, batches
	return result, nil
}

func mediaRefOperator(ctx context.Context, db *store.DB, args []string) (store.Document, error) {
	opt, err := parseMediaRefArguments(args)
	if err != nil {
		return nil, err
	}
	if !opt.Apply {
		return runMediaRefBackfill(ctx, db.Pool, opt, os.Stderr)
	}
	var value store.Document
	err = maintenance.Run(ctx, db.Pool, "repair", "media-ref-backfill", func(work context.Context) error {
		var err error
		value, err = runMediaRefBackfill(work, db.Pool, opt, os.Stderr)
		return err
	})
	return value, err
}
