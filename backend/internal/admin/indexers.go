package admin

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/benelferink/nft-market/backend/internal/indexer"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

func readOnly(ctx context.Context, db *store.DB, fn func(pgx.Tx) error) error {
	tx, err := db.Pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SET LOCAL statement_timeout='3000ms';SET LOCAL jit=off`); err != nil {
		return err
	}
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func collectPipeline(ctx context.Context, db *store.DB) (map[string]any, string, string, error) {
	data := map[string]any{}
	var topologySummary map[string]map[string]*float64
	err := readOnly(ctx, db, func(tx pgx.Tx) error {
		views := []struct{ key, view string }{{"cursors", "cursors"}, {"history", "history_cursors"}, {"repair", "repair"}, {"catalog", "catalog_summary"}, {"queues", "queue_summary"}, {"shards", "shards"}, {"windows", "window_summary"}, {"failures", "failure_summary"}}
		for _, v := range views {
			rows, err := tx.Query(ctx, `SELECT row_to_json(v) FROM console_observe.`+v.view+` v LIMIT 101`)
			if err != nil {
				return err
			}
			items := []any{}
			for rows.Next() {
				var b []byte
				if err = rows.Scan(&b); err != nil {
					rows.Close()
					return err
				}
				var item any
				if err = json.Unmarshal(b, &item); err != nil {
					rows.Close()
					return err
				}
				items = append(items, item)
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return err
			}
			if len(items) > 100 {
				return errors.New("pipeline summary cardinality exceeds bound")
			}
			data[v.key] = items
		}
		var summaryErr error
		topologySummary, summaryErr = readPipelineSummary(ctx, tx)
		return summaryErr
	})
	if err != nil {
		return nil, "unavailable", "Database pipeline observation failed", err
	}
	defer func() { data["topology"] = buildPipelineTopology(data, topologySummary) }()
	derivePipelineProgress(data, nil)
	data["tipSlot"] = nil
	data["tipObservedAt"] = nil
	data["tipUnavailableAt"] = time.Now().UTC().Format(time.RFC3339Nano)
	data["tipStatus"] = "unavailable"
	data["tipReason"] = "Live tip is unavailable: the read-only collector does not open provider sessions."
	metrics, metricsErr := db.ProviderAdmissionMetrics(ctx)
	if metricsErr != nil {
		data["providerAdmissionStatus"] = "unavailable"
		data["providerAdmissionReason"] = "Shared provider admission metrics are unavailable."
	} else {
		data["providerAdmission"] = metrics
		data["providerAdmissionStatus"] = "ok"
	}
	data["providerRecovery"] = collectProviderRecovery(ctx, db)
	return data, "partial", "Database observed; live tip requires a fresh admitted worker observation", nil
}

// Acceptance and coverage are distinct: only covered_slot establishes the
// history prefix; a later accepted cursor cannot make that prefix complete.
func derivePipelineProgress(data map[string]any, tip *int64) {
	data["stabilitySlots"] = indexer.StabilitySlots
	for _, key := range []string{"stableTargetSlot", "chainSlot", "historyAcceptedSlot", "historyCoveredSlot", "chainLagSlots", "historyLagSlots"} {
		data[key] = nil
	}
	cursor := func(key, column string) *int64 {
		rows, _ := data[key].([]any)
		for _, item := range rows {
			row, _ := item.(map[string]any)
			if row["chain"] != "cardano" {
				continue
			}
			number, ok := row[column].(float64)
			if !ok || number < 0 {
				return nil
			}
			n := int64(number)
			return &n
		}
		return nil
	}
	chain := cursor("cursors", "slot")
	accepted := cursor("history", "slot")
	covered := cursor("history", "covered_slot")
	if chain != nil {
		data["chainSlot"] = *chain
	}
	if accepted != nil {
		data["historyAcceptedSlot"] = *accepted
	}
	if covered != nil {
		data["historyCoveredSlot"] = *covered
	}
	if tip == nil {
		return
	}
	stable := max(int64(0), *tip-indexer.StabilitySlots)
	data["stableTargetSlot"] = stable
	if chain != nil {
		data["chainLagSlots"] = max(int64(0), stable-*chain)
	}
	if covered != nil {
		data["historyLagSlots"] = max(int64(0), stable-*covered)
	}
}
