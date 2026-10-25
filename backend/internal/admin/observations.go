package admin

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

var ErrInvalidObservationRequest = errors.New("invalid observation request")
var sectionIntervals = map[string]int{"pipeline": 15, "kubernetes": 30, "database": 60, "databaseActivity": 15, "exporter": 60, "backups": 60}

func sectionName(section string) string {
	switch section {
	case "indexers":
		return "pipeline"
	case "infrastructure":
		return "kubernetes"
	}
	return section
}
func ReadObservation(ctx context.Context, db *store.DB, section string) (Observation, error) {
	section = sectionName(section)
	interval, ok := sectionIntervals[section]
	if !ok {
		return Observation{}, ErrInvalidObservationRequest
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	o := Observation{Source: section, Status: "unavailable", IntervalSeconds: interval, Reason: "No collector sample is available", Data: json.RawMessage(`null`)}
	err := db.Pool.QueryRow(ctx, `SELECT source,status,sampled_at,last_success_at,interval_seconds,reason,data FROM console_observe.snapshots WHERE section=$1`, section).Scan(&o.Source, &o.Status, &o.SampledAt, &o.LastSuccessAt, &o.IntervalSeconds, &o.Reason, &o.Data)
	if errors.Is(err, pgx.ErrNoRows) {
		return o, nil
	}
	if err != nil {
		return Observation{}, err
	}
	if time.Since(o.SampledAt) > time.Duration(max(interval*3, 120))*time.Second || o.SampledAt.After(time.Now().Add(time.Minute)) {
		o.Status = "stale"
		o.Reason = "Collector sample is older than the freshness threshold"
	}
	return o, nil
}
func ReadHistory(ctx context.Context, db *store.DB, span, entity string) (HistoryResponse, error) {
	if entity == "" {
		entity = "pipeline"
	}
	entity = sectionName(entity)
	if _, ok := sectionIntervals[entity]; !ok {
		return HistoryResponse{}, ErrInvalidObservationRequest
	}
	minutes := 0
	switch span {
	case "1h":
		minutes = 60
	case "6h":
		minutes = 360
	case "24h":
		minutes = 1440
	case "7d":
		minutes = 10080
	default:
		return HistoryResponse{}, ErrInvalidObservationRequest
	}
	step := (minutes + 720) / 720
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	// The indexed section/time predicate bounds source rows to seven days. Each
	// bucket selects its latest real sample, retaining gaps instead of fabricating zeros.
	rows, err := db.Pool.Query(ctx, `SELECT DISTINCT ON (floor(extract(epoch FROM sampled_at)/($3::integer*60))) sampled_at,data FROM console_observe.history WHERE section=$1 AND sampled_at>=now()-($2::integer*interval '1 minute') AND sampled_at<=now()+interval '1 minute' ORDER BY floor(extract(epoch FROM sampled_at)/($3::integer*60)),sampled_at DESC LIMIT 720`, entity, minutes, step)
	if err != nil {
		return HistoryResponse{}, err
	}
	defer rows.Close()
	out := HistoryResponse{Range: span, Entity: entity, Points: []HistoryPoint{}}
	for rows.Next() {
		p := HistoryPoint{Section: entity}
		if err = rows.Scan(&p.SampledAt, &p.Data); err != nil {
			return out, err
		}
		out.Points = append(out.Points, p)
	}
	return out, rows.Err()
}
func ReadDetail(ctx context.Context, db *store.DB, kind, cursor, entity string, limit int) (DetailPage, error) {
	if kind == "sessions" || kind == "locks" {
		return readDatabaseSampleDetail(ctx, db, kind, cursor, entity, limit)
	}
	if kind == "workloads" {
		return readWorkloadDetail(ctx, db, cursor, entity, limit)
	}
	views := map[string]string{"failures": "failures", "windows": "windows", "policies": "policies", "venues": "venues", "resync": "resync", "tables": "database_tables", "indexes": "database_indexes"}
	view, ok := views[kind]
	if !ok || limit < 1 || limit > 100 || len(cursor) > 2048 || len(entity) > 512 {
		return DetailPage{}, ErrInvalidObservationRequest
	}
	after := ""
	if cursor != "" {
		b, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil || len(b) > 1024 {
			return DetailPage{}, ErrInvalidObservationRequest
		}
		after = string(b)
		if strings.ContainsRune(after, 0) {
			return DetailPage{}, ErrInvalidObservationRequest
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	// Views and filter columns are selected only from constants. Data stays bound.
	predicate := ""
	if entity != "" {
		switch kind {
		case "tables", "indexes":
			predicate = " AND key=$3"
		case "policies":
			predicate = " AND policy_id=$3"
		case "venues":
			predicate = " AND address=$3"
		case "resync":
			predicate = " AND policy_id=$3"
		case "failures":
			predicate = " AND (entity_key=$3 OR policy_id=$3 OR venue_address=$3 OR key=$3 OR queue=$3)"
		case "windows":
			predicate = " AND entity_key=$3"
		default:
			return DetailPage{}, ErrInvalidObservationRequest
		}
	}
	args := []any{after, limit + 1}
	if entity != "" {
		args = append(args, entity)
	}
	query := fmt.Sprintf(`SELECT row_to_json(v) FROM console_observe.%s v WHERE key>$1%s ORDER BY key LIMIT $2`, view, predicate)
	tx, err := db.Pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return DetailPage{}, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SET LOCAL statement_timeout='3000ms'`); err != nil {
		return DetailPage{}, err
	}
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return DetailPage{}, err
	}
	defer rows.Close()
	out := DetailPage{Items: []map[string]any{}}
	for rows.Next() {
		var raw []byte
		if err = rows.Scan(&raw); err != nil {
			return out, err
		}
		var item map[string]any
		if err = json.Unmarshal(raw, &item); err != nil {
			return out, err
		}
		out.Items = append(out.Items, item)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	if len(out.Items) > limit {
		out.Items = out.Items[:limit]
		last, _ := out.Items[limit-1]["key"].(string)
		next := base64.RawURLEncoding.EncodeToString([]byte(last))
		out.NextCursor = &next
	}
	rows.Close()
	if err = tx.Commit(ctx); err != nil {
		return DetailPage{}, err
	}
	return out, nil
}
func saveObservation(ctx context.Context, db *store.DB, section, source, status, reason string, data any) error {
	return saveObservationTo(ctx, db.Pool, section, source, status, reason, data)
}
func saveObservationTo(ctx context.Context, sql store.Querier, section, source, status, reason string, data any) error {
	raw := []byte(`null`)
	var err error
	if data != nil {
		raw, err = json.Marshal(data)
		if err != nil {
			return err
		}
	}
	if len(raw) > 2<<20 {
		return errors.New("observation payload exceeds bound")
	}
	_, err = sql.Exec(ctx, `WITH sample AS MATERIALIZED(SELECT clock_timestamp() AS at) INSERT INTO console_observe.snapshots(section,source,status,sampled_at,last_success_at,interval_seconds,reason,data) SELECT $1,$2,$3,at,CASE WHEN $7 THEN at END,$4,$5,$6 FROM sample ON CONFLICT(section) DO UPDATE SET source=EXCLUDED.source,status=CASE WHEN EXCLUDED.status='unavailable' AND snapshots.last_success_at IS NOT NULL THEN 'partial' ELSE EXCLUDED.status END,sampled_at=CASE WHEN $7 THEN EXCLUDED.sampled_at ELSE snapshots.sampled_at END,last_success_at=CASE WHEN $7 THEN EXCLUDED.sampled_at ELSE snapshots.last_success_at END,interval_seconds=EXCLUDED.interval_seconds,reason=EXCLUDED.reason,data=CASE WHEN $7 THEN EXCLUDED.data ELSE snapshots.data END`, section, source, status, sectionIntervals[section], reason, raw, data != nil)
	return err
}

func readWorkloadDetail(ctx context.Context, db *store.DB, cursor, entity string, limit int) (DetailPage, error) {
	if limit < 1 || limit > 100 || len(cursor) > 2048 || len(entity) > 512 {
		return DetailPage{}, ErrInvalidObservationRequest
	}
	after := ""
	if cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil || len(raw) > 1024 {
			return DetailPage{}, ErrInvalidObservationRequest
		}
		after = string(raw)
		if strings.ContainsRune(after, 0) {
			return DetailPage{}, ErrInvalidObservationRequest
		}
	}
	observation, err := ReadObservation(ctx, db, "kubernetes")
	if err != nil {
		return DetailPage{}, err
	}
	var data KubernetesData
	if err = json.Unmarshal(observation.Data, &data); err != nil {
		return DetailPage{}, err
	}
	sort.Slice(data.Workloads, func(i, j int) bool {
		a, b := data.Workloads[i], data.Workloads[j]
		return a.Namespace+"/"+a.Kind+"/"+a.Name < b.Namespace+"/"+b.Kind+"/"+b.Name
	})
	out := DetailPage{Items: []map[string]any{}}
	for _, workload := range data.Workloads {
		key := workload.Namespace + "/" + workload.Kind + "/" + workload.Name
		if key <= after || (entity != "" && entity != key && entity != workload.Name) {
			continue
		}
		raw, _ := json.Marshal(workload)
		item := map[string]any{}
		if err = json.Unmarshal(raw, &item); err != nil {
			return out, err
		}
		pods := []Pod{}
		for _, pod := range data.Pods {
			if pod.Namespace == workload.Namespace && pod.OwnerKind == workload.Kind && pod.OwnerName == workload.Name {
				pods = append(pods, pod)
			}
		}
		item["key"] = key
		item["pods"] = pods
		item["observationStatus"] = observation.Status
		item["sampledAt"] = observation.SampledAt
		item["lastSuccessAt"] = observation.LastSuccessAt
		out.Items = append(out.Items, item)
		if len(out.Items) > limit {
			out.Items = out.Items[:limit]
			last := out.Items[limit-1]["key"].(string)
			next := base64.RawURLEncoding.EncodeToString([]byte(last))
			out.NextCursor = &next
			break
		}
	}
	return out, nil
}

// HistoryCoverage reports observed storage coverage, never an assumed seven days.
type HistoryCoverage struct {
	Status           string     `json:"status"`
	OldestAt         *time.Time `json:"oldestAt"`
	NewestAt         *time.Time `json:"newestAt"`
	Points           int        `json:"points"`
	RetentionSeconds int        `json:"retentionSeconds"`
	CadenceSeconds   int        `json:"cadenceSeconds"`
}

func coverageFor(all map[string]HistoryCoverage, key string) HistoryCoverage {
	if v, ok := all[key]; ok {
		return v
	}
	return HistoryCoverage{Status: "unavailable", RetentionSeconds: 604800, CadenceSeconds: 60}
}
func ReadHistoryCoverage(ctx context.Context, db *store.DB) (map[string]HistoryCoverage, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	rows, err := db.Pool.Query(ctx, `SELECT section,min(sampled_at),max(sampled_at),count(*) FROM console_observe.history WHERE sampled_at>=now()-interval '7 days' AND sampled_at<=now()+interval '1 minute' GROUP BY section`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]HistoryCoverage{}
	for key := range sectionIntervals {
		out[key] = HistoryCoverage{Status: "available", RetentionSeconds: 604800, CadenceSeconds: 60}
	}
	for rows.Next() {
		var key string
		v := HistoryCoverage{Status: "available", RetentionSeconds: 604800, CadenceSeconds: 60}
		if err = rows.Scan(&key, &v.OldestAt, &v.NewestAt, &v.Points); err != nil {
			return nil, err
		}
		out[key] = v
	}
	return out, rows.Err()
}
