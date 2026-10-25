package admin

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestRuntimeCloudFailureCausesAreBoundedAndSanitized(t *testing.T) {
	billing := `{"error":{"message":"SECRET provider message","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"BILLING_DISABLED","domain":"googleapis.com","metadata":{"consumer":"SECRET account","service":"SECRET service"}}]}}`
	for _, tc := range []struct {
		name       string
		status     int
		body, want string
	}{
		{"explicit billing", 403, billing, "Billing is disabled for this native source"},
		{"unknown forbidden", 403, `{"error":{"message":"SECRET BILLING_DISABLED"}}`, "Native source access was denied; its cause is unavailable"},
		{"different reason", 403, strings.ReplaceAll(billing, "BILLING_DISABLED", "IAM_PERMISSION_DENIED"), "Native source access was denied; its cause is unavailable"},
		{"wrong error domain", 403, strings.ReplaceAll(billing, `"domain":"googleapis.com"`, `"domain":"SECRET.invalid"`), "Native source access was denied; its cause is unavailable"},
		{"wrong detail type", 403, strings.ReplaceAll(billing, "google.rpc.ErrorInfo", "SECRET.ErrorInfo"), "Native source access was denied; its cause is unavailable"},
		{"malformed error", 403, "SECRET malformed", "Native source access was denied; its cause is unavailable"},
		{"null error", 403, "null", "Native source access was denied; its cause is unavailable"},
		{"oversized error", 403, billing + strings.Repeat(" ", 2<<20), "Native platform response exceeds the read bound"},
		{"exact resource absent", 404, "SECRET not-found body", "The configured native resource was not found"},
		{"server failure is not billing proof", 500, billing, "Native platform source returned an unavailable response"},
		{"rate limit remains unavailable", 429, billing, "Native platform source returned an unavailable response"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: runtimeTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Method != http.MethodGet || r.URL.Host != "run.googleapis.com" || r.URL.Path != "/v2/fixed" {
					t.Fatal("unexpected request target or method")
				}
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})}
			output := struct {
				Value string `json:"value"`
			}{Value: "unchanged"}
			err := cloudJSON(context.Background(), client, "https://run.googleapis.com/v2/fixed", &output)
			if err == nil || err.Error() != tc.want || strings.Contains(err.Error(), "SECRET") {
				t.Fatalf("unsafe or incorrect cause: %v", err)
			}
			if calls != 1 || output.Value != "unchanged" {
				t.Fatal("failure retried or changed success output")
			}
		})
	}
}

func TestRuntimeCloudFailureProjectionDoesNotExposeNativeErrorDetails(t *testing.T) {
	client := &http.Client{Transport: runtimeTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusForbidden, Body: io.NopCloser(strings.NewReader(`{"error":{"message":"SECRET","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","domain":"googleapis.com","reason":"BILLING_DISABLED","metadata":{"consumer":"SECRET-account"}}]}}`))}, nil
	})}
	sources := collectCloudDiagnostics(context.Background(), client, cloudDiagnosticsSettings{Project: "fixture-project", Region: "us-central1", Instance: "primary", Services: []string{"api"}})
	raw, err := json.Marshal(sources)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "SECRET") || strings.Contains(string(raw), "consumer") || strings.Contains(string(raw), "metadata") {
		t.Fatal("native provider details escaped projection")
	}
	for _, key := range []string{"cloudRun", "cloudSQL", "cloudBackups", "cloudRecovery", "cloudMetrics"} {
		source := sources[key]
		if source.Status != "unavailable" || source.SampledAt != nil || source.Reason != "Billing is disabled for this native source" {
			t.Fatalf("incorrect unavailable source %s: %+v", key, source)
		}
	}
	if sources["cloudRun"].Status == "ok" || !strings.Contains(string(raw), "Billing is disabled for this native source") {
		t.Fatal("native failure became healthy evidence")
	}
}

func TestRuntimeCloudSuccessStillDecodesAfterErrorCauseSupport(t *testing.T) {
	client := &http.Client{Transport: runtimeTransport(func(*http.Request) (*http.Response, error) {
		return runtimeResponse(map[string]any{"value": "observed"}), nil
	})}
	var output struct {
		Value string `json:"value"`
	}
	if err := cloudJSON(context.Background(), client, "https://run.googleapis.com/v2/fixed", &output); err != nil || output.Value != "observed" {
		t.Fatalf("success decode changed: %+v %v", output, err)
	}
}

func TestRuntimeRunResourceFailureCausesKeepSuccessfulPeers(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     int
		body, want string
	}{
		{"not found", 404, `{"error":{"message":"SECRET"}}`, "The configured native resource was not found"},
		{"unknown denial", 403, `{"error":{"message":"SECRET"}}`, "Native source access was denied; its cause is unavailable"},
		{"billing denial", 403, `{"error":{"details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","domain":"googleapis.com","reason":"BILLING_DISABLED","metadata":{"consumer":"SECRET"}}]}}`, "Billing is disabled for this native source"},
		{"identity mismatch", 200, `{"name":"SECRET-other-resource"}`, "Native resource identity did not match the configured resource"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := cloudDiagnosticsSettings{Project: "fixture-project", Region: "us-central1", Services: []string{"api"}, WorkerPool: "worker"}
			client := &http.Client{Transport: runtimeTransport(func(r *http.Request) (*http.Response, error) {
				if strings.HasSuffix(r.URL.Path, "/services/api") {
					return runtimeResponse(map[string]any{"name": "projects/fixture-project/locations/us-central1/services/api", "generation": "1", "observedGeneration": "1", "reconciling": false, "terminalCondition": map[string]any{"state": "CONDITION_SUCCEEDED"}}), nil
				}
				if strings.HasSuffix(r.URL.Path, "/workerPools/worker") {
					return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
				}
				return runtimeResponse(map[string]any{"timeSeries": []any{}}), nil
			})}
			source := collectCloudDiagnostics(context.Background(), client, c)["cloudRun"]
			var data struct {
				Resources []struct{ Name, State, Reason string }
			}
			if err := json.Unmarshal(source.Data, &data); err != nil {
				t.Fatal(err)
			}
			if source.Status != "partial" || source.SampledAt == nil || len(data.Resources) != 2 || data.Resources[0].State != "ready" || data.Resources[1].State != "unavailable" || data.Resources[1].Reason != tc.want {
				t.Fatalf("incorrect mixed Run evidence: %+v %+v", source, data)
			}
			raw, _ := json.Marshal(source)
			if strings.Contains(string(raw), "SECRET") {
				t.Fatal("raw failure details escaped")
			}
		})
	}
}
