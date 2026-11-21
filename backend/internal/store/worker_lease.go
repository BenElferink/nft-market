package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// IsLockTimeout reports PostgreSQL lock_not_available (55P03), raised when a
// statement exceeds lock_timeout while waiting on a row lock.
func IsLockTimeout(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "55P03"
}

var ErrWorkerLeaseHeld = errors.New("chain source is owned by another worker")
var ErrWorkerLeaseLost = errors.New("chain source lease expired or replaced")

// WorkerLease is immutable. Renewal changes only the database row; a saved
// process/fence pair cannot become valid again after a replacement is admitted.
type WorkerLease struct {
	DB    *DB
	Name  string
	Owner string
	Token int64
}

func (db *DB) AcquireWorkerLease(ctx context.Context, name, owner string, ttl time.Duration) (*WorkerLease, error) {
	if name == "" || owner == "" || ttl <= 0 || ttl > 2*time.Minute {
		return nil, errors.New("invalid worker lease identity or duration")
	}
	l := &WorkerLease{DB: db, Name: name, Owner: owner}
	// The server-side lock timeout bounds the statement even if the client
	// gives up, so no orphaned backend can later take over under this owner.
	err := db.WithTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout = '5s'`); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `INSERT INTO worker_leases(name,owner,fence,lease_until) VALUES($1,$2,1,clock_timestamp()+make_interval(secs=>$3)) ON CONFLICT(name) DO UPDATE SET owner=EXCLUDED.owner,fence=worker_leases.fence+1,lease_until=clock_timestamp()+make_interval(secs=>$3) WHERE worker_leases.lease_until<=clock_timestamp() RETURNING fence`, name, owner, ttl.Seconds()).Scan(&l.Token)
	})
	if errors.Is(err, pgx.ErrNoRows) || IsLockTimeout(err) {
		return nil, ErrWorkerLeaseHeld
	}
	return l, err
}

// leasePool prefers the reserved connection: renewal must not queue behind
// pipeline transactions that hold every shared-pool connection.
func (l *WorkerLease) leasePool() *pgxpool.Pool {
	if l.DB.LeasePool != nil {
		return l.DB.LeasePool
	}
	return l.DB.Pool
}

func (l *WorkerLease) Renew(ctx context.Context, ttl time.Duration) error {
	if ttl <= 0 || ttl > 2*time.Minute {
		return errors.New("invalid worker lease duration")
	}
	tag, err := l.leasePool().Exec(ctx, `UPDATE worker_leases SET lease_until=clock_timestamp()+make_interval(secs=>$4) WHERE name=$1 AND owner=$2 AND fence=$3 AND lease_until>clock_timestamp()`, l.Name, l.Owner, l.Token, ttl.Seconds())
	if err == nil && tag.RowsAffected() != 1 {
		return ErrWorkerLeaseLost
	}
	return err
}

func (l *WorkerLease) Release(ctx context.Context) error {
	const q = `UPDATE worker_leases SET lease_until=clock_timestamp() WHERE name=$1 AND owner=$2 AND fence=$3`
	tag, err := l.leasePool().Exec(ctx, q, l.Name, l.Owner, l.Token)
	if err != nil && l.DB.LeasePool != nil && !errors.Is(err, ErrWorkerLeaseLost) && ctx.Err() == nil {
		// The reserved connection failed; try once on the shared pool.
		tag, err = l.DB.Pool.Exec(ctx, q, l.Name, l.Owner, l.Token)
	}
	if err == nil && tag.RowsAffected() != 1 {
		return ErrWorkerLeaseLost
	}
	return err
}

// Check verifies owner, fence and deadline without locking the lease row, so
// renewal and takeover never wait on a long transaction. It is advisory: a
// later Assert is what makes the answer binding.
func (l *WorkerLease) Check(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) error {
	return l.query(ctx, q, "")
}

// Assert locks the lease until the projection transaction commits. It must be
// the final statement before COMMIT: any earlier call would hold the row lock
// through the callback and block Renew and takeover. Check it with the
// database wall clock, since PostgreSQL now() is fixed at transaction start and
// would incorrectly admit a transaction that outlives its lease.
func (l *WorkerLease) Assert(ctx context.Context, tx pgx.Tx) error {
	return l.query(ctx, tx, " FOR UPDATE")
}

func (l *WorkerLease) query(ctx context.Context, q interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, lock string) error {
	var live bool
	err := q.QueryRow(ctx, `SELECT owner=$2 AND fence=$3 AND lease_until>clock_timestamp() FROM worker_leases WHERE name=$1`+lock, l.Name, l.Owner, l.Token).Scan(&live)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !live) {
		return ErrWorkerLeaseLost
	}
	return err
}

type workerLeaseContextKey struct{}

func WithWorkerLease(ctx context.Context, l *WorkerLease) context.Context {
	return context.WithValue(ctx, workerLeaseContextKey{}, l)
}

func WorkerLeaseFromContext(ctx context.Context) *WorkerLease {
	l, _ := ctx.Value(workerLeaseContextKey{}).(*WorkerLease)
	return l
}
