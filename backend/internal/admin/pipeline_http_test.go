package admin

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"strings"
	"testing"
)

func TestPipelineHTTPBoundsErrorsAndAuthentication(t *testing.T) {
	s := testServer(t)
	cookie := loginFixture(t, s)
	calls := 0
	s.PipelineChildren = func(_ context.Context, parent, cursor, state string, limit int) (PipelinePage, error) {
		calls++
		if parent != "stage:catalog" || state != "ready" || limit != 50 {
			t.Fatal(parent, state, limit)
		}
		return PipelinePage{Items: []PipelineNode{}, NextCursor: nil}, nil
	}
	if w := request(s, "GET", "/api/v1/pipeline/children?parent=stage:catalog&state=ready", "", cookie, ""); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, suffix := range []string{"", "?parent=x&limit=101", "?parent=x&limit=-1", "?parent=x&limit=garbage", "?parent=" + strings.Repeat("x", 2049), "?parent=x&state=" + strings.Repeat("x", 41), "?parent=x&cursor=" + strings.Repeat("x", 2049)} {
		if w := request(s, "GET", "/api/v1/pipeline/children"+suffix, "", cookie, ""); w.Code != 400 {
			t.Fatal(suffix, w.Code)
		}
	}
	if calls != 1 {
		t.Fatal("invalid request reached query", calls)
	}
	for _, test := range []struct {
		err    error
		status int
	}{{ErrInvalidObservationRequest, 400}, {pgx.ErrNoRows, 404}, {errors.New("password=SECRET provider URL query"), 503}} {
		s.PipelineNode = func(context.Context, string) (PipelineNode, error) { return PipelineNode{}, test.err }
		w := request(s, "GET", "/api/v1/pipeline/node?id=stage:history", "", cookie, "")
		if w.Code != test.status || strings.Contains(w.Body.String(), "SECRET") {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}
func TestDatabaseStorageHTTPOnlyExposesDatabaseVolumes(t *testing.T) {
	s := testServer(t)
	cookie := loginFixture(t, s)
	s.Observe = func(_ context.Context, section string) (Observation, error) {
		if section != "infrastructure" {
			t.Fatal(section)
		}
		return Observation{Source: "kubernetes", Status: "partial", Reason: "Metric gap", Data: json.RawMessage(`{"pvcs":[{"name":"aggro-pg-1","namespace":"postgres","capacityBytes":123},{"name":"other","namespace":"cardano","capacityBytes":456}],"pods":[{"name":"DO_NOT_EXPOSE"}],"nodes":[{"address":"DO_NOT_EXPOSE"}]}`)}, nil
	}
	w := request(s, "GET", "/api/v1/database/storage", "", cookie, "")
	if w.Code != 200 || strings.Contains(w.Body.String(), "DO_NOT_EXPOSE") || strings.Contains(w.Body.String(), "cardano") || !strings.Contains(w.Body.String(), "aggro-pg-1") || !strings.Contains(w.Body.String(), "partial") {
		t.Fatal(w.Code, w.Body.String())
	}
}
func TestHistoryDiagnosticsCardinalityAndPayloadAllowlist(t *testing.T) {
	data := map[string]any{"topology": map[string]any{"stages": []any{map[string]any{"id": "stage:catalog", "metrics": map[string]any{"ready": float64(0), "leased": nil, "rawPayload": "SECRET"}}, map[string]any{"id": "stage:invented", "metrics": map[string]any{"ready": float64(4)}}}}}
	result := historyAggregate("pipeline", data)
	raw, _ := json.Marshal(result)
	if strings.Contains(string(raw), "SECRET") || strings.Contains(string(raw), "invented") || !strings.Contains(string(raw), `"ready":0`) {
		t.Fatal(string(raw))
	}
	relations := []any{}
	for i := 0; i < 25; i++ {
		relations = append(relations, map[string]any{"key": "public.table", "name": "table", "kind": "table", "bytes": float64(i), "query": "SECRET"})
	}
	result = historyAggregate("database", map[string]any{"storage": map[string]any{"topRelations": relations}, "statsResetAt": "2026-10-19T01:00:00Z", "tuplesReturned": float64(12), "tuplesFetched": float64(4), "durability": map[string]any{"wal": map[string]any{"bytes": float64(123), "statsResetAt": "wal-reset"}, "archiver": map[string]any{"failedCount": float64(0), "statsResetAt": "archive-reset"}}})
	raw, _ = json.Marshal(result)
	if result["tuplesReturned"] != float64(12) || result["tuplesFetched"] != float64(4) || result["walBytes"] != float64(123) || result["walStatsResetAt"] != "wal-reset" || result["archiveFailedCount"] != float64(0) || result["archiverStatsResetAt"] != "archive-reset" || len(result["relations"].([]any)) != 20 || strings.Contains(string(raw), "SECRET") || !strings.Contains(string(raw), "statsResetAt") {
		t.Fatal(string(raw))
	}
}

func TestDatabaseSampleDetailPagingAndSafeFields(t *testing.T) {
	data := map[string]any{"sessions": []any{map[string]any{"key": "2:start", "pid": float64(2), "backendStart": "start", "query": "SECRET"}, map[string]any{"key": "1:start", "pid": float64(1), "backendStart": "start", "clientAddress": "SECRET"}}, "truncated": true}
	first, err := databaseSampleDetail(data, "sessions", "", "", 1)
	if err != nil || len(first.Items) != 1 || first.NextCursor == nil || !first.Truncated {
		t.Fatal(first, err)
	}
	second, err := databaseSampleDetail(data, "sessions", *first.NextCursor, "", 1)
	if err != nil || len(second.Items) != 1 || second.Items[0]["key"] == first.Items[0]["key"] || second.NextCursor != nil {
		t.Fatal(second, err)
	}
	raw, _ := json.Marshal([]DetailPage{first, second})
	if strings.Contains(string(raw), "SECRET") {
		t.Fatal(string(raw))
	}
	if _, err := databaseSampleDetail(data, "sessions", "!!", "", 1); err != ErrInvalidObservationRequest {
		t.Fatal(err)
	}
	if _, err := databaseSampleDetail(data, "query", "", "", 1); err != ErrInvalidObservationRequest {
		t.Fatal(err)
	}
	exact, err := databaseSampleDetail(data, "sessions", "", "2:start", 100)
	if err != nil || len(exact.Items) != 1 || exact.Items[0]["pid"] != float64(2) {
		t.Fatal(exact, err)
	}
}
