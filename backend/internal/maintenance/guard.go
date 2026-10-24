// Package maintenance coordinates long SQL operations and platform resizes.
// A durable owner is never replaced merely because a process or lease expired.
package maintenance

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Must match store.Migrate. A legacy migration holding this key already blocks
// controller admission, even before all operator tools adopt the durable row.
const AdvisoryKey int64 = 1095191378

var ErrBusy = errors.New("SQL maintenance or capacity change is active")

type Fence struct {
	Kind      string
	Owner     string
	Token     int64
	StartedAt *time.Time
}
type Guard struct {
	Conn            *pgxpool.Conn
	closed          bool
	ownedConnection bool
}

// LockConn borrows a caller-owned connection and owns exactly one advisory
// count. Close unlocks that count, but never releases the borrowed pool handle.
func LockConn(ctx context.Context, c *pgxpool.Conn) (*Guard, error) {
	var ok bool
	if err := c.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, AdvisoryKey).Scan(&ok); err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrBusy
	}
	return &Guard{Conn: c}, nil
}
func Lock(ctx context.Context, pool *pgxpool.Pool) (*Guard, error) {
	c, err := pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	g, err := LockConn(ctx, c)
	if err != nil {
		c.Release()
		return nil, err
	}
	g.ownedConnection = true
	return g, nil
}

func (g *Guard) Close() {
	if g == nil || g.closed {
		return
	}
	g.closed = true
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var ok bool
	if err := g.Conn.QueryRow(ctx, `SELECT pg_advisory_unlock($1)`, AdvisoryKey).Scan(&ok); err != nil || !ok {
		_ = g.Conn.Conn().Close(ctx)
	}
	if g.ownedConnection {
		g.Conn.Release()
	}
}

type Querier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func NewOwner(command string) (string, error) {
	if !regexp.MustCompile(`^[a-z][a-z-]{0,40}$`).MatchString(command) {
		return "", errors.New("invalid maintenance command")
	}
	var identity [16]byte
	if _, err := rand.Read(identity[:]); err != nil {
		return "", err
	}
	return command + ":" + hex.EncodeToString(identity[:]), nil
}
func validIdentity(kind, owner string) bool {
	return (kind == "migration" || kind == "replay" || kind == "repair") && regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`).MatchString(owner)
}
func helpersAvailable(ctx context.Context, q Querier) (bool, error) {
	var available bool
	err := q.QueryRow(ctx, `SELECT to_regprocedure('public.maintenance_acquire(text,text)') IS NOT NULL`).Scan(&available)
	return available, err
}
func requireSchemaOwner(ctx context.Context, q Querier) error {
	var owner bool
	if err := q.QueryRow(ctx, `SELECT current_user=pg_get_userbyid(relowner) FROM pg_catalog.pg_class WHERE oid=to_regclass('public.platform_change_fence')`).Scan(&owner); err != nil || !owner {
		return errors.New("maintenance helpers require migration038 before restricted operator use")
	}
	return nil
}
func ReadFence(ctx context.Context, q Querier) (Fence, error) {
	var f Fence
	helpers, err := helpersAvailable(ctx, q)
	if err != nil {
		return f, err
	}
	sql := `SELECT kind,owner,token,started_at FROM public.platform_change_fence WHERE singleton`
	if helpers {
		sql = `SELECT kind,owner,token,started_at FROM public.maintenance_fence()`
	}
	err = q.QueryRow(ctx, sql).Scan(&f.Kind, &f.Owner, &f.Token, &f.StartedAt)
	return f, err
}
func (g *Guard) Fence(ctx context.Context) (Fence, error) { return ReadFence(ctx, g.Conn) }

// Claim reuses a held advisory session or its transaction. Before038 only the
// actual schema owner may use direct SQL; it never grants an operator fallback.
func Claim(ctx context.Context, q Querier, kind, owner string) (Fence, error) {
	var f Fence
	if !validIdentity(kind, owner) {
		return f, errors.New("invalid maintenance owner or kind")
	}
	helpers, err := helpersAvailable(ctx, q)
	if err != nil {
		return f, err
	}
	sql := `SELECT kind,owner,token,started_at FROM public.maintenance_acquire($1,$2)`
	if !helpers {
		if err = requireSchemaOwner(ctx, q); err != nil {
			return f, err
		}
		sql = `UPDATE public.platform_change_fence SET kind=$1,owner=$2,token=token+1,started_at=clock_timestamp() WHERE singleton AND kind='' AND NOT EXISTS(SELECT FROM public.capacity_intents WHERE status IN('prepared','submitted','ambiguous')) RETURNING kind,owner,token,started_at`
	}
	err = q.QueryRow(ctx, sql, kind, owner).Scan(&f.Kind, &f.Owner, &f.Token, &f.StartedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrBusy
	}
	return f, err
}

// AcquireMaintenance holds the connection/advisory session for callers such as
// migrations. BeginOperation below releases that short session for pool1 work.
func AcquireMaintenance(ctx context.Context, pool *pgxpool.Pool, kind, owner string) (*Guard, Fence, error) {
	if !validIdentity(kind, owner) {
		return nil, Fence{}, errors.New("invalid maintenance owner or kind")
	}
	g, err := Lock(ctx, pool)
	if err != nil {
		return nil, Fence{}, err
	}
	f, err := Claim(ctx, g.Conn, kind, owner)
	if err != nil {
		g.Close()
		return nil, Fence{}, err
	}
	return g, f, nil
}
func (g *Guard) ReleaseMaintenance(ctx context.Context, f Fence) error {
	if g.closed || !validIdentity(f.Kind, f.Owner) || f.Token < 1 {
		return ErrBusy
	}
	helpers, err := helpersAvailable(ctx, g.Conn)
	if err != nil {
		return err
	}
	if helpers {
		var released bool
		err = g.Conn.QueryRow(ctx, `SELECT public.maintenance_release($1,$2,$3)`, f.Kind, f.Owner, f.Token).Scan(&released)
		if err == nil && !released {
			err = ErrBusy
		}
		return err
	}
	if err = requireSchemaOwner(ctx, g.Conn); err != nil {
		return err
	}
	r, err := g.Conn.Exec(ctx, `UPDATE public.platform_change_fence SET kind='',owner='',started_at=NULL WHERE singleton AND kind=$1 AND owner=$2 AND token=$3 AND NOT EXISTS(SELECT FROM public.capacity_intents WHERE status IN('prepared','submitted','ambiguous'))`, f.Kind, f.Owner, f.Token)
	if err == nil && r.RowsAffected() != 1 {
		err = ErrBusy
	}
	return err
}

// Recover requires exact abandoned identity and a receipt recording external
// confirmation that old process/SQL work ended. No timer creates that receipt.
func (g *Guard) Recover(ctx context.Context, f Fence, receiptSHA256 string) error {
	if g.closed || !validIdentity(f.Kind, f.Owner) || f.Token < 1 || !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(receiptSHA256) {
		return errors.New("reviewed maintenance recovery identity and receipt are required")
	}
	helpers, err := helpersAvailable(ctx, g.Conn)
	if err != nil {
		return err
	}
	if helpers {
		var recovered bool
		err = g.Conn.QueryRow(ctx, `SELECT public.maintenance_recover($1,$2,$3,$4)`, f.Kind, f.Owner, f.Token, receiptSHA256).Scan(&recovered)
		if err == nil && !recovered {
			err = ErrBusy
		}
		return err
	}
	if err = requireSchemaOwner(ctx, g.Conn); err != nil {
		return err
	}
	tx, err := g.Conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	r, err := tx.Exec(ctx, `UPDATE public.platform_change_fence SET kind='',owner='',started_at=NULL WHERE singleton AND kind=$1 AND owner=$2 AND token=$3 AND NOT EXISTS(SELECT FROM public.capacity_intents WHERE status IN('prepared','submitted','ambiguous'))`, f.Kind, f.Owner, f.Token)
	if err != nil {
		return err
	}
	if r.RowsAffected() != 1 {
		return ErrBusy
	}
	if _, err = tx.Exec(ctx, `INSERT INTO public.platform_change_recoveries(kind,owner,token,receipt_sha256) VALUES($1,$2,$3,$4)`, f.Kind, f.Owner, f.Token, receiptSHA256); err != nil {
		return fmt.Errorf("record maintenance recovery: %w", err)
	}
	return tx.Commit(ctx)
}

type Operation struct {
	Pool  *pgxpool.Pool
	Fence Fence
}

// BeginOperation keeps the durable owner while returning the short acquisition
// connection to its pool. Business operations can then use their single slot.
func BeginOperation(ctx context.Context, pool *pgxpool.Pool, kind, owner string) (*Operation, error) {
	g, f, err := AcquireMaintenance(ctx, pool, kind, owner)
	if err != nil {
		return nil, err
	}
	g.Close()
	return &Operation{Pool: pool, Fence: f}, nil
}
func (o *Operation) Release(ctx context.Context) error {
	g, err := Lock(ctx, o.Pool)
	if err != nil {
		return err
	}
	defer g.Close()
	return g.ReleaseMaintenance(ctx, o.Fence)
}

type operationContextKey struct{}

func WithOperation(ctx context.Context, o *Operation) context.Context {
	return context.WithValue(ctx, operationContextKey{}, o.Fence)
}
func OperationFromContext(ctx context.Context) (Fence, bool) {
	f, ok := ctx.Value(operationContextKey{}).(Fence)
	return f, ok && validIdentity(f.Kind, f.Owner) && f.Token > 0
}

// Run releases a completed operation only after its callback succeeds. Failure,
// cancellation or a failed release retains the exact durable owner for review.
func Run(ctx context.Context, pool *pgxpool.Pool, kind, command string, fn func(context.Context) error) error {
	owner, err := NewOwner(command)
	if err != nil {
		return err
	}
	op, err := BeginOperation(ctx, pool, kind, owner)
	if err != nil {
		return err
	}
	if err = fn(WithOperation(ctx, op)); err == nil {
		err = op.Release(ctx)
	}
	if err != nil {
		return fmt.Errorf("operation retains maintenance owner %s token %d; inspect before retry: %w", op.Fence.Owner, op.Fence.Token, err)
	}
	return nil
}
