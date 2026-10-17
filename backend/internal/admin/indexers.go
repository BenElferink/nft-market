package admin

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"regexp"
	"time"

	"github.com/benelferink/nft-market/backend/internal/indexer"
	"github.com/jackc/pgx/v5"
)

const (
	queueDiscover = "chain-indexer-discover"
	queuePolicy   = "chain-indexer-policy"
	queueAsset    = "chain-indexer-asset"
	queueMarket   = "market-indexer"
	queueItem     = "market-indexer-item"
)

var resourceID = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,200}$`)

type indexBody struct {
	Chain  chainBody  `json:"chain"`
	Market marketBody `json:"market"`
}

type chainBody struct {
	Height         int64        `json:"height"`
	Slot           int64        `json:"slot"`
	Hash           string       `json:"hash"`
	UpdatedAt      string       `json:"updatedAt"`
	TipSlot        *int64       `json:"tipSlot"`
	LagSlots       *int64       `json:"lagSlots"`
	StabilitySlots int64        `json:"stabilitySlots"`
	History        historyBody  `json:"history"`
	Repair         repairBody   `json:"repair"`
	Shards         []shardBody  `json:"shards"`
	Queues         chainQueues  `json:"queues"`
	Windows        windowTotals `json:"windows"`
	Errors         errTotals    `json:"errors"`
	Catalog        catalogBody  `json:"catalog"`
}

type historyBody struct {
	Height      int64  `json:"height"`
	Slot        int64  `json:"slot"`
	CoveredSlot int64  `json:"coveredSlot"`
	Hash        string `json:"hash"`
}

type repairBody struct {
	State        string `json:"state"`
	Height       int64  `json:"height"`
	Slot         int64  `json:"slot"`
	TargetHeight int64  `json:"targetHeight"`
	TargetSlot   int64  `json:"targetSlot"`
}

type shardBody struct {
	Shard         int     `json:"shard"`
	CurrentPolicy string  `json:"currentPolicy"`
	LeaseUntil    *string `json:"leaseUntil"`
}

type chainQueues struct {
	Discover queueBody `json:"discover"`
	Policy   queueBody `json:"policy"`
	Asset    queueBody `json:"asset"`
}

type queueBody struct {
	Ready      int64 `json:"ready"`
	Leased     int64 `json:"leased"`
	Delayed    int64 `json:"delayed"`
	Unfinished int64 `json:"unfinished"`
}

type windowTotals struct {
	Open          int64 `json:"open"`
	PendingAssets int64 `json:"pendingAssets"`
}

type errTotals struct {
	Retryable int64 `json:"retryable"`
	Parked    int64 `json:"parked"`
}

type catalogBody struct {
	Incomplete int64 `json:"incomplete"`
	GapParked  int64 `json:"gapParked"`
}

type marketBody struct {
	Queues    marketQueues     `json:"queues"`
	Errors    errTotals        `json:"errors"`
	Addresses []addressSummary `json:"addresses"`
}

type marketQueues struct {
	Market queueBody `json:"market"`
	Item   queueBody `json:"item"`
}

type addressSummary struct {
	Address     string `json:"address"`
	CreatedSlot int64  `json:"createdSlot"`
	SpentSlot   int64  `json:"spentSlot"`
	TargetSlot  *int64 `json:"targetSlot"`
	OpenWindows int64  `json:"openWindows"`
	Pending     int64  `json:"pending"`
}

type policiesBody struct {
	Policies   []policyBody `json:"policies"`
	NextCursor *string      `json:"nextCursor"`
}

type policyBody struct {
	Policy         string  `json:"policy"`
	PendingAssets  int64   `json:"pendingAssets"`
	OpenWindows    int64   `json:"openWindows"`
	Progress       float64 `json:"progress"`
	AssetsComplete bool    `json:"assetsComplete"`
	CursorSlot     int64   `json:"cursorSlot"`
	GapParked      bool    `json:"gapParked"`
	SyncStatus     string  `json:"syncStatus"`
	Errors         int64   `json:"errors"`
}

type policyDetail struct {
	Policy  string       `json:"policy"`
	Windows []windowBody `json:"windows"`
	Errors  []errorRow   `json:"errors"`
}

type windowBody struct {
	ID        string  `json:"id"`
	StartSlot int64   `json:"startSlot"`
	EndSlot   int64   `json:"endSlot"`
	Pending   int64   `json:"pending"`
	Completed int64   `json:"completed"`
	Progress  float64 `json:"progress"`
}

type addressDetail struct {
	Address     string       `json:"address"`
	CreatedSlot int64        `json:"createdSlot"`
	SpentSlot   int64        `json:"spentSlot"`
	TipSlot     *int64       `json:"tipSlot"`
	Windows     []windowBody `json:"windows"`
	Errors      []errorRow   `json:"errors"`
}

type errorsBody struct {
	Errors []errorRow `json:"errors"`
}

type errorRow struct {
	Source     string `json:"source"`
	Pipeline   string `json:"pipeline"`
	EntityType string `json:"entityType"`
	Policy     string `json:"policy"`
	Address    string `json:"address"`
	Message    string `json:"message"`
	FailedAt   string `json:"failedAt"`
	Parked     bool   `json:"parked"`
	Retryable  bool   `json:"retryable"`
}

func progress(completed, pending int64) float64 {
	total := completed + pending
	if total <= 0 {
		return 0
	}
	return math.Round((float64(completed)/float64(total))*1e6) / 1e6
}

// lagBehind is how far the cursor sits behind the stable tip. A cursor inside
// the 2160-slot stability window is caught up, so the lag is zero.
func lagBehind(tip, cursor int64) int64 {
	lag := tip - indexer.StabilitySlots - cursor
	if lag < 0 {
		return 0
	}
	return lag
}

func stableTarget(tip int64) int64 {
	target := tip - indexer.StabilitySlots
	if target < 0 {
		return 0
	}
	return target
}

func (s *Server) indexers(w http.ResponseWriter, r *http.Request) {
	body, err := s.indexSnapshot(r.Context())
	if err != nil {
		slog.Error("console indexer summary failed", "error", err)
		respond(w, http.StatusServiceUnavailable, messageBody{Error: "Indexer summary unavailable."})
		return
	}
	respond(w, http.StatusOK, body)
}

func (s *Server) indexSnapshot(ctx context.Context) (indexBody, error) {
	body := indexBody{
		Chain: chainBody{
			UpdatedAt:      time.Unix(0, 0).UTC().Format(time.RFC3339),
			StabilitySlots: indexer.StabilitySlots,
			Shards:         []shardBody{},
		},
		Market: marketBody{Addresses: []addressSummary{}},
	}
	if s.DB == nil || s.DB.Pool == nil {
		return body, errUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := s.readCursors(ctx, &body); err != nil {
		return body, err
	}
	if err := s.readShards(ctx, &body); err != nil {
		return body, err
	}
	counts, err := s.readQueues(ctx)
	if err != nil {
		return body, err
	}
	body.Chain.Queues = chainQueues{Discover: counts[queueDiscover], Policy: counts[queuePolicy], Asset: counts[queueAsset]}
	body.Market.Queues = marketQueues{Market: counts[queueMarket], Item: counts[queueItem]}
	chainErr, marketErr, err := s.readErrorTotals(ctx)
	if err != nil {
		return body, err
	}
	body.Chain.Errors = chainErr
	body.Market.Errors = marketErr
	if err := s.readChainWindows(ctx, &body); err != nil {
		return body, err
	}
	if err := s.readCatalog(ctx, &body); err != nil {
		return body, err
	}
	if err := s.readAddresses(ctx, &body); err != nil {
		return body, err
	}
	if slot, ok := s.tip(ctx); ok {
		body.Chain.TipSlot = &slot
		lag := lagBehind(slot, body.Chain.Slot)
		body.Chain.LagSlots = &lag
		target := stableTarget(slot)
		for i := range body.Market.Addresses {
			value := target
			body.Market.Addresses[i].TargetSlot = &value
		}
	}
	return body, nil
}

func (s *Server) readCursors(ctx context.Context, body *indexBody) error {
	var updated *int64
	err := s.DB.Pool.QueryRow(ctx, `
		SELECT
			COALESCE((SELECT height FROM block_cursors WHERE chain='cardano'), 0),
			COALESCE((SELECT slot FROM block_cursors WHERE chain='cardano'), 0),
			COALESCE((SELECT block_hash FROM block_cursors WHERE chain='cardano'), ''),
			(SELECT updated_at FROM block_cursors WHERE chain='cardano'),
			COALESCE((SELECT height FROM chain_history_cursor WHERE chain='cardano'), 0),
			COALESCE((SELECT slot FROM chain_history_cursor WHERE chain='cardano'), 0),
			COALESCE((SELECT covered_slot FROM chain_history_cursor WHERE chain='cardano'), 0),
			COALESCE((SELECT block_hash FROM chain_history_cursor WHERE chain='cardano'), ''),
			COALESCE((SELECT state FROM chain_metadata_repair WHERE chain='cardano'), ''),
			COALESCE((SELECT height FROM chain_metadata_repair WHERE chain='cardano'), 0),
			COALESCE((SELECT slot FROM chain_metadata_repair WHERE chain='cardano'), 0),
			COALESCE((SELECT target_height FROM chain_metadata_repair WHERE chain='cardano'), 0),
			COALESCE((SELECT target_slot FROM chain_metadata_repair WHERE chain='cardano'), 0)
	`).Scan(
		&body.Chain.Height, &body.Chain.Slot, &body.Chain.Hash, &updated,
		&body.Chain.History.Height, &body.Chain.History.Slot, &body.Chain.History.CoveredSlot, &body.Chain.History.Hash,
		&body.Chain.Repair.State, &body.Chain.Repair.Height, &body.Chain.Repair.Slot, &body.Chain.Repair.TargetHeight, &body.Chain.Repair.TargetSlot,
	)
	if err != nil {
		return err
	}
	millis := int64(0)
	if updated != nil {
		millis = *updated
	}
	body.Chain.UpdatedAt = time.UnixMilli(millis).UTC().Format(time.RFC3339)
	return nil
}

func (s *Server) readShards(ctx context.Context, body *indexBody) error {
	rows, err := s.DB.Pool.Query(ctx, `
		SELECT shard, COALESCE(current_policy, ''), lease_until
		FROM policy_shards WHERE chain='cardano' ORDER BY shard`)
	if err != nil {
		return err
	}
	defer rows.Close()
	body.Chain.Shards = []shardBody{}
	for rows.Next() {
		var shard int
		var policy string
		var lease int64
		if err := rows.Scan(&shard, &policy, &lease); err != nil {
			return err
		}
		body.Chain.Shards = append(body.Chain.Shards, shardBody{Shard: shard, CurrentPolicy: policy, LeaseUntil: leaseTime(lease)})
	}
	return rows.Err()
}

func leaseTime(ms int64) *string {
	if ms <= 0 {
		return nil
	}
	value := time.UnixMilli(ms).UTC().Format(time.RFC3339)
	return &value
}

func (s *Server) readQueues(ctx context.Context) (map[string]queueBody, error) {
	// Predicates match queue.Claim: ready is claimable, leased is held, delayed
	// is waiting, and unfinished is every job that has not finished.
	rows, err := s.DB.Pool.Query(ctx, `
		SELECT queue,
			count(*) FILTER (WHERE run_at <= now() AND (locked_until IS NULL OR locked_until <= now()) AND attempts < max_attempts),
			count(*) FILTER (WHERE locked_until > now()),
			count(*) FILTER (WHERE run_at > now() AND (locked_until IS NULL OR locked_until <= now())),
			count(*)
		FROM indexer_jobs
		WHERE finished_at IS NULL
			AND queue IN ('chain-indexer-discover','chain-indexer-policy','chain-indexer-asset','market-indexer','market-indexer-item')
		GROUP BY queue`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]queueBody{}
	for rows.Next() {
		var name string
		var item queueBody
		if err := rows.Scan(&name, &item.Ready, &item.Leased, &item.Delayed, &item.Unfinished); err != nil {
			return nil, err
		}
		out[name] = item
	}
	return out, rows.Err()
}

func (s *Server) readErrorTotals(ctx context.Context) (errTotals, errTotals, error) {
	var chain, market errTotals
	rows, err := s.DB.Pool.Query(ctx, `
		SELECT CASE
			WHEN queue IN ('chain-indexer-discover','chain-indexer-policy','chain-indexer-asset') THEN 'chain'
			ELSE 'market' END,
			count(*) FILTER (WHERE parked_at IS NULL),
			count(*) FILTER (WHERE parked_at IS NOT NULL)
		FROM queue_failures
		WHERE resolved_at IS NULL
			AND queue IN ('chain-indexer-discover','chain-indexer-policy','chain-indexer-asset','market-indexer','market-indexer-item')
		GROUP BY 1`)
	if err != nil {
		return chain, market, err
	}
	defer rows.Close()
	for rows.Next() {
		var pipeline string
		var retryable, parked int64
		if err := rows.Scan(&pipeline, &retryable, &parked); err != nil {
			return chain, market, err
		}
		addErrors(&chain, &market, pipeline, retryable, parked)
	}
	if err := rows.Err(); err != nil {
		return chain, market, err
	}
	rows.Close()
	syncRows, err := s.DB.Pool.Query(ctx, `
		SELECT pipeline,
			count(*) FILTER (WHERE retryable),
			count(*) FILTER (WHERE NOT retryable)
		FROM index_sync_failures
		WHERE resolved_at IS NULL AND pipeline IN ('chain','market')
		GROUP BY pipeline`)
	if err != nil {
		return chain, market, err
	}
	defer syncRows.Close()
	for syncRows.Next() {
		var pipeline string
		var retryable, parked int64
		if err := syncRows.Scan(&pipeline, &retryable, &parked); err != nil {
			return chain, market, err
		}
		addErrors(&chain, &market, pipeline, retryable, parked)
	}
	return chain, market, syncRows.Err()
}

func addErrors(chain, market *errTotals, pipeline string, retryable, parked int64) {
	target := market
	if pipeline == "chain" {
		target = chain
	}
	target.Retryable += retryable
	target.Parked += parked
}

func (s *Server) readChainWindows(ctx context.Context, body *indexBody) error {
	return s.DB.Pool.QueryRow(ctx, `
		SELECT count(*)::bigint, COALESCE(sum(pending), 0)::bigint
		FROM work_windows WHERE pipeline='chain' AND completed_at IS NULL
	`).Scan(&body.Chain.Windows.Open, &body.Chain.Windows.PendingAssets)
}

func (s *Server) readCatalog(ctx context.Context, body *indexBody) error {
	return s.DB.Pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE assets_complete IS DISTINCT FROM true),
			count(*) FILTER (WHERE catalog_gap_parked IS TRUE)
		FROM collections WHERE chain='cardano'
	`).Scan(&body.Chain.Catalog.Incomplete, &body.Chain.Catalog.GapParked)
}

func (s *Server) readAddresses(ctx context.Context, body *indexBody) error {
	rows, err := s.DB.Pool.Query(ctx, `
		SELECT d.address,
			CASE WHEN d.body->>'createdSlot' ~ '^[0-9]+$' THEN (d.body->>'createdSlot')::bigint ELSE 0 END,
			CASE WHEN d.body->>'spentSlot' ~ '^[0-9]+$' THEN (d.body->>'spentSlot')::bigint ELSE 0 END,
			COALESCE(w.open_windows, 0)::bigint,
			COALESCE(w.pending, 0)::bigint
		FROM discover_addresses d
		LEFT JOIN (
			SELECT entity_key, count(*)::bigint AS open_windows, COALESCE(sum(pending), 0)::bigint AS pending
			FROM work_windows
			WHERE pipeline='market' AND completed_at IS NULL
			GROUP BY entity_key
		) w ON w.entity_key = d.address
		WHERE d.chain='cardano'
		ORDER BY d.address
		LIMIT 200`)
	if err != nil {
		return err
	}
	defer rows.Close()
	body.Market.Addresses = []addressSummary{}
	for rows.Next() {
		var row addressSummary
		if err := rows.Scan(&row.Address, &row.CreatedSlot, &row.SpentSlot, &row.OpenWindows, &row.Pending); err != nil {
			return err
		}
		body.Market.Addresses = append(body.Market.Addresses, row)
	}
	return rows.Err()
}

func (s *Server) policies(w http.ResponseWriter, r *http.Request) {
	cursor := r.URL.Query().Get("cursor")
	if cursor != "" && !resourceID.MatchString(cursor) {
		respond(w, http.StatusBadRequest, messageBody{Error: "Invalid cursor."})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	body, err := s.policyPage(ctx, cursor)
	if err != nil {
		slog.Error("console policy page failed", "error", err)
		respond(w, http.StatusServiceUnavailable, messageBody{Error: "Policy page unavailable."})
		return
	}
	respond(w, http.StatusOK, body)
}

func (s *Server) policyLimit() int {
	if s.PolicyPage > 0 {
		return s.PolicyPage
	}
	return 50
}

func (s *Server) policyPage(ctx context.Context, cursor string) (policiesBody, error) {
	body := policiesBody{Policies: []policyBody{}}
	if s.DB == nil || s.DB.Pool == nil {
		return body, errUnavailable
	}
	limit := s.policyLimit()
	rows, err := s.DB.Pool.Query(ctx, `
		WITH page AS (
			SELECT policy_id,
				COALESCE(assets_complete, false) AS assets_complete,
				COALESCE(catalog_cursor_slot, 0) AS cursor_slot,
				COALESCE(catalog_gap_parked, false) AS gap_parked,
				COALESCE(sync_status, '') AS sync_status
			FROM collections
			WHERE chain='cardano' AND ($1='' OR policy_id > $1)
			ORDER BY policy_id
			LIMIT $2
		),
		windows AS (
			SELECT ww.entity_key,
				count(*)::bigint AS open_windows,
				COALESCE(sum(ww.pending), 0)::bigint AS pending,
				COALESCE(sum((SELECT count(*)::bigint FROM window_completions wc WHERE wc.window_id=ww.id)), 0)::bigint AS completed
			FROM work_windows ww
			WHERE ww.pipeline='chain' AND ww.completed_at IS NULL
				AND ww.entity_key IN (SELECT policy_id FROM page)
			GROUP BY ww.entity_key
		),
		errs AS (
			SELECT policy, count(*)::bigint AS errors FROM (
				SELECT f.payload->>'policy' AS policy
				FROM queue_failures f
				WHERE f.resolved_at IS NULL
					AND f.queue IN ('chain-indexer-discover','chain-indexer-policy','chain-indexer-asset')
					AND f.payload->>'policy' IN (SELECT policy_id FROM page)
				UNION ALL
				SELECT s.policy_id
				FROM index_sync_failures s
				WHERE s.resolved_at IS NULL AND s.pipeline='chain'
					AND s.policy_id IN (SELECT policy_id FROM page)
			) u
			WHERE policy IS NOT NULL AND policy <> ''
			GROUP BY policy
		)
		SELECT p.policy_id, COALESCE(w.pending, 0), COALESCE(w.open_windows, 0),
			COALESCE(w.completed, 0), p.assets_complete, p.cursor_slot, p.gap_parked,
			p.sync_status, COALESCE(e.errors, 0)
		FROM page p
		LEFT JOIN windows w ON w.entity_key=p.policy_id
		LEFT JOIN errs e ON e.policy=p.policy_id
		ORDER BY p.policy_id`, cursor, limit+1)
	if err != nil {
		return body, err
	}
	defer rows.Close()
	for rows.Next() {
		var row policyBody
		var completed int64
		if err := rows.Scan(&row.Policy, &row.PendingAssets, &row.OpenWindows, &completed, &row.AssetsComplete, &row.CursorSlot, &row.GapParked, &row.SyncStatus, &row.Errors); err != nil {
			return body, err
		}
		row.Progress = progress(completed, row.PendingAssets)
		body.Policies = append(body.Policies, row)
	}
	if err := rows.Err(); err != nil {
		return body, err
	}
	if len(body.Policies) > limit {
		body.Policies = body.Policies[:limit]
		next := body.Policies[limit-1].Policy
		body.NextCursor = &next
	}
	return body, nil
}

func (s *Server) policyDetail(w http.ResponseWriter, r *http.Request) {
	policy := r.PathValue("policy")
	if !resourceID.MatchString(policy) {
		respond(w, http.StatusBadRequest, messageBody{Error: "Invalid policy."})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	windows, err := s.readWindows(ctx, "chain", policy)
	if err != nil {
		slog.Error("console policy windows failed", "error", err)
		respond(w, http.StatusServiceUnavailable, messageBody{Error: "Policy detail unavailable."})
		return
	}
	failures, err := s.listErrors(ctx, "chain", "", policy, "", 100)
	if err != nil {
		slog.Error("console policy errors failed", "error", err)
		respond(w, http.StatusServiceUnavailable, messageBody{Error: "Policy detail unavailable."})
		return
	}
	respond(w, http.StatusOK, policyDetail{Policy: policy, Windows: windows, Errors: failures})
}

func (s *Server) addressDetail(w http.ResponseWriter, r *http.Request) {
	address := r.PathValue("address")
	if !resourceID.MatchString(address) {
		respond(w, http.StatusBadRequest, messageBody{Error: "Invalid address."})
		return
	}
	if s.DB == nil || s.DB.Pool == nil {
		respond(w, http.StatusServiceUnavailable, messageBody{Error: "Address detail unavailable."})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	var created, spent int64
	err := s.DB.Pool.QueryRow(ctx, `
		SELECT CASE WHEN body->>'createdSlot' ~ '^[0-9]+$' THEN (body->>'createdSlot')::bigint ELSE 0 END,
			CASE WHEN body->>'spentSlot' ~ '^[0-9]+$' THEN (body->>'spentSlot')::bigint ELSE 0 END
		FROM discover_addresses WHERE chain='cardano' AND address=$1`, address).Scan(&created, &spent)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			respond(w, http.StatusNotFound, messageBody{Error: "Address not found."})
			return
		}
		slog.Error("console market address failed", "error", err)
		respond(w, http.StatusServiceUnavailable, messageBody{Error: "Address detail unavailable."})
		return
	}
	windows, err := s.readWindows(ctx, "market", address)
	if err != nil {
		slog.Error("console market windows failed", "error", err)
		respond(w, http.StatusServiceUnavailable, messageBody{Error: "Address detail unavailable."})
		return
	}
	failures, err := s.listErrors(ctx, "market", "", "", address, 100)
	if err != nil {
		slog.Error("console market errors failed", "error", err)
		respond(w, http.StatusServiceUnavailable, messageBody{Error: "Address detail unavailable."})
		return
	}
	detail := addressDetail{Address: address, CreatedSlot: created, SpentSlot: spent, Windows: windows, Errors: failures}
	if slot, ok := s.tip(ctx); ok {
		detail.TipSlot = &slot
	}
	respond(w, http.StatusOK, detail)
}

func (s *Server) readWindows(ctx context.Context, pipeline, key string) ([]windowBody, error) {
	out := []windowBody{}
	if s.DB == nil || s.DB.Pool == nil {
		return nil, errUnavailable
	}
	rows, err := s.DB.Pool.Query(ctx, `
		SELECT ww.id, ww.start_slot, ww.end_slot, ww.pending::bigint,
			(SELECT count(*)::bigint FROM window_completions c WHERE c.window_id=ww.id)
		FROM work_windows ww
		WHERE ww.pipeline=$1 AND ww.entity_key=$2 AND ww.completed_at IS NULL
		ORDER BY ww.start_slot, ww.id
		LIMIT 100`, pipeline, key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var row windowBody
		if err := rows.Scan(&row.ID, &row.StartSlot, &row.EndSlot, &row.Pending, &row.Completed); err != nil {
			return nil, err
		}
		row.Progress = progress(row.Completed, row.Pending)
		out = append(out, row)
	}
	return out, rows.Err()
}

func (s *Server) errorList(w http.ResponseWriter, r *http.Request) {
	pipeline := r.URL.Query().Get("pipeline")
	state := r.URL.Query().Get("state")
	if pipeline != "" && pipeline != "chain" && pipeline != "market" {
		respond(w, http.StatusBadRequest, messageBody{Error: "Invalid pipeline."})
		return
	}
	if state != "" && state != "parked" && state != "retryable" {
		respond(w, http.StatusBadRequest, messageBody{Error: "Invalid state."})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	rows, err := s.listErrors(ctx, pipeline, state, "", "", 200)
	if err != nil {
		slog.Error("console error list failed", "error", err)
		respond(w, http.StatusServiceUnavailable, messageBody{Error: "Error list unavailable."})
		return
	}
	respond(w, http.StatusOK, errorsBody{Errors: rows})
}

func (s *Server) listErrors(ctx context.Context, pipeline, state, policy, address string, limit int) ([]errorRow, error) {
	out := []errorRow{}
	if s.DB == nil || s.DB.Pool == nil {
		return nil, errUnavailable
	}
	queues, pipes := queuesFor(pipeline)
	rows, err := s.DB.Pool.Query(ctx, `
		SELECT source, pipeline, entity_type, policy, address, message, failed_at, parked, retryable
		FROM (
			SELECT 'queue'::text AS source,
				CASE WHEN f.queue IN ('chain-indexer-discover','chain-indexer-policy','chain-indexer-asset') THEN 'chain' ELSE 'market' END AS pipeline,
				COALESCE(f.payload->>'kind', '') AS entity_type,
				COALESCE(f.payload->>'policy', '') AS policy,
				COALESCE(f.payload->>'address', '') AS address,
				left(COALESCE(j.last_error, ''), 500) AS message,
				f.failed_at,
				f.parked_at IS NOT NULL AS parked,
				f.parked_at IS NULL AS retryable
			FROM queue_failures f
			JOIN indexer_jobs j ON j.id=f.job_id
			WHERE f.resolved_at IS NULL
				AND f.queue = ANY($1::text[])
				AND ($3='' OR f.payload->>'policy'=$3)
				AND ($4='' OR f.payload->>'address'=$4)
				AND ($5='' OR ($5='parked' AND f.parked_at IS NOT NULL) OR ($5='retryable' AND f.parked_at IS NULL))
			UNION ALL
			SELECT 'sync', s.pipeline, s.entity_type,
				COALESCE(s.policy_id, ''), COALESCE(s.venue_address, ''),
				left(s.reason, 500), to_timestamp(s.last_failed_at / 1000.0),
				NOT s.retryable, s.retryable
			FROM index_sync_failures s
			WHERE s.resolved_at IS NULL
				AND s.pipeline = ANY($2::text[])
				AND ($3='' OR s.policy_id=$3)
				AND ($4='' OR s.venue_address=$4)
				AND ($5='' OR ($5='parked' AND NOT s.retryable) OR ($5='retryable' AND s.retryable))
		) u
		ORDER BY failed_at DESC
		LIMIT $6`, queues, pipes, policy, address, state, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var row errorRow
		var failed time.Time
		if err := rows.Scan(&row.Source, &row.Pipeline, &row.EntityType, &row.Policy, &row.Address, &row.Message, &failed, &row.Parked, &row.Retryable); err != nil {
			return nil, err
		}
		row.FailedAt = failed.UTC().Format(time.RFC3339)
		out = append(out, row)
	}
	return out, rows.Err()
}

func queuesFor(pipeline string) ([]string, []string) {
	chain := []string{queueDiscover, queuePolicy, queueAsset}
	market := []string{queueMarket, queueItem}
	switch pipeline {
	case "chain":
		return chain, []string{"chain"}
	case "market":
		return market, []string{"market"}
	default:
		return append(append([]string{}, chain...), market...), []string{"chain", "market"}
	}
}
