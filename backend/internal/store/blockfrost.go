package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// ReserveBlockfrost charges before I/O and never refunds failed requests. The
// conflict-row lock serializes callers across all workloads and replicas.
func (db *DB) ReserveBlockfrost(ctx context.Context, network string) (bool, error) {
	allowed := false
	err := db.WithTx(ctx, func(tx pgx.Tx) error {
		// Bootstrap is harmless under conflict; all accounting below happens
		// after the row lock, using the database clock at reservation time.
		if _, err := tx.Exec(ctx, `INSERT INTO blockfrost_budget(network,day,day_calls,minute,minute_calls)
            VALUES($1,(clock_timestamp() AT TIME ZONE 'UTC')::date,0,date_trunc('minute',clock_timestamp()),0)
            ON CONFLICT DO NOTHING`, network); err != nil {
			return err
		}
		var locked string
		if err := tx.QueryRow(ctx, `SELECT network FROM blockfrost_budget WHERE network=$1 FOR UPDATE`, network).Scan(&locked); err != nil {
			return err
		}
		var reserved string
		err := tx.QueryRow(ctx, `
WITH clock AS MATERIALIZED (SELECT clock_timestamp() AS at)
UPDATE blockfrost_budget b SET
 day=(clock.at AT TIME ZONE 'UTC')::date,
 day_calls=CASE WHEN b.day=(clock.at AT TIME ZONE 'UTC')::date THEN b.day_calls+1 ELSE 1 END,
 minute=date_trunc('minute',clock.at),
 minute_calls=CASE WHEN b.minute=date_trunc('minute',clock.at) THEN b.minute_calls+1 ELSE 1 END
FROM clock
WHERE b.network=$1
 AND (b.day<>(clock.at AT TIME ZONE 'UTC')::date OR b.day_calls<1000)
 AND (b.minute<>date_trunc('minute',clock.at) OR b.minute_calls<10)
RETURNING network`, network).Scan(&reserved)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		allowed = err == nil
		return err
	})
	return allowed && err == nil, err
}
