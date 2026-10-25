package admin

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

const (
	sqlObserverPoll     = 5 * time.Second
	historyCleanupBatch = 500
)

var errSQLObserverLeaseLost = errors.New("SQL observer lease lost")

// Columns and intervals are fixed source constants, never request input.
var sqlObserverTasks = [...]struct {
	section, column string
	interval        time.Duration
}{
	{"pipeline", "pipeline_due", time.Duration(sectionIntervals["pipeline"]) * time.Second},
	{"database", "database_due", time.Duration(sectionIntervals["database"]) * time.Second},
	{"databaseActivity", "activity_due", time.Duration(sectionIntervals["databaseActivity"]) * time.Second},
	{"history", "history_due", time.Minute},
	{"cleanup", "cleanup_due", time.Hour},
}

type sqlObserverLease struct {
	owner     string
	fence     int64
	at, until time.Time
	due       [len(sqlObserverTasks)]time.Time
}
type sqlObservation struct {
	source, status, reason string
	data                   any
}
type sqlSampleFunc func(context.Context, *store.DB, string) sqlObservation

func acquireSQLObserver(ctx context.Context, db *store.DB, owner string) (sqlObserverLease, bool, error) {
	lease := sqlObserverLease{owner: owner}
	err := db.Pool.QueryRow(ctx, `INSERT INTO console_observe.sql_observer AS current(singleton,owner,fence,lease_until)
 VALUES(true,$1,1,clock_timestamp()+interval '30 seconds')
 ON CONFLICT(singleton) DO UPDATE SET owner=EXCLUDED.owner,
 fence=CASE WHEN current.owner=EXCLUDED.owner AND current.lease_until>clock_timestamp() THEN current.fence ELSE current.fence+1 END,
 lease_until=clock_timestamp()+interval '30 seconds'
 WHERE current.owner=EXCLUDED.owner OR current.lease_until<=clock_timestamp()
 RETURNING fence,clock_timestamp(),lease_until,pipeline_due,database_due,activity_due,history_due,cleanup_due`,
		owner).Scan(&lease.fence, &lease.at, &lease.until, &lease.due[0], &lease.due[1], &lease.due[2], &lease.due[3], &lease.due[4])
	if errors.Is(err, pgx.ErrNoRows) {
		return lease, false, nil
	}
	return lease, err == nil, err
}

// No session or connection is held while sampling. All writes and the durable
// next deadline commit together only while the same DB-clock lease is current.
func publishSQLObserverTask(ctx context.Context, db *store.DB, lease sqlObserverLease, task int, write func(context.Context, pgx.Tx) (time.Duration, error)) error {
	if task < 0 || task >= len(sqlObserverTasks) {
		return errors.New("unsupported SQL observer task")
	}
	tx, err := db.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() {
		rollback, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		tx.Rollback(rollback)
	}()
	if _, err = tx.Exec(ctx, `SET LOCAL lock_timeout='250ms';SET LOCAL statement_timeout='2500ms'`); err != nil {
		return err
	}
	var current bool
	err = tx.QueryRow(ctx, `SELECT singleton FROM console_observe.sql_observer
 WHERE singleton AND owner=$1 AND fence=$2 AND lease_until>clock_timestamp() FOR UPDATE`, lease.owner, lease.fence).Scan(&current)
	if errors.Is(err, pgx.ErrNoRows) {
		return errSQLObserverLeaseLost
	}
	if err != nil {
		return err
	}
	delay, err := write(ctx, tx)
	if err != nil {
		return err
	}
	if delay == 0 {
		delay = sqlObserverTasks[task].interval
	}
	tag, err := tx.Exec(ctx, fmt.Sprintf(`UPDATE console_observe.sql_observer SET %s=clock_timestamp()+($3::bigint*interval '1 millisecond')
 WHERE singleton AND owner=$1 AND fence=$2 AND lease_until>clock_timestamp()`, sqlObserverTasks[task].column),
		lease.owner, lease.fence, delay.Milliseconds())
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errSQLObserverLeaseLost
	}
	return tx.Commit(ctx)
}

func collectSQLObservation(ctx context.Context, db *store.DB, section string) sqlObservation {
	out := sqlObservation{source: "postgresql", status: "ok"}
	switch section {
	case "pipeline":
		value, status, reason, err := collectPipeline(ctx, db)
		out.status, out.reason = status, reason
		if err == nil {
			out.data = value
		}
	case "database":
		value, err := collectDatabase(ctx, db)
		if capabilities, ok := value["capabilities"].(map[string]any); ok && capabilities["status"] != "ok" {
			out.status, out.reason = "partial", "Some database diagnostics are unavailable"
			if capabilities["status"] == "unsupported" {
				out.reason = "Privileged database diagnostics are not configured"
			}
		}
		if err != nil {
			out.status, out.reason = "unavailable", "Database statistics could not be observed"
		} else {
			out.data = value
		}
	case "databaseActivity":
		out.source = "postgresql-activity"
		value, err := collectDatabaseActivity(ctx, db)
		if capability, ok := value["capability"].(map[string]any); ok && capability["status"] != "available" {
			out.status, out.reason = "partial", "Database activity tracking is incomplete"
		}
		if err != nil {
			out.status, out.reason = "unavailable", "Database activity could not be observed"
		} else {
			out.data = value
		}
	default:
		out.status, out.reason = "unavailable", "Unsupported SQL observation"
	}
	return out
}

// One pass executes each due task at most once, with a lease renewal between
// tasks. Durable deadlines survive takeover; overdue intervals are not replayed.
func runSQLObserverPass(ctx context.Context, db *store.DB, owner string, sample sqlSampleFunc) error {
	acquire := func() (sqlObserverLease, bool, error) {
		c, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		return acquireSQLObserver(c, db, owner)
	}
	lease, held, err := acquire()
	if err != nil || !held {
		return err
	}
	ran := false
	var taskErrors error
	for task, definition := range sqlObserverTasks {
		if err := ctx.Err(); err != nil {
			return err
		}
		if lease.due[task].After(lease.at) {
			continue
		}
		if ran {
			lease, held, err = acquire()
			if err != nil || !held {
				return err
			}
			if lease.due[task].After(lease.at) {
				continue
			}
		}
		ran = true
		var observation sqlObservation
		if task < 3 {
			read, cancel := context.WithTimeout(ctx, 12*time.Second)
			observation = sample(read, db, definition.section)
			cancel()
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		write, cancel := context.WithTimeout(ctx, 3*time.Second)
		err = publishSQLObserverTask(write, db, lease, task, func(c context.Context, tx pgx.Tx) (time.Duration, error) {
			switch definition.section {
			case "history":
				return 0, aggregateHistoryTo(c, tx)
			case "cleanup":
				deleted, err := cleanupHistory(c, tx)
				if deleted == historyCleanupBatch {
					return sqlObserverPoll, err
				}
				return 0, err
			default:
				return 0, saveObservationTo(c, tx, definition.section, observation.source, observation.status, observation.reason, observation.data)
			}
		})
		cancel()
		if err != nil {
			if errors.Is(err, errSQLObserverLeaseLost) || ctx.Err() != nil {
				return errors.Join(taskErrors, err)
			}
			// A malformed sample or failed history task must not starve other
			// sources or cleanup. Its due time remains unchanged for retry.
			taskErrors = errors.Join(taskErrors, fmt.Errorf("%s: %w", definition.section, err))
		}
	}
	return taskErrors
}

func runSQLObserver(ctx context.Context, db *store.DB) error {
	var owner string
	for ctx.Err() == nil {
		if owner == "" {
			var bytes [32]byte
			if _, err := rand.Read(bytes[:]); err == nil {
				owner = hex.EncodeToString(bytes[:])
			}
		}
		if owner == "" {
			slog.Warn("SQL observer identity unavailable")
		} else if err := runSQLObserverPass(ctx, db, owner, collectSQLObservation); err != nil && ctx.Err() == nil && !errors.Is(err, errSQLObserverLeaseLost) {
			// Coordination/database failures affect diagnostics only. Returning here
			// would make the existing worker supervisor cancel ingestion.
			slog.Warn("SQL observer pass unavailable")
		}
		timer := time.NewTimer(sqlObserverPoll)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
	// Do not add a shutdown database dependency; the short lease expires naturally.
	return ctx.Err()
}

// A transaction already holding the current observer lease calls this once per
// pass. Time-range candidates and fixed section cutoffs use existing indexes;
// no whole-table row_number ranking or unbounded delete remains.
func cleanupHistory(ctx context.Context, tx pgx.Tx) (int64, error) {
	tag, err := tx.Exec(ctx, `WITH candidates AS MATERIALIZED (
 (SELECT section,sampled_at FROM console_observe.history WHERE sampled_at<now()-interval '7 days' ORDER BY sampled_at LIMIT $1)
 UNION ALL
 (SELECT section,sampled_at FROM console_observe.history WHERE sampled_at>now()+interval '5 minutes' ORDER BY sampled_at LIMIT $1)
 ), victims AS (
 SELECT h.section,h.sampled_at FROM console_observe.history h JOIN candidates c USING(section,sampled_at)
 ORDER BY h.sampled_at LIMIT $1 FOR UPDATE OF h SKIP LOCKED
 )
 DELETE FROM console_observe.history h USING victims v WHERE h.section=v.section AND h.sampled_at=v.sampled_at`, historyCleanupBatch)
	if err != nil {
		return 0, err
	}
	deleted := tag.RowsAffected()
	for _, section := range []string{"pipeline", "kubernetes", "database", "databaseActivity", "exporter", "backups"} {
		if deleted == historyCleanupBatch {
			break
		}
		tag, err = tx.Exec(ctx, `WITH cutoff AS MATERIALIZED (
 SELECT sampled_at FROM console_observe.history WHERE section=$1 ORDER BY sampled_at DESC OFFSET 10080 LIMIT 1
 ), victims AS (
 SELECT h.section,h.sampled_at FROM console_observe.history h CROSS JOIN cutoff c
 WHERE h.section=$1 AND h.sampled_at<=c.sampled_at ORDER BY h.sampled_at LIMIT $2 FOR UPDATE OF h SKIP LOCKED
 )
 DELETE FROM console_observe.history h USING victims v WHERE h.section=v.section AND h.sampled_at=v.sampled_at`, section, historyCleanupBatch-deleted)
		if err != nil {
			return 0, err
		}
		deleted += tag.RowsAffected()
	}
	return deleted, nil
}
