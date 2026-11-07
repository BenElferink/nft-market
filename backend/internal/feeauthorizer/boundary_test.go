package feeauthorizer

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestPrivateAuthorizerRejectsUnauthenticatedAndArbitrarySigning(t *testing.T) {
	s := &Server{}
	h := s.Handler()
	for _, path := range []string{"/loyalty/challenge", "/loyalty/quote", "/loyalty/holder/verify", "/transactions/submit", "/registry/submit"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", path, strings.NewReader(`{}`)))
		if w.Code != 403 {
			t.Fatalf("%s status %d", path, w.Code)
		}
	}
	for _, path := range []string{"/sign", "/sign-hash", "/kms/sign", "/authorize"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", path, strings.NewReader(`{"hash":"anything"}`)))
		if w.Code != 404 {
			t.Fatalf("arbitrary signing endpoint exists %s", path)
		}
	}
}
func TestClientAllowlistAndBoundedResponses(t *testing.T) {
	calls := 0
	c := &Client{origin: "https://private.example", http: &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"id":"quote"}`)), Header: http.Header{}}, nil
	})}}
	if _, e := c.Call(context.Background(), "/sign-hash", map[string]string{"hash": "x"}); e == nil || calls != 0 {
		t.Fatal("private arbitrary path forwarded")
	}
	if _, e := c.Call(context.Background(), "/loyalty/quote", map[string]string{"operation": "list"}); e != nil || calls != 1 {
		t.Fatalf("named request failed %v", e)
	}
}
