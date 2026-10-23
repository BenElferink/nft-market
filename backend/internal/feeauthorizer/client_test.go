package feeauthorizer

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestClientForwardsPreparationThroughNamedTransport(t *testing.T) {
	calls := 0
	want := `{"intent":{"kind":"cancel-offer","aggroService":false},"wallet":{"changeAddress":"wallet"}}`
	c := &Client{origin: "https://private.example", http: &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != "POST" || r.URL.String() != "https://private.example/transactions/prepare" || r.Header.Get("Content-Type") != "application/json" {
			t.Fatalf("unexpected preparation transport: %s %s", r.Method, r.URL)
		}
		raw, err := io.ReadAll(r.Body)
		if err != nil || string(raw) != want {
			t.Fatalf("preparation payload changed: %s %v", raw, err)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"kind":"cancel-offer","aggroService":false}`)), Header: http.Header{}}, nil
	})}}
	response, err := c.Call(context.Background(), "/transactions/prepare", json.RawMessage(want))
	if err != nil || calls != 1 || string(response) != `{"kind":"cancel-offer","aggroService":false}` {
		t.Fatalf("preparation did not reach the private handler: %s %v; calls=%d", response, err, calls)
	}
	for _, path := range []string{"/transactions/prepare/../sign", "https://other.example/transactions/prepare", "/sign"} {
		if _, err := c.Call(context.Background(), path, json.RawMessage(want)); err == nil {
			t.Fatalf("unexpected private operation allowed: %s", path)
		}
	}
	if calls != 1 {
		t.Fatal("unapproved private path reached transport")
	}
}
