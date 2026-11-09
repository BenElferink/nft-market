package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
)

type diagnosticCheckFailure struct{ *store.DB }

func (s diagnosticCheckFailure) ProviderSession(ctx context.Context, action string, r store.ProviderSessionRequest) (store.ProviderSessionDecision, error) {
	if action == "check" {
		return store.ProviderSessionDecision{}, errors.New("private-check-error-canary")
	}
	return s.DB.ProviderSession(ctx, action, r)
}

func TestConnectionDiagnosticDistinguishesPhaseWithoutSecrets(t *testing.T) {
	for _, phase := range []string{"dial", "ownership_check"} {
		t.Run(phase, func(t *testing.T) {
			db := providerSQLFixture(t)
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if phase == "dial" {
					w.Header().Set("X-Private", "private-header-canary")
					http.Error(w, "private-response-canary", http.StatusBadGateway)
					return
				}
				socket, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer socket.CloseNow()
				_, _, _ = socket.Read(r.Context())
			}))
			defer server.Close()
			client := admittedClient(db, server.URL+"/private-path-canary", 3*time.Second)
			client.Config.OgmiosKey = "private-key-canary"
			if phase == "ownership_check" {
				client.Admission = diagnosticCheckFailure{db}
			}
			var output bytes.Buffer
			old := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&output, nil)))
			defer slog.SetDefault(old)
			session, err := client.Connect(WithAdmissionClass(context.Background(), AdmissionIngestion))
			if session != nil || err == nil || requests.Load() != 1 {
				t.Fatal("failure was not bounded to one attempted connection", session, err, requests.Load())
			}
			if strings.Contains(output.String(), "private-") || strings.Contains(output.String(), server.URL) {
				t.Fatal("connection diagnostic exposed private data")
			}
			var record map[string]any
			if err := json.Unmarshal(output.Bytes(), &record); err != nil {
				t.Fatal("expected one structured diagnostic", err)
			}
			status, category := float64(502), "transport_or_protocol"
			if phase == "ownership_check" {
				status, category = 101, "admission"
			}
			if record["msg"] != "provider connection failed" || record["phase"] != phase || record["category"] != category || record["http_status"] != status || record["upgraded"] != (phase == "ownership_check") || record["work_class"] != float64(AdmissionIngestion) {
				t.Fatal("diagnostic lost its failure boundary", record)
			}
			for _, field := range []string{"lease_token", "before_dial_ms", "dial_ms", "total_ms", "remaining_at_dial_ms"} {
				value, ok := record[field].(float64)
				if !ok || value < 0 || (field == "remaining_at_dial_ms" && value > 3000) {
					t.Fatal("invalid safe diagnostic timing or identity", field, value)
				}
			}
		})
	}
}
