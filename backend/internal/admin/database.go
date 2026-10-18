package admin

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

func collectDatabase(ctx context.Context, db *store.DB) (map[string]any, error) {
	out := map[string]any{}
	err := readOnly(ctx, db, func(tx pgx.Tx) error {
		var raw []byte
		if err := tx.QueryRow(ctx, `SELECT row_to_json(v) FROM console_observe.database_summary v`).Scan(&raw); err != nil {
			return err
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT row_to_json(v) FROM console_observe.database_tables v ORDER BY key LIMIT 101`)
		if err != nil {
			return err
		}
		defer rows.Close()
		tables := []any{}
		for rows.Next() {
			if err = rows.Scan(&raw); err != nil {
				return err
			}
			var item any
			if err = json.Unmarshal(raw, &item); err != nil {
				return err
			}
			tables = append(tables, item)
		}
		if len(tables) > 100 {
			return errors.New("database table cardinality exceeds bound")
		}
		out["tables"] = tables
		return rows.Err()
	})
	return out, err
}
