package admin

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// collectDatabase reads a fixed privileged projection. Before the operator binds
// its owner, basic safe views remain observable with an explicit capability gap.
func collectDatabase(ctx context.Context, db *store.DB) (map[string]any, error) {
	out, err := readDatabaseDiagnostics(ctx, db, false)
	if err == nil {
		return out, nil
	}
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || (pg.Code != "42501" && pg.Code != "42883") {
		return nil, err
	}
	// A failed statement aborts its transaction; fallback starts a separate one.
	out = map[string]any{}
	err = readOnly(ctx, db, func(tx pgx.Tx) error {
		var raw []byte
		if e := tx.QueryRow(ctx, `SELECT row_to_json(v) FROM console_observe.database_summary v`).Scan(&raw); e != nil {
			return e
		}
		if e := json.Unmarshal(raw, &out); e != nil {
			return e
		}
		rows, e := tx.Query(ctx, `SELECT row_to_json(v) FROM console_observe.database_tables v ORDER BY key LIMIT 101`)
		if e != nil {
			return e
		}
		defer rows.Close()
		tables := []any{}
		for rows.Next() {
			if e = rows.Scan(&raw); e != nil {
				return e
			}
			var item any
			if e = json.Unmarshal(raw, &item); e != nil {
				return e
			}
			tables = append(tables, item)
		}
		if e = rows.Err(); e != nil {
			return e
		}
		truncated := len(tables) > 100
		if truncated {
			tables = tables[:100]
		}
		out["tables"] = tables
		out["storage"] = map[string]any{"status": "unsupported", "tables": tables, "indexes": []any{}, "topRelations": []any{}, "coverage": map[string]any{"tablesTotal": nil, "tablesReturned": len(tables), "indexesTotal": nil, "indexesReturned": 0, "truncated": truncated}}
		out["maintenance"] = map[string]any{"status": "unsupported", "tables": tables, "vacuumProgress": []any{}, "analyzeProgress": []any{}, "databaseXidAge": nil, "autovacuumFreezeMaxAge": nil, "truncated": truncated}
		out["durability"] = map[string]any{"status": "unsupported", "wal": nil, "archiver": nil, "replication": []any{}, "replicationSlots": []any{}, "truncated": false}
		out["capabilities"] = map[string]any{"status": "unsupported", "activity": "unavailable", "trackIoTiming": nil, "trackWalIoTiming": nil, "ioTimingReason": "Privileged database diagnostics are not configured", "walTimingReason": "Privileged database diagnostics are not configured", "statementStatistics": "unsupported"}
		return nil
	})
	return out, err
}
