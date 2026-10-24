package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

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
	err := db.Pool.QueryRow(ctx, `INSERT INTO worker_leases(name,owner,fence,lease_until) VALUES($1,$2,1,clock_timestamp()+make_interval(secs=>$3)) ON CONFLICT(name) DO UPDATE SET owner=EXCLUDED.owner,fence=worker_leases.fence+1,lease_until=clock_timestamp()+make_interval(secs=>$3) WHERE worker_leases.lease_until<=clock_timestamp() RETURNING fence`, name, owner, ttl.Seconds()).Scan(&l.Token)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrWorkerLeaseHeld
	}
	return l, err
}

func (l *WorkerLease) Renew(ctx context.Context, ttl time.Duration) error {
	if ttl <= 0 || ttl > 2*time.Minute {
		return errors.New("invalid worker lease duration")
	}
	tag, err := l.DB.Pool.Exec(ctx, `UPDATE worker_leases SET lease_until=clock_timestamp()+make_interval(secs=>$4) WHERE name=$1 AND owner=$2 AND fence=$3 AND lease_until>clock_timestamp()`, l.Name, l.Owner, l.Token, ttl.Seconds())
	if err == nil && tag.RowsAffected() != 1 {
		return ErrWorkerLeaseLost
	}
	return err
}

func (l *WorkerLease) Release(ctx context.Context) error {
	tag, err := l.DB.Pool.Exec(ctx, `UPDATE worker_leases SET lease_until=clock_timestamp() WHERE name=$1 AND owner=$2 AND fence=$3`, l.Name, l.Owner, l.Token)
	if err == nil && tag.RowsAffected() != 1 {
		return ErrWorkerLeaseLost
	}
	return err
}

// Assert locks the lease until the projection transaction commits. Check it
// again after the callback: PostgreSQL now() is fixed at transaction start and
// would incorrectly admit a transaction that outlives its lease.
func (l *WorkerLease) Assert(ctx context.Context, tx pgx.Tx) error {
	var live bool
	err := tx.QueryRow(ctx, `SELECT owner=$2 AND fence=$3 AND lease_until>clock_timestamp() FROM worker_leases WHERE name=$1 FOR UPDATE`, l.Name, l.Owner, l.Token).Scan(&live)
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
