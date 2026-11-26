package store

import (
	"context"
	"encoding/json"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"sync"
)

type DB struct {
	Pool *pgxpool.Pool
	// LeasePool is an optional single-connection pool reserved for source-lease
	// renewal and release and for Ogmios session admission (#334), so they never
	// wait for a free Pool connection while pipeline transactions hold all of
	// them. Nil means use Pool.
	LeasePool *pgxpool.Pool
	closeOnce sync.Once
}
type Querier interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}
type Document = map[string]any

func (db *DB) WithTx(ctx context.Context, fn func(pgx.Tx) error) error {
	tx, e := db.Pool.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	if e = fn(tx); e != nil {
		return e
	}
	return tx.Commit(ctx)
}
func (db *DB) Documents(ctx context.Context, sql string, args ...any) ([]Document, error) {
	return Documents(ctx, db.Pool, sql, args...)
}
func Documents(ctx context.Context, q Querier, sql string, args ...any) ([]Document, error) {
	rows, e := q.Query(ctx, sql, args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []Document{}
	for rows.Next() {
		var d Document
		if e = rows.Scan(ScanDocument(&d)); e != nil {
			return nil, e
		}
		out = append(out, d)
	}
	return out, rows.Err()
}
func (db *DB) Document(ctx context.Context, sql string, args ...any) (Document, error) {
	rows, e := db.Documents(ctx, sql, args...)
	if e != nil {
		return nil, e
	}
	if len(rows) == 0 {
		return nil, nil
	}
	return rows[0], nil
}
func JSON(v any) []byte {
	b, e := json.Marshal(v)
	if e != nil {
		panic(e)
	}
	return b
}
func String(d Document, k string) string { s, _ := d[k].(string); return s }
func Number(d Document, k string) int64 {
	switch n := d[k].(type) {
	case float64:
		return int64(n)
	case int64:
		return n
	case json.Number:
		i, _ := n.Int64()
		return i
	}
	return 0
}
