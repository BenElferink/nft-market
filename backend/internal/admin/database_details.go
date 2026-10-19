package admin

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/store"
)

// Session and lock detail pages come only from the bounded collector sample.
// They cannot trigger privileged observations or expose unprojected fields.
func readDatabaseSampleDetail(ctx context.Context, db *store.DB, kind, cursor, entity string, limit int) (DetailPage, error) {
	if limit < 1 || limit > 100 || len(cursor) > 2048 || len(entity) > 512 {
		return DetailPage{}, ErrInvalidObservationRequest
	}
	o, err := ReadObservation(ctx, db, "databaseActivity")
	if err != nil {
		return DetailPage{}, err
	}
	var data map[string]any
	if string(o.Data) != "null" {
		if err = json.Unmarshal(o.Data, &data); err != nil {
			return DetailPage{}, err
		}
	}
	out, err := databaseSampleDetail(data, kind, cursor, entity, limit)
	out.SampledAt = observedTime(o)
	out.Status = o.Status
	return out, err
}
func databaseSampleDetail(data map[string]any, kind, cursor, entity string, limit int) (DetailPage, error) {
	if limit < 1 || limit > 100 || len(cursor) > 2048 || len(entity) > 512 {
		return DetailPage{}, ErrInvalidObservationRequest
	}
	fields := map[string][]string{"sessions": {"key", "pid", "backendStart", "role", "backendType", "state", "waitEventType", "waitEvent", "transactionAgeSeconds", "queryAgeSeconds", "stateAgeSeconds"}, "locks": {"pid", "backendStart", "lockType", "mode", "granted", "relationKey", "waitStartedAt"}}
	allowed, ok := fields[kind]
	if !ok {
		return DetailPage{}, ErrInvalidObservationRequest
	}
	after := ""
	if cursor != "" {
		b, e := base64.RawURLEncoding.DecodeString(cursor)
		if e != nil || len(b) > 512 || strings.ContainsRune(string(b), 0) {
			return DetailPage{}, ErrInvalidObservationRequest
		}
		after = string(b)
	}
	out := DetailPage{Items: []map[string]any{}}
	source, _ := data[kind].([]any)
	if len(source) > 100 {
		return out, ErrInvalidObservationRequest
	}
	out.Truncated, _ = data["truncated"].(bool)
	items := []map[string]any{}
	for _, item := range source {
		row, _ := item.(map[string]any)
		safe := map[string]any{}
		for _, field := range allowed {
			if value, exists := row[field]; exists {
				safe[field] = value
			}
		}
		key, _ := safe["key"].(string)
		if key == "" {
			raw, _ := json.Marshal(safe)
			hash := sha256.Sum256(raw)
			key = hex.EncodeToString(hash[:])
			safe["key"] = key
		}
		if len(key) > 512 {
			return out, ErrInvalidObservationRequest
		}
		if key <= after || (entity != "" && key != entity) {
			continue
		}
		items = append(items, safe)
	}
	sort.Slice(items, func(i, j int) bool { return items[i]["key"].(string) < items[j]["key"].(string) })
	if len(items) > limit {
		next := base64.RawURLEncoding.EncodeToString([]byte(items[limit-1]["key"].(string)))
		out.NextCursor = &next
		items = items[:limit]
	}
	out.Items = items
	return out, nil
}
