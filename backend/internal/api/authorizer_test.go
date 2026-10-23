package api

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/benelferink/nft-market/backend/internal/feeauthorizer"
	"net/http/httptest"
	"strings"
	"testing"
)

type feeCallerFunc func(context.Context, string, any) (json.RawMessage, error)

func (f feeCallerFunc) Call(ctx context.Context, path string, b any) (json.RawMessage, error) {
	return f(ctx, path, b)
}
func TestPublicFeeBoundaryOnlyForwardsNamedRequests(t *testing.T) {
	calls := 0
	s := Server{Authorizer: feeCallerFunc(func(ctx context.Context, path string, b any) (json.RawMessage, error) {
		calls++
		if path != "/loyalty/holder/verify" {
			t.Fatalf("unexpected path %s", path)
		}
		raw, _ := json.Marshal(b)
		if !strings.Contains(string(raw), `"challengeId":"nonce"`) {
			t.Fatal("proof request changed")
		}
		return json.RawMessage(`{"receiptId":"receipt"}`), nil
	})}
	// DB intentionally absent: this boundary has no access to mutate proof state.
	r := httptest.NewRequest("POST", "/loyalty/holder/verify", strings.NewReader(`{"challengeId":"nonce","signature":"cose","key":"public"}`))
	out, e := s.holderVerify(r)
	if e != nil || calls != 1 || string(out.(json.RawMessage)) != `{"receiptId":"receipt"}` {
		t.Fatalf("forwarding failed %v", e)
	}
}
func TestPublicAuthorizerFailureNeverFallsBackToLocalWrites(t *testing.T) {
	for _, failure := range []error{errors.New("private details"), &feeauthorizer.RemoteError{Status: 503, Message: "internal DB detail"}, &feeauthorizer.RemoteError{Status: 400, Message: "Quote expired; review again."}} {
		s := Server{Authorizer: feeCallerFunc(func(context.Context, string, any) (json.RawMessage, error) { return nil, failure })}
		_, e := s.forwardFee(httptest.NewRequest("POST", "/loyalty/quote", nil), "/loyalty/quote", map[string]string{})
		if e == nil || strings.Contains(e.Error(), "private details") || strings.Contains(e.Error(), "internal DB detail") {
			t.Fatalf("unsafe fallback/error exposure %v", e)
		}
	}
	s := Server{}
	_, e := s.forwardFee(httptest.NewRequest("POST", "/loyalty/quote", nil), "/loyalty/quote", nil)
	publicStatus(t, e, 503)
}

func TestVenuePreparationUsesPrivateReadOnlyBoundary(t *testing.T) {
	calls := 0
	s := Server{Authorizer: feeCallerFunc(func(_ context.Context, path string, body any) (json.RawMessage, error) {
		calls++
		if path != "/transactions/prepare" {
			t.Fatalf("unexpected path %s", path)
		}
		raw, err := json.Marshal(body)
		if err != nil || !strings.Contains(string(raw), `"action":"cancel-offer"`) {
			t.Fatalf("preparation intent lost: %s %v", raw, err)
		}
		return json.RawMessage(`{"kind":"cancel-offer","aggroService":false}`), nil
	})}
	r := httptest.NewRequest("POST", "/transactions/prepare", strings.NewReader(`{"intent":{"kind":"cancel-offer","build":{"action":"cancel-offer"}},"wallet":{"changeAddress":"wallet"}}`))
	if _, err := s.prepareTransaction(r); err != nil || calls != 1 {
		t.Fatalf("private preparation failed: %v", err)
	}
	for _, extra := range []string{`"witnesses":"signed"`, `"cbor":"body"`, `"feeQuoteId":"quote"`} {
		r = httptest.NewRequest("POST", "/transactions/prepare", strings.NewReader(`{"intent":{},"wallet":{},`+extra+`}`))
		if _, err := s.prepareTransaction(r); err == nil {
			t.Fatal("preparation accepted signing/submission fields")
		}
	}
	if calls != 1 {
		t.Fatal("invalid preparation reached private service")
	}
}
