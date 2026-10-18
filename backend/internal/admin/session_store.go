package admin

import (
	"context"
	"errors"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
	"time"
)

type SessionStore interface {
	Reserve(context.Context, string, time.Time) (bool, error)
	Create(context.Context, string, string, time.Time) error
	Find(context.Context, string, string, time.Time) (time.Time, bool, error)
	Delete(context.Context, string) error
}
type SQLSessions struct{ DB *store.DB }

func (s SQLSessions) Reserve(ctx context.Context, key string, now time.Time) (bool, error) {
	admitted := false
	err := s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		// A short transaction serializes admission and bounded bucket creation across replicas.
		if _, e := tx.Exec(ctx, `LOCK TABLE console_auth.attempts IN EXCLUSIVE MODE`); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, `DELETE FROM console_auth.attempts WHERE window_start <= $1`, now.Add(-15*time.Minute)); e != nil {
			return e
		}
		var count int
		if e := tx.QueryRow(ctx, `SELECT count(*) FROM console_auth.attempts`).Scan(&count); e != nil {
			return e
		}
		var attempts int
		e := tx.QueryRow(ctx, `INSERT INTO console_auth.attempts(client_hash,window_start,attempts)
    SELECT $1,$2,1 WHERE $3 < 10000 OR EXISTS(SELECT 1 FROM console_auth.attempts WHERE client_hash=$1)
    ON CONFLICT(client_hash) DO UPDATE SET attempts=console_auth.attempts.attempts+1 WHERE console_auth.attempts.attempts<8
    RETURNING attempts`, key, now, count).Scan(&attempts)
		if errors.Is(e, pgx.ErrNoRows) {
			return nil
		}
		if e != nil {
			return e
		}
		admitted = true
		return nil
	})
	return admitted, err
}
func (s SQLSessions) Create(ctx context.Context, token, version string, expiry time.Time) error {
	return s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if _, e := tx.Exec(ctx, `LOCK TABLE console_auth.sessions IN EXCLUSIVE MODE`); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, `DELETE FROM console_auth.sessions WHERE expires_at<=now() OR credential_version<>$1`, version); e != nil {
			return e
		}
		// At most 32 unexpired owner sessions; avoid unbounded authentication metadata.
		if _, e := tx.Exec(ctx, `DELETE FROM console_auth.sessions WHERE token_hash IN (SELECT token_hash FROM console_auth.sessions ORDER BY expires_at DESC OFFSET 31)`); e != nil {
			return e
		}
		_, e := tx.Exec(ctx, `INSERT INTO console_auth.sessions(token_hash,credential_version,expires_at)VALUES($1,$2,$3)`, token, version, expiry)
		return e
	})
}
func (s SQLSessions) Find(ctx context.Context, token, version string, now time.Time) (time.Time, bool, error) {
	var expiry time.Time
	e := s.DB.Pool.QueryRow(ctx, `SELECT expires_at FROM console_auth.sessions WHERE token_hash=$1 AND credential_version=$2 AND expires_at>$3`, token, version, now).Scan(&expiry)
	if errors.Is(e, pgx.ErrNoRows) {
		return expiry, false, nil
	}
	return expiry, e == nil, e
}
func (s SQLSessions) Delete(ctx context.Context, token string) error {
	_, e := s.DB.Pool.Exec(ctx, `DELETE FROM console_auth.sessions WHERE token_hash=$1`, token)
	return e
}
