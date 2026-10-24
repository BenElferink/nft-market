package api

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPublicAuthorizerAdmissionPreservesRetryAfterWithoutWalletRebuild(t *testing.T) {
	calls := 0
	s := Server{Authorizer: feeCallerFunc(func(context.Context, string, any) (json.RawMessage, error) {
		calls++
		return nil, provider.AdmissionError{RetryAfter: 3 * time.Second}
	})}
	handler := s.wrap(func(r *http.Request) (any, error) {
		return s.forwardFee(r, "/transactions/submit", map[string]string{"bodyHash": "same-hash", "witnesses": "same-witnesses"})
	}, 0)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("POST", "/transactions/submit", nil))
	if w.Code != 429 || w.Header().Get("Retry-After") != "3" || calls != 1 {
		t.Fatalf("public admission was hidden or replayed: %d %v calls=%d", w.Code, w.Header(), calls)
	}
	if strings.Contains(w.Body.String(), "rebuild") || strings.Contains(w.Body.String(), "sign") {
		t.Fatal("public capacity asked for new wallet intent", w.Body.String())
	}
}
func TestReadOnlyPOSTBatchesAreNotDurableWrites(t *testing.T) {
	for _, path := range []string{"/assets/batch", "/collections/batch"} {
		if durableLimit(httptest.NewRequest("POST", path, nil)) {
			t.Fatal("read-only POST batch classified as durable write", path)
		}
	}
	for _, path := range []string{"/transactions/submit", "/transactions/validate", "/registry/submit", "/media/upload"} {
		if !durableLimit(httptest.NewRequest("POST", path, nil)) {
			t.Fatal("durable operation lost shared limiter", path)
		}
	}
	var capacity provider.AdmissionError
	if err := transactionError(provider.AdmissionError{RetryAfter: time.Second}); !errors.As(err, &capacity) {
		t.Fatal("capacity converted to validation failure", err)
	}
}
