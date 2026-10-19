package admin

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

// collectDatabaseActivity is scheduled by the collector independently of the
// slower database/storage sample; browser requests never probe pg_stat_activity.
func collectDatabaseActivity(ctx context.Context, db *store.DB) (map[string]any, error) {
	return readDatabaseDiagnostics(ctx, db, true)
}

func readDatabaseDiagnostics(ctx context.Context, db *store.DB, activity bool) (map[string]any, error) {
	query := `SELECT console_observe.database_diagnostics()`
	if activity {
		query = `SELECT console_observe.database_activity()`
	}
	var out map[string]any
	err := readOnly(ctx, db, func(tx pgx.Tx) error {
		var raw []byte
		if err := tx.QueryRow(ctx, query).Scan(&raw); err != nil {
			return err
		}
		if len(raw) == 0 || len(raw) > 2<<20 {
			return errors.New("database diagnostic payload exceeds bound")
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			return err
		}
		return validateDatabaseDiagnostics(out, activity)
	})
	return out, err
}

func validateDatabaseDiagnostics(out map[string]any, activity bool) error {
	if out == nil {
		return errors.New("database diagnostic payload is unavailable")
	}
	bounded := func(value any, limit int) error {
		rows, ok := value.([]any)
		if !ok || len(rows) > limit {
			return errors.New("database diagnostic cardinality exceeds bound")
		}
		return nil
	}
	if activity {
		for _, key := range []string{"sessions", "locks", "blockingEdges"} {
			if err := bounded(out[key], 100); err != nil {
				return err
			}
		}
		return nil
	}
	for section, keys := range map[string][]string{"storage": {"tables", "indexes", "topRelations"}, "maintenance": {"tables", "vacuumProgress", "analyzeProgress"}, "durability": {"replication", "replicationSlots"}} {
		data, ok := out[section].(map[string]any)
		if !ok {
			return errors.New("database diagnostic section is unavailable")
		}
		for _, key := range keys {
			limit := 100
			if key == "topRelations" {
				limit = 20
			}
			if err := bounded(data[key], limit); err != nil {
				return err
			}
		}
	}
	return bounded(out["tables"], 100)
}
