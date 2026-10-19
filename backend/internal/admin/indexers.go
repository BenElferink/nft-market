package admin

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/indexer"
	"github.com/benelferink/nft-market/backend/internal/provider"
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
	data["tipStatus"] = "unavailable"
	data["tipReason"] = "Ogmios is not configured"
	endpoint := os.Getenv("OGMIOS_URL")
	if endpoint == "" {
		return data, "partial", "Database observed; live tip is unavailable", nil
	}
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "ws" && u.Scheme != "wss" && u.Scheme != "http" && u.Scheme != "https") || strings.ContainsAny(endpoint, "\r\n") {
		return data, "partial", "Database observed; Ogmios configuration is invalid", nil
	}
	// The provider is configured solely for queryNetwork/tip. No Kupo,
	// Blockfrost or application credentials are read by the collector.
	tipCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	client := provider.New(config.Config{OgmiosURL: endpoint, OgmiosKey: os.Getenv("OGMIOS_API_KEY")})
	slot, err := client.Tip(tipCtx)
	if err != nil {
		data["tipReason"] = "Ogmios tip query failed"
		return data, "partial", "Database observed; live tip query failed", nil
	}
	if slot <= 0 {
		return nil, "unavailable", "Invalid Ogmios tip", errors.New("invalid tip")
	}
	derivePipelineProgress(data, &slot)
	data["tipSlot"] = slot
	data["tipStatus"] = "ok"
	data["tipReason"] = ""
	return data, "ok", "", nil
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
