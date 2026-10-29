package admin

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type runtimeTransport func(*http.Request) (*http.Response, error)

func (f runtimeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func runtimeResponse(v any) *http.Response {
	raw, _ := json.Marshal(v)
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(string(raw)))}
}

func TestRuntimeOwnerIsolationAndExplicitCollection(t *testing.T) {
	s := testServer(t)
	s.Settings.RuntimePlatform = "cloud-run"
	for _, key := range []string{"CONSOLE_CLOUD_PROJECT", "CONSOLE_CLOUD_REGION"} {
		t.Setenv(key, "")
	}
	if w := request(s, "GET", "/api/v1/runtime?refresh=platform", "", "", ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if !s.runtimeCache.at.IsZero() {
		t.Fatal("unauthenticated request collected a source")
	}
	cookie := loginFixture(t, s)
	if w := request(s, "GET", "/api/v1/runtime", "", cookie, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"readOnly":true`) {
		t.Fatal(w.Code, w.Body.String())
	}
	if !s.runtimeCache.at.IsZero() {
		t.Fatal("ordinary SQL observation invoked cloud collection")
	}
	if w := request(s, "GET", "/api/v1/runtime?refresh=wrong", "", cookie, ""); w.Code != 400 {
		t.Fatal(w.Code)
	}
	for _, origin := range []string{"https://api.aggro.pro", "https://evil.invalid"} {
		if w := request(s, "GET", "/api/v1/runtime?refresh=platform", "", cookie, origin); w.Code != 403 {
			t.Fatal(w.Code)
		}
	}
	r := httptest.NewRequest("GET", "https://direct-origin.invalid/api/v1/runtime", nil)
	r.AddCookie(&http.Cookie{Name: s.cookieName(), Value: cookie})
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("direct origin accepted", w.Code)
	}
	w = request(s, "GET", "/api/v1/runtime?refresh=platform", "", cookie, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "not configured") || !strings.Contains(w.Body.String(), `"sampledAt":null`) {
		t.Fatal(w.Code, w.Body.String())
	}
	if s.runtimeCache.at.IsZero() {
		t.Fatal("explicit request was ignored")
	}
	at := s.runtimeCache.at
	request(s, "GET", "/api/v1/runtime?refresh=platform", "", cookie, "")
	if !s.runtimeCache.at.Equal(at) {
		t.Fatal("owner requests bypassed the one-minute collection bound")
	}
	if w := request(s, "POST", "/api/v1/runtime", "", cookie, s.Settings.Origin); w.Code == 200 {
		t.Fatal("runtime diagnostic mutation route exists")
	}
}

func TestRuntimeLegacyEvidenceCannotDescribeCloudRunHealth(t *testing.T) {
	at := time.Now().Add(-24 * time.Hour)
	o := Observation{Source: "kubernetes", Status: "ok", SampledAt: at, LastSuccessAt: &at, Data: json.RawMessage(`{"ready":true}`)}
	for _, section := range []string{"kubernetes", "infrastructure", "backups", "exporter"} {
		got := legacyRuntimeObservation(o, section, "cloud-run")
		if got.Status != "historical" || !got.SampledAt.Equal(at) || !strings.Contains(got.Reason, "historical") {
			t.Fatal(section, got)
		}
	}
	if got := legacyRuntimeObservation(o, "pipeline", "cloud-run"); got.Status != "ok" {
		t.Fatal("SQL pipeline reclassified", got)
	}
	if !runtimeStale(time.Now().Add(-46*time.Second), 45*time.Second) || runtimeStale(time.Now(), 45*time.Second) || !runtimeStale(time.Now().Add(2*time.Minute), 45*time.Second) {
		t.Fatal("freshness/future clock classification")
	}
}

func TestRuntimeCloudIdentityAndBounds(t *testing.T) {
	t.Setenv("CONSOLE_CLOUD_PROJECT", "fixture-project")
	t.Setenv("CONSOLE_CLOUD_REGION", "us-central1")
	t.Setenv("CONSOLE_CLOUD_RUN_SERVICES", "api,console")
	t.Setenv("CLOUD_SQL_INSTANCE_CONNECTION_NAME", "fixture-project:us-central1:primary")
	t.Setenv("CONSOLE_CLOUD_RUN_WORKER_POOL", "worker")
	if _, err := loadCloudDiagnosticsSettings(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ key, value string }{{"CONSOLE_CLOUD_PROJECT", "https://private.invalid"}, {"CONSOLE_CLOUD_REGION", "../regions"}, {"CONSOLE_CLOUD_RUN_SERVICES", "a,b,c,d,e"}, {"CONSOLE_CLOUD_RUN_SERVICES", "api,api"}, {"CONSOLE_CLOUD_RUN_SERVICES", "api?secret=SECRET"}, {"CLOUD_SQL_INSTANCE_CONNECTION_NAME", "other-project:us-central1:primary"}} {
		t.Run(tc.key+tc.value, func(t *testing.T) {
			t.Setenv(tc.key, tc.value)
			if _, err := loadCloudDiagnosticsSettings(); err == nil || strings.Contains(err.Error(), "SECRET") {
				t.Fatal("invalid native identity admitted or leaked", err)
			}
		})
	}
	for _, status := range []int{403, 429, 500} {
		client := &http.Client{Transport: runtimeTransport(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("SECRET provider body"))}, nil
		})}
		var out any
		if err := cloudJSON(context.Background(), client, "https://run.googleapis.com/v2/fixed", &out); err == nil || strings.Contains(err.Error(), "SECRET") {
			t.Fatal(err)
		}
	}
	client := &http.Client{Transport: runtimeTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(strings.Repeat("x", (2<<20)+1)))}, nil
	})}
	var out any
	if err := cloudJSON(context.Background(), client, "https://run.googleapis.com/v2/fixed", &out); err == nil {
		t.Fatal("unbounded response accepted")
	}
}

func TestRuntimeNativeProjectionKeepsUnknownAndOmitsCredentials(t *testing.T) {
	c := cloudDiagnosticsSettings{Project: "fixture-project", Region: "us-central1", Instance: "primary", Services: []string{"api"}}
	var calls atomic.Int32
	client := &http.Client{Transport: runtimeTransport(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.Method != "GET" {
			t.Error("native mutation", r.Method)
		}
		switch {
		case r.URL.Host == "run.googleapis.com":
			return runtimeResponse(map[string]any{"name": "projects/fixture-project/locations/us-central1/services/api", "generation": "2", "observedGeneration": "2", "reconciling": false, "terminalCondition": map[string]any{"state": "CONDITION_SUCCEEDED"}, "latestReadyRevision": "projects/fixture-project/locations/us-central1/services/api/revisions/api-00002-abc", "template": map[string]any{"containers": []any{map[string]any{"env": []any{map[string]any{"name": "TOKEN", "value": "SECRET"}}}}}}), nil
		case strings.HasSuffix(r.URL.Path, "/backupRuns"):
			if r.URL.Query().Get("maxResults") != "5" {
				t.Error("unbounded backups")
			}
			return runtimeResponse(map[string]any{"items": []any{map[string]any{"status": "FAILED", "error": map[string]any{"message": "SECRET"}}}}), nil
		case strings.HasSuffix(r.URL.Path, "/getLatestRecoveryTime"):
			return runtimeResponse(map[string]any{}), nil
		case r.URL.Host == "sqladmin.googleapis.com":
			return runtimeResponse(map[string]any{"name": "primary", "project": c.Project, "region": c.Region, "state": "RUNNABLE", "databaseVersion": "POSTGRES_16", "settings": map[string]any{"tier": "db-custom-1-3840", "edition": "ENTERPRISE", "dataDiskSizeGb": "100", "backupConfiguration": map[string]any{"enabled": true, "pointInTimeRecoveryEnabled": true, "transactionLogRetentionDays": 7}}, "ipAddresses": []any{"SECRET"}, "serverCaCert": map[string]any{"cert": "SECRET"}}), nil
		default:
			if r.URL.Host != "monitoring.googleapis.com" || r.URL.Query().Get("pageSize") != "100" {
				t.Error("unexpected native endpoint", r.URL.Host)
			}
			return runtimeResponse(map[string]any{"timeSeries": []any{}}), nil
		}
	})}
	sources := collectCloudDiagnostics(context.Background(), client, c)
	raw, _ := json.Marshal(sources)
	if strings.Contains(string(raw), "SECRET") || strings.Contains(string(raw), "serverCaCert") || calls.Load() > 8 {
		t.Fatal("native projection exposed data or exceeded bound", string(raw), calls.Load())
	}
	if sources["cloudRun"].Status != "ok" || sources["cloudSQL"].Status != "ok" || sources["cloudBackups"].Status != "partial" || sources["cloudMetrics"].Status != "unavailable" || sources["cloudRecovery"].Status != "partial" {
		t.Fatal(string(raw))
	}
	if !strings.Contains(string(raw), `"usedBytes":null`) || !strings.Contains(string(raw), `"restoreVerified":null`) {
		t.Fatal("unknown native evidence became zero/restore proof", string(raw))
	}
}

func TestRuntimeNativeRecoveryMissingLatestTransitionsPreserveClocks(t *testing.T) {
	const earliest = "2026-10-24T16:28:58.446000001Z"
	latest := "2026-10-27T05:50:04.498851698Z"
	c := cloudDiagnosticsSettings{Project: "fixture-project", Region: "us-central1", Instance: "primary"}
	s := &Server{Settings: Settings{RuntimePlatform: "cloud-run"}}
	var observations []RuntimeSource
	for _, tc := range []struct {
		name, status string
		latest       *string
	}{{"missing latest", "partial", nil}, {"returned latest", "ok", &latest}, {"missing again", "partial", nil}} {
		t.Run(tc.name, func(t *testing.T) {
			var recoveryReads atomic.Int32
			client := &http.Client{Transport: runtimeTransport(func(r *http.Request) (*http.Response, error) {
				if r.Method != http.MethodGet {
					t.Error("native mutation", r.Method)
				}
				if strings.HasSuffix(r.URL.Path, "/getLatestRecoveryTime") {
					recoveryReads.Add(1)
					return runtimeResponse(map[string]any{"earliestRecoveryTime": earliest, "latestRecoveryTime": tc.latest}), nil
				}
				return runtimeResponse(map[string]any{}), nil
			})}
			before := time.Now().UTC()
			sources := collectCloudDiagnostics(context.Background(), client, c)
			after := time.Now().UTC()
			source := sources["cloudRecovery"]
			if recoveryReads.Load() != 1 || source.Status != tc.status || source.SampledAt == nil ||
				source.SampledAt.Before(before) || source.SampledAt.After(after) || source.CheckedAt.Before(before) || source.CheckedAt.After(after) {
				t.Fatalf("missing recovery observation or rebased source clock: %+v, reads=%d", source, recoveryReads.Load())
			}
			wantData, err := json.Marshal(map[string]any{"earliestRecoveryAt": earliest, "latestRecoveryAt": tc.latest, "restoreVerified": nil})
			if err != nil || string(source.Data) != string(wantData) {
				t.Fatalf("native endpoints lost nanoseconds, null or unknown restore: %s, %v", source.Data, err)
			}
			observations = append(observations, source)
			s.runtimeCache.mu.Lock()
			s.runtimeCache.sources = sources
			s.runtimeCache.mu.Unlock()
			w := httptest.NewRecorder()
			s.runtime(w, httptest.NewRequest(http.MethodGet, "/api/v1/runtime", nil))
			var response RuntimeDiagnostics
			if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &response) != nil || !response.ReadOnly {
				t.Fatalf("cached runtime observation unreadable: %d %s", w.Code, w.Body.String())
			}
			cached := response.Sources["cloudRecovery"]
			if cached.SampledAt == nil || !cached.SampledAt.Equal(*source.SampledAt) || !cached.CheckedAt.Equal(source.CheckedAt) ||
				cached.Status != tc.status || string(cached.Data) != string(wantData) {
				t.Fatalf("cache rebased or carried forward recovery evidence: %+v", cached)
			}
		})
	}
	if len(observations) != 3 {
		t.Fatal("not all recovery observations were captured")
	}
	if !strings.Contains(string(observations[0].Data), `"latestRecoveryAt":null`) ||
		!strings.Contains(string(observations[1].Data), latest) || !strings.Contains(string(observations[2].Data), `"latestRecoveryAt":null`) {
		t.Fatal("a subsequent collection changed an earlier observation")
	}
}

func TestRuntimeNativeGenerationAndMetricFreshness(t *testing.T) {
	for _, tc := range []struct {
		name, generation, observed, state string
		reconciling                       *bool
	}{
		{"older successful generation", "3", "2", "reconciling", boolPointer(false)},
		{"reconciling generation", "3", "3", "reconciling", boolPointer(true)},
		{"absent reconciliation", "3", "3", "unknown", nil},
		{"unknown generation", "", "", "unknown", boolPointer(false)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{Transport: runtimeTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Host == "run.googleapis.com" {
					return runtimeResponse(map[string]any{"name": "projects/fixture-project/locations/us-central1/services/api", "generation": tc.generation, "observedGeneration": tc.observed, "reconciling": tc.reconciling, "terminalCondition": map[string]any{"state": "CONDITION_SUCCEEDED"}}), nil
				}
				return runtimeResponse(map[string]any{}), nil
			})}
			s := collectCloudDiagnostics(context.Background(), client, cloudDiagnosticsSettings{Project: "fixture-project", Region: "us-central1", Services: []string{"api"}})["cloudRun"]
			if s.Status != "partial" || !strings.Contains(string(s.Data), `"state":"`+tc.state+`"`) {
				t.Fatal("incomplete generation became ready", string(s.Data), s.Status)
			}
		})
	}
	for _, tc := range []struct {
		name, project, value, status string
		at                           time.Time
	}{
		{"observed zero", "fixture-project", "0", "ok", time.Now()},
		{"stale", "fixture-project", "2", "unavailable", time.Now().Add(-6 * time.Minute)},
		{"wrong target", "other-project", "2", "unavailable", time.Now()},
		{"invalid value", "fixture-project", "-1", "unavailable", time.Now()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{Transport: runtimeTransport(func(r *http.Request) (*http.Response, error) {
				return runtimeResponse(map[string]any{"timeSeries": []any{map[string]any{"metric": map[string]any{"type": "run.googleapis.com/container/instance_count", "labels": map[string]any{"state": "idle"}}, "resource": map[string]any{"type": "cloud_run_revision", "labels": map[string]any{"project_id": tc.project, "location": "us-central1", "service_name": "api", "revision_name": "api-00002-abc"}}, "points": []any{map[string]any{"interval": map[string]any{"endTime": tc.at.UTC().Format(time.RFC3339Nano)}, "value": map[string]any{"int64Value": tc.value}}}}}}), nil
			})}
			s := collectCloudMetrics(context.Background(), client, cloudDiagnosticsSettings{Project: "fixture-project", Region: "us-central1", Services: []string{"api"}})
			if s.Status != tc.status || (tc.status == "ok" && (!strings.Contains(string(s.Data), `"value":0`) || s.SampledAt == nil || !s.SampledAt.Equal(tc.at))) {
				t.Fatal("metric unknown/zero semantics drift", s.Status, string(s.Data))
			}
		})
	}
}

func boolPointer(value bool) *bool { return &value }

func TestRuntimeNativeBackupUnknownStatesStayPartial(t *testing.T) {
	for _, tc := range []struct{ status, want, item string }{
		{"", "partial", "unknown"},
		{"NEW_PROVIDER_STATE", "partial", "unknown"},
		{"FAILED", "partial", "FAILED"},
		{"DELETION_FAILED", "partial", "DELETION_FAILED"},
		{"SUCCESSFUL", "ok", "SUCCESSFUL"},
	} {
		t.Run(tc.status, func(t *testing.T) {
			client := &http.Client{Transport: runtimeTransport(func(r *http.Request) (*http.Response, error) {
				if r.Method != http.MethodGet {
					t.Error("native backup mutation")
				}
				if strings.HasSuffix(r.URL.Path, "/backupRuns") {
					item := map[string]any{"error": map[string]any{"message": "PRIVATE_BACKUP_ERROR"}}
					if tc.status != "" {
						item["status"] = tc.status
					}
					return runtimeResponse(map[string]any{"items": []any{item}}), nil
				}
				return runtimeResponse(map[string]any{}), nil
			})}
			s := collectCloudDiagnostics(context.Background(), client, cloudDiagnosticsSettings{Project: "fixture-project", Region: "us-central1", Instance: "primary"})["cloudBackups"]
			if s.Status != tc.want || !strings.Contains(string(s.Data), `"state":"`+tc.item+`"`) || !strings.Contains(string(s.Data), `"restoreVerified":null`) || strings.Contains(string(s.Data), "PRIVATE_") {
				t.Fatal("backup unknown/failure/provenance semantics drift", s.Status, string(s.Data))
			}
		})
	}
}
