package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"time"
	"unicode/utf8"

	"github.com/benelferink/nft-market/backend/internal/maintenance"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// collection-title-refresh recomputes collection titles with the same Go
// function the collection-refresh job uses (store.DeriveCollectionTitle), for
// collections whose assets have not changed since the derivation was fixed
// (archived NFT-440). It runs dry by default. Every proposed change is one JSONL line
// {"policy","old","new"} on the manifest stream (stdout); --apply writes each
// batch's lines after its updates, just before commit, only for rows that
// updated; and --inverse MANIFEST restores the old title
// wherever the title still equals the new one. Owner-set titles are never read
// as changeable and never written.
const (
	titleDefaultBatch = 200
	titleMaxBatch     = 2000
	titleMaxTitle     = 1000
	titleMaxManifest  = 64 << 20
)

var titlePolicyPattern = regexp.MustCompile(`^[0-9a-fA-F]{56}$`)

type titleRefreshOptions struct {
	Apply     bool
	Inverse   bool
	Manifest  string
	BatchSize int
	Sleep     time.Duration
}

func parseTitleRefreshArguments(args []string) (titleRefreshOptions, error) {
	opt := titleRefreshOptions{BatchSize: titleDefaultBatch, Sleep: mediaDefaultSleep}
	fs := flag.NewFlagSet("collection-title-refresh", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dry := fs.Bool("dry-run", false, "")
	fs.BoolVar(&opt.Apply, "apply", false, "")
	fs.StringVar(&opt.Manifest, "inverse", "", "")
	fs.IntVar(&opt.BatchSize, "batch-size", titleDefaultBatch, "")
	fs.DurationVar(&opt.Sleep, "sleep", mediaDefaultSleep, "")
	usage := errors.New("collection-title-refresh accepts [--dry-run|--apply] [--inverse MANIFEST] [--batch-size N] [--sleep DURATION]")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *dry && opt.Apply {
		return opt, usage
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	opt.Inverse = set["inverse"]
	if opt.Inverse && opt.Manifest == "" {
		return opt, usage
	}
	if opt.BatchSize < 1 || opt.BatchSize > titleMaxBatch || opt.Sleep < 0 || opt.Sleep > mediaMaxSleep {
		return opt, fmt.Errorf("collection-title-refresh batch size must be 1..%d and sleep 0..%s", titleMaxBatch, mediaMaxSleep)
	}
	return opt, nil
}

type titleChange struct {
	Policy string `json:"policy"`
	Old    string `json:"old"`
	New    string `json:"new"`
}

// titleLockSQL reads one keyset batch of collections. In apply mode it locks
// them (FOR UPDATE, the lock the refresh job takes) in this statement alone: the
// stems are aggregated by titleStemsSQL afterwards, so that its snapshot is
// taken once the locks are held and cannot predate a refresh that held them.
const titleLockSQL = `SELECT policy_id,title,title_owner_set IS TRUE FROM catalogue.collections WHERE chain='cardano' AND policy_id>$1 ORDER BY policy_id LIMIT $2`

// titleStemsSQL aggregates the stored stems exactly as RefreshLockedCollection
// does (reference tokens excluded, C collation extremes).
const titleStemsSQL = `SELECT policy_id,count(*),count(DISTINCT NULLIF(collection_stem,'')),COALESCE(max(collection_stem),''),
  COALESCE(min(NULLIF(collection_stem,'') COLLATE "C"),''),COALESCE(max(NULLIF(collection_stem,'') COLLATE "C"),'')
  FROM catalogue.assets WHERE chain='cardano' AND policy_id=ANY($1::text[]) AND left(lower(asset_name),8)<>'000643b0' GROUP BY policy_id`

const titleUpdateSQL = `UPDATE catalogue.collections SET title=$2,body=CASE WHEN jsonb_typeof(body)='object' THEN body||jsonb_build_object('title',$2::text) ELSE body END
WHERE chain='cardano' AND policy_id=$1 AND title_owner_set IS NOT TRUE AND title=$3`

type titleStats struct {
	Scanned, OwnerSet, NoAssets, Unchanged, Unsafe, Planned, Applied, Skipped int64
}

func (s titleStats) document() store.Document {
	return store.Document{"scanned": s.Scanned, "ownerSet": s.OwnerSet, "noAssets": s.NoAssets, "unchanged": s.Unchanged, "unsafeSkipped": s.Unsafe, "planned": s.Planned, "applied": s.Applied, "skippedChanged": s.Skipped}
}

type titleQuerier interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

type titleInput struct {
	title, stem, first, last string
	owner                    bool
	assets, stems            int64
}

// titleBatch plans one keyset batch. It returns the changes, the last policy
// read (the next cursor) and whether the table is exhausted.
func titleBatch(ctx context.Context, q titleQuerier, lock bool, cursor string, size int, stats *titleStats) ([]titleChange, string, bool, error) {
	sql := titleLockSQL
	if lock {
		sql += " FOR UPDATE"
	}
	rows, err := q.Query(ctx, sql, cursor, size)
	if err != nil {
		return nil, cursor, false, err
	}
	var policies []string
	inputs := map[string]*titleInput{}
	for rows.Next() {
		var policy string
		in := &titleInput{}
		if err := rows.Scan(&policy, &in.title, &in.owner); err != nil {
			rows.Close()
			return nil, cursor, false, err
		}
		policies = append(policies, policy)
		inputs[policy] = in
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, cursor, false, err
	}
	if len(policies) == 0 {
		return nil, cursor, true, nil
	}
	rows, err = q.Query(ctx, titleStemsSQL, policies)
	if err != nil {
		return nil, cursor, false, err
	}
	for rows.Next() {
		var policy string
		var assets, stems int64
		var stem, first, last string
		if err := rows.Scan(&policy, &assets, &stems, &stem, &first, &last); err != nil {
			rows.Close()
			return nil, cursor, false, err
		}
		if in := inputs[policy]; in != nil {
			in.assets, in.stems, in.stem, in.first, in.last = assets, stems, stem, first, last
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, cursor, false, err
	}
	var changes []titleChange
	for _, policy := range policies {
		in := inputs[policy]
		stats.Scanned++
		switch {
		case in.owner:
			stats.OwnerSet++
		case in.assets == 0:
			stats.NoAssets++
		default:
			next := store.DeriveCollectionTitle(policy, int(in.stems), in.stem, in.first, in.last)
			c := titleChange{policy, in.title, next}
			switch {
			case next == in.title:
				stats.Unchanged++
			case !validTitleChange(c):
				stats.Unsafe++
			default:
				changes = append(changes, c)
			}
		}
	}
	return changes, policies[len(policies)-1], len(policies) < size, nil
}

// validTitleChange is what the manifest reader accepts, so the forward run
// never writes a change its own inverse would refuse. A stored title may be
// empty (a collection created before its first refresh); a new one never is.
func validTitleChange(c titleChange) bool {
	return titlePolicyPattern.MatchString(c.Policy) && c.New != "" && c.Old != c.New &&
		utf8.ValidString(c.Old) && utf8.ValidString(c.New) && len(c.Old) <= titleMaxTitle && len(c.New) <= titleMaxTitle
}

func writeTitleLines(w io.Writer, changes []titleChange) error {
	for _, c := range changes {
		line, err := json.Marshal(c)
		if err != nil {
			return err
		}
		if _, err := w.Write(append(line, '\n')); err != nil {
			return err
		}
	}
	return nil
}

func titleTx(ctx context.Context, pool *pgxpool.Pool, fence *maintenance.Fence) (pgx.Tx, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	if fence == nil {
		if _, err := tx.Exec(ctx, "SET TRANSACTION READ ONLY"); err != nil {
			tx.Rollback(context.Background())
			return nil, err
		}
		return tx, nil
	}
	for _, s := range []string{"SET LOCAL lock_timeout='" + mediaLockTimeout + "'", "SET LOCAL statement_timeout='120s'"} {
		if _, err := tx.Exec(ctx, s); err != nil {
			tx.Rollback(context.Background())
			return nil, err
		}
	}
	if _, err := tx.Exec(ctx, `SELECT operations.operator_assert_repair($1,$2)`, fence.Owner, fence.Token); err != nil {
		tx.Rollback(context.Background())
		return nil, err
	}
	return tx, nil
}

// applyTitleChanges returns the changes whose row updated.
func applyTitleChanges(ctx context.Context, tx pgx.Tx, changes []titleChange, inverse bool) (updated []titleChange, applied, skipped int64, err error) {
	for _, c := range changes {
		want, old := c.New, c.Old
		if inverse {
			want, old = c.Old, c.New
		}
		tag, err := tx.Exec(ctx, titleUpdateSQL, c.Policy, want, old)
		if err != nil {
			return nil, 0, 0, err
		}
		if tag.RowsAffected() == 1 {
			updated = append(updated, c)
			applied++
		} else {
			skipped++
		}
	}
	return updated, applied, skipped, nil
}

func retryTitle(ctx context.Context, fn func() error) error {
	for attempt := 1; ; attempt++ {
		err := fn()
		if err == nil || !retryableMediaError(err) || attempt >= mediaMaxAttempts {
			return err
		}
		if err := sleepContext(ctx, time.Duration(attempt)*time.Second); err != nil {
			return err
		}
	}
}

// runTitleRefresh performs one pass over every collection. A dry run only
// reads. Apply requires the fenced repair operation in ctx and rechecks it in
// every batch transaction.
func runTitleRefresh(ctx context.Context, pool *pgxpool.Pool, o titleRefreshOptions, manifest, progress io.Writer) (store.Document, error) {
	var fence *maintenance.Fence
	if o.Apply {
		f, owned := maintenance.OperationFromContext(ctx)
		if !owned || f.Kind != "repair" || f.Owner == "" || f.Token < 1 {
			return nil, errors.New("collection-title-refresh --apply requires a fenced repair operation")
		}
		fence = &f
	}
	var stats titleStats
	cursor := ""
	batches := 0
	for done := false; !done; {
		var changes []titleChange
		err := retryTitle(ctx, func() error {
			tx, err := titleTx(ctx, pool, fence)
			if err != nil {
				return err
			}
			defer tx.Rollback(context.Background())
			batch := titleStats{}
			var next string
			changes, next, done, err = titleBatch(ctx, tx, o.Apply, cursor, o.BatchSize, &batch)
			if err != nil {
				return err
			}
			if o.Apply {
				updated, applied, skipped, err := applyTitleChanges(ctx, tx, changes, false)
				if err != nil {
					return err
				}
				// Only rows that updated, written just before commit: a retried
				// batch never leaves a stale or conflicting line.
				if err := writeTitleLines(manifest, updated); err != nil {
					return err
				}
				batch.Applied, batch.Skipped = applied, skipped
			}
			if err := tx.Commit(ctx); err != nil {
				return err
			}
			cursor = next
			stats.Scanned += batch.Scanned
			stats.OwnerSet += batch.OwnerSet
			stats.NoAssets += batch.NoAssets
			stats.Unchanged += batch.Unchanged
			stats.Unsafe += batch.Unsafe
			stats.Applied += batch.Applied
			stats.Skipped += batch.Skipped
			stats.Planned += int64(len(changes))
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("collection-title-refresh after %q: %w", cursor, err)
		}
		if !o.Apply {
			if err := writeTitleLines(manifest, changes); err != nil {
				return nil, err
			}
		}
		batches++
		if progress != nil && len(changes) > 0 {
			fmt.Fprintf(progress, "collection-title-refresh batch=%d cursor=%s planned=%d applied=%d\n", batches, cursor, stats.Planned, stats.Applied)
		}
		if !done {
			if err := sleepContext(ctx, o.Sleep); err != nil {
				return nil, err
			}
		}
	}
	return store.Document{"operation": "collection-title-refresh", "direction": "forward", "apply": o.Apply, "batchSize": o.BatchSize, "batches": batches, "summary": stats.document(), "tradingEnabled": false}, nil
}

// readTitleManifest parses a saved manifest stream: one change per line;
// anything else (the summary object) is ignored. A malformed change is refused.
func readTitleManifest(r io.Reader) ([]titleChange, error) {
	var out []titleChange
	raw, err := io.ReadAll(io.LimitReader(r, titleMaxManifest+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > titleMaxManifest {
		return nil, errors.New("manifest is too large")
	}
	scan := bufio.NewScanner(bytes.NewReader(raw))
	scan.Buffer(make([]byte, 64<<10), 1<<20)
	seen := map[string]titleChange{}
	for scan.Scan() {
		line := bytes.TrimSpace(scan.Bytes())
		if len(line) == 0 {
			continue
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(line, &raw); err != nil {
			return nil, fmt.Errorf("manifest line is not JSON: %w", err)
		}
		if _, ok := raw["policy"]; !ok {
			continue // the summary object
		}
		var c titleChange
		dec := json.NewDecoder(bytes.NewReader(line))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&c); err != nil {
			return nil, fmt.Errorf("manifest change rejected: %w", err)
		}
		if !validTitleChange(c) {
			return nil, fmt.Errorf("manifest change for %q is invalid", c.Policy)
		}
		// A retried batch writes its lines again; an identical repeat is harmless.
		if prior, ok := seen[c.Policy]; ok {
			if prior != c {
				return nil, fmt.Errorf("manifest repeats policy %s with different titles", c.Policy)
			}
			continue
		}
		seen[c.Policy] = c
		out = append(out, c)
	}
	if err := scan.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, errors.New("manifest holds no changes")
	}
	return out, nil
}

// runTitleInverse restores each manifest row's old title where the title still
// equals the new one. A dry run counts the rows it would restore.
func runTitleInverse(ctx context.Context, pool *pgxpool.Pool, o titleRefreshOptions, changes []titleChange, progress io.Writer) (store.Document, error) {
	var fence *maintenance.Fence
	if o.Apply {
		f, owned := maintenance.OperationFromContext(ctx)
		if !owned || f.Kind != "repair" || f.Owner == "" || f.Token < 1 {
			return nil, errors.New("collection-title-refresh --apply requires a fenced repair operation")
		}
		fence = &f
	}
	var restorable, applied, skipped int64
	for start := 0; start < len(changes); start += o.BatchSize {
		batch := changes[start:min(start+o.BatchSize, len(changes))]
		err := retryTitle(ctx, func() error {
			tx, err := titleTx(ctx, pool, fence)
			if err != nil {
				return err
			}
			defer tx.Rollback(context.Background())
			if !o.Apply {
				for _, c := range batch {
					var n int
					if err := tx.QueryRow(ctx, `SELECT count(*) FROM catalogue.collections WHERE chain='cardano' AND policy_id=$1 AND title_owner_set IS NOT TRUE AND title=$2`, c.Policy, c.New).Scan(&n); err != nil {
						return err
					}
					restorable += int64(n)
				}
				return tx.Commit(ctx)
			}
			_, a, s, err := applyTitleChanges(ctx, tx, batch, true)
			if err != nil {
				return err
			}
			if err := tx.Commit(ctx); err != nil {
				return err
			}
			applied += a
			skipped += s
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("collection-title-refresh inverse at %d: %w", start, err)
		}
		if progress != nil && o.Apply {
			fmt.Fprintf(progress, "collection-title-refresh inverse rows=%d restored=%d\n", start+len(batch), applied)
		}
		if start+o.BatchSize < len(changes) {
			if err := sleepContext(ctx, o.Sleep); err != nil {
				return nil, err
			}
		}
	}
	return store.Document{"operation": "collection-title-refresh", "direction": "inverse", "apply": o.Apply, "batchSize": o.BatchSize, "summary": store.Document{"manifestRows": int64(len(changes)), "restorable": restorable, "restored": applied, "skippedChanged": skipped}, "tradingEnabled": false}, nil
}

func titleRefreshOperator(ctx context.Context, db *store.DB, args []string, manifest, progress io.Writer) (store.Document, error) {
	opt, err := parseTitleRefreshArguments(args)
	if err != nil {
		return nil, err
	}
	run := func(c context.Context) (store.Document, error) {
		if !opt.Inverse {
			return runTitleRefresh(c, db.Pool, opt, manifest, progress)
		}
		file, err := os.Open(opt.Manifest)
		if err != nil {
			return nil, errors.New("title manifest unavailable")
		}
		defer file.Close()
		changes, err := readTitleManifest(file)
		if err != nil {
			return nil, err
		}
		return runTitleInverse(c, db.Pool, opt, changes, progress)
	}
	if !opt.Apply {
		return run(ctx)
	}
	var value store.Document
	err = maintenance.Run(ctx, db.Pool, "repair", "collection-title-refresh", func(work context.Context) error {
		var err error
		value, err = run(work)
		return err
	})
	return value, err
}
