package feeauthorizer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/internal/transactions"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPrivateAdmissionRetryAfterRoundTripPreservesWalletIntent(t *testing.T) {
	calls := 0
	intent := `{"bodyHash":"same-reviewed-hash","witnesses":"same-wallet-witnesses"}`
	s := Server{VerifyCaller: func(context.Context, string) error { return nil }}
	server := httptest.NewServer(s.wrap(func(r *http.Request) (any, error) {
		calls++
		body, _ := io.ReadAll(r.Body)
		if string(body) != intent {
			t.Error("private boundary changed wallet intent")
		}
		return nil, transactionError(provider.AdmissionError{RetryAfter: 3 * time.Second})
	}))
	defer server.Close()
	client := &Client{origin: server.URL, http: server.Client()}
	_, err := client.Call(context.Background(), "/transactions/submit", json.RawMessage(intent))
	var capacity provider.AdmissionError
	if !errors.As(err, &capacity) || capacity.RetryAfterSeconds() != 3 || calls != 1 {
		t.Fatalf("private admission lost retry guidance or replayed: %v calls=%d", err, calls)
	}
	if strings.Contains(strings.ToLower(err.Error()), "rebuild") || strings.Contains(strings.ToLower(err.Error()), "sign") {
		t.Fatal("capacity asked for new wallet intent", err)
	}
}
func TestPrivateClientBoundsAdmissionRetryAfter(t *testing.T) {
	for _, header := range []string{"0", "-1", "999999", "private-secret", "1.2", "61"} {
		c := &Client{origin: "https://private.example", http: &http.Client{Transport: transportFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 429, Header: http.Header{"Retry-After": {header}}, Body: io.NopCloser(strings.NewReader(`{"error":"private provider details"}`))}, nil
		})}}
		_, err := c.Call(context.Background(), "/transactions/prepare", json.RawMessage(`{}`))
		var capacity provider.AdmissionError
		if !errors.As(err, &capacity) || capacity.RetryAfterSeconds() != 1 || strings.Contains(err.Error(), "private") {
			t.Fatal("unbounded or leaked retry header", err)
		}
	}
}
func TestPrivatePendingSubmissionStillReturnsOriginalHash(t *testing.T) {
	out, err := submissionResponse("", &transactions.PendingSubmissionError{Hash: "original-hash"})
	if err != nil || out.(map[string]any)["txHash"] != "original-hash" || out.(map[string]any)["pending"] != true {
		t.Fatal("pending submission became rejection", out, err)
	}
}

// These are actual provider producers rather than a wrapper returning a canned
// AdmissionError. Both formerly discarded capacity on the disabled fallback.
type capacityAdmission struct{}

func (capacityAdmission) ReserveProviderRequest(context.Context, store.AdmissionPort, int16, int) (store.AdmissionDecision, error) {
	return store.AdmissionDecision{RetryAfter: 2 * time.Second}, nil
}
func (capacityAdmission) ProviderSession(context.Context, string, store.ProviderSessionRequest) (store.ProviderSessionDecision, error) {
	return store.ProviderSessionDecision{AdmissionDecision: store.AdmissionDecision{RetryAfter: 2 * time.Second}}, nil
}
func (capacityAdmission) RecordProviderMetric(context.Context, store.AdmissionPort, string, int) error {
	return nil
}
func (capacityAdmission) ProviderCooldown(context.Context, store.AdmissionPort, time.Duration) error {
	return nil
}
func TestActualProviderAdmissionSurvivesPrivateHTTPFallbackBoundary(t *testing.T) {
	for _, producer := range []string{"protocol", "script"} {
		for _, capacity := range []bool{true, false} {
			t.Run(producer+"/capacity="+fmt.Sprint(capacity), func(t *testing.T) {
				p := provider.New(config.Config{OgmiosURL: "https://provider.invalid", KupoURL: "https://kupo.invalid", ProviderAdmission: config.ProviderAdmission{Required: true, QueueWait: 50 * time.Millisecond}})
				if capacity {
					p.Admission = capacityAdmission{}
				}
				var calls atomic.Int32
				p.HTTP.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
					calls.Add(1)
					return nil, errors.New("unexpected provider IO")
				})
				s := Server{VerifyCaller: func(context.Context, string) error { return nil }}
				remote := httptest.NewServer(s.wrap(func(r *http.Request) (any, error) {
					var err error
					if producer == "protocol" {
						_, err = p.Protocol(r.Context())
					} else {
						_, err = p.Script(r.Context(), strings.Repeat("a", 56))
					}
					if err == nil {
						t.Error("denied provider unexpectedly succeeded")
					}
					return nil, transactionError(err)
				}))
				defer remote.Close()
				c := &Client{origin: remote.URL, http: remote.Client()}
				_, err := c.Call(context.Background(), "/transactions/validate", json.RawMessage(`{"bodyHash":"unchanged-reviewed-body"}`))
				var denied provider.AdmissionError
				if capacity {
					if !errors.As(err, &denied) || denied.RetryAfterSeconds() != 2 {
						t.Fatalf("actual producer capacity lost on private HTTP: %v", err)
					}
				} else {
					var response *RemoteError
					if !errors.As(err, &response) || response.Status != 503 {
						t.Fatalf("actual producer SQL outage became rebuild/rejection: %v", err)
					}
				}
				if calls.Load() != 0 {
					t.Fatal("capacity triggered a primary or paid fallback call", calls.Load())
				}
				if strings.Contains(strings.ToLower(err.Error()), "rebuild") || strings.Contains(strings.ToLower(err.Error()), "sign") {
					t.Fatal("admission requested different wallet intent", err)
				}
			})
		}
	}
}
