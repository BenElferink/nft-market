package store

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type DB struct{ Pool *pgxpool.Pool }
type Querier interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
}
type Document = map[string]any

func Open(ctx context.Context, c config.Config) (*DB, error) {
	if c.DatabaseURL == "" {
		return nil, errors.New("DATABASE_URL is required by the backend")
	}
	u, e := url.Parse(c.DatabaseURL)
	if e != nil {
		return nil, errors.New("invalid database URL")
	}
	pc, e := pgxpool.ParseConfig(c.DatabaseURL)
	if e != nil {
		return nil, errors.New("invalid database configuration")
	}
	for key := range u.Query() {
		if strings.HasPrefix(strings.ToLower(key), "ssl") || key == "host" || key == "hostaddr" || key == "options" {
			return nil, errors.New("database URL may not override TLS identity or session policy")
		}
	}
	if !config.Loopback(pc.ConnConfig.Host) {
		if c.DatabaseCA == "" || c.DatabaseServerName == "" {
			return nil, errors.New("database CA file and DNS identity are required")
		}
		ca, e := os.ReadFile(c.DatabaseCA)
		if e != nil {
			return nil, e
		}
		roots := x509.NewCertPool()
		if !roots.AppendCertsFromPEM(ca) {
			return nil, errors.New("invalid database CA")
		}
		pc.ConnConfig.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, ServerName: c.DatabaseServerName}
		pc.ConnConfig.Fallbacks = nil
	}
	pc.MaxConns, e = c.DatabasePoolLimit()
	if e != nil {
		return nil, e
	}
	pc.MaxConnLifetime = 30 * time.Minute
	pc.ConnConfig.ConnectTimeout = 10 * time.Second
	pool, e := pgxpool.NewWithConfig(ctx, pc)
	if e != nil {
		return nil, e
	}
	if e = pool.Ping(ctx); e != nil {
		pool.Close()
		return nil, e
	}
	return &DB{pool}, nil
}
func (db *DB) Close() { db.Pool.Close() }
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
		if e = rows.Scan(&d); e != nil {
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

const migrationLock = 1095191378

func (db *DB) Migrate(ctx context.Context) ([]string, error) {
	conn, e := db.Pool.Acquire(ctx)
	if e != nil {
		return nil, e
	}
	defer conn.Release()
	deadline := time.NewTimer(10 * time.Minute)
	defer deadline.Stop()
	for {
		var locked bool
		if e = conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", migrationLock).Scan(&locked); e != nil {
			return nil, e
		}
		if locked {
			break
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-deadline.C:
			return nil, errors.New("schema release lock timeout")
		case <-time.After(200 * time.Millisecond):
		}
	}
	defer conn.Exec(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", migrationLock)
	// A Go baseline must not silently adopt the old TypeScript migration IDs.
	var existing bool
	if e = conn.QueryRow(ctx, "SELECT to_regclass('public.schema_migrations') IS NOT NULL").Scan(&existing); e != nil {
		return nil, e
	}
	if existing {
		var checksums bool
		e = conn.QueryRow(ctx, "SELECT EXISTS(SELECT FROM information_schema.columns WHERE table_schema='public' AND table_name='schema_migrations' AND column_name='checksum')").Scan(&checksums)
		if e != nil {
			return nil, e
		}
		if !checksums {
			return nil, errors.New("legacy database: use an explicit reviewed migration; the Go baseline requires a fresh database")
		}
	}
	if _, e = conn.Exec(ctx, "CREATE TABLE IF NOT EXISTS schema_migrations(id text PRIMARY KEY,checksum text NOT NULL,applied_at timestamptz NOT NULL DEFAULT now())"); e != nil {
		return nil, e
	}
	entries, e := migrations.Files.ReadDir(".")
	if e != nil {
		return nil, e
	}
	applied := []string{}
	for _, f := range entries {
		if f.IsDir() || !strings.HasSuffix(f.Name(), ".sql") {
			continue
		}
		data, e := migrations.Files.ReadFile(f.Name())
		if e != nil {
			return nil, e
		}
		sum := sha256.Sum256(data)
		checksum := hex.EncodeToString(sum[:])
		id := strings.TrimSuffix(f.Name(), ".sql")
		var previous string
		e = conn.QueryRow(ctx, "SELECT checksum FROM schema_migrations WHERE id=$1", id).Scan(&previous)
		if e == nil {
			if previous != checksum {
				return nil, fmt.Errorf("applied migration %s has changed", id)
			}
			continue
		}
		if !errors.Is(e, pgx.ErrNoRows) {
			return nil, e
		}
		tx, e := conn.Begin(ctx)
		if e != nil {
			return nil, e
		}
		if _, e = tx.Exec(ctx, string(data)); e == nil {
			_, e = tx.Exec(ctx, "INSERT INTO schema_migrations(id,checksum) VALUES($1,$2)", id, checksum)
		}
		if e != nil {
			tx.Rollback(ctx)
			return nil, e
		}
		if e = tx.Commit(ctx); e != nil {
			return nil, e
		}
		applied = append(applied, id)
	}
	entries, e = migrations.Files.ReadDir("concurrent")
	if e != nil {
		return nil, e
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	re := regexp.MustCompile(`(?is)^\s*CREATE\s+INDEX\s+CONCURRENTLY\s+IF\s+NOT\s+EXISTS\s+([a-z][a-z0-9_]*)\b`)
	for _, f := range entries {
		if !strings.HasSuffix(f.Name(), ".sql") {
			continue
		}
		data, e := migrations.Files.ReadFile(path.Join("concurrent", f.Name()))
		if e != nil {
			return nil, e
		}
		m := re.FindStringSubmatch(string(data))
		if m == nil {
			return nil, fmt.Errorf("invalid concurrent index migration %s", f.Name())
		}
		var invalid bool
		e = conn.QueryRow(ctx, "SELECT EXISTS(SELECT FROM pg_index JOIN pg_class ON pg_class.oid=indexrelid JOIN pg_namespace ON pg_namespace.oid=pg_class.relnamespace WHERE nspname='public' AND relname=$1 AND NOT indisvalid)", m[1]).Scan(&invalid)
		if e != nil {
			return nil, e
		}
		if invalid {
			if _, e = conn.Exec(ctx, "DROP INDEX CONCURRENTLY "+pgx.Identifier{m[1]}.Sanitize()); e != nil {
				return nil, e
			}
		}
		if _, e = conn.Exec(ctx, string(data)); e != nil {
			return nil, e
		}
	}
	return applied, nil
}
