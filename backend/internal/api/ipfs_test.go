package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/media"
)

type ipfsAPITransport func(*http.Request) (*http.Response, error)

func (fn ipfsAPITransport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }
func TestIPFSRouteAdmissionAndHEAD(t *testing.T) {
	calls := 0
	s := Server{Config: config.Config{AllowedOrigins: map[string]bool{"https://aggro.pro": true}}, IPFS: &media.IPFSProxy{Transport: ipfsAPITransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "gateway.pinata.cloud" || r.Header.Get("x-pinata-gateway-token") != "" {
			t.Fatal("API did not use credential-free public gateway")
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"image/png"}}, ContentLength: 1, Body: io.NopCloser(strings.NewReader("x"))}, nil
	})}}
	handler := s.Handler()
	for i := 0; i < 601; i++ {
		method := "GET"
		if i == 0 {
			method = "HEAD"
		}
		req := httptest.NewRequest(method, "https://api.aggro.pro/ipfs/QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ", nil)
		req.Header.Set("Origin", "https://aggro.pro")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if i < 600 && (w.Code != 200 || w.Header().Get("Cache-Control") != "public, max-age=31536000, immutable") {
			t.Fatalf("request %d rejected or not immutable: %d %q", i, w.Code, w.Header().Get("Cache-Control"))
		}
		if i == 0 && w.Body.Len() != 0 {
			t.Fatal("route HEAD returned body")
		}
		if i == 600 && (w.Code != 429 || w.Header().Get("Retry-After") != "60" || w.Header().Get("Cache-Control") != "no-store") {
			t.Fatalf("rate limit not enforced %d", w.Code)
		}
		if w.Header().Get("Access-Control-Allow-Origin") != "https://aggro.pro" || w.Header().Get("Vary") != "Origin" {
			t.Fatal("CORS boundary lost")
		}
	}
	if calls != 600 {
		t.Fatalf("rate limited request reached gateway calls=%d", calls)
	}
}

func TestSandboxedIPFSOriginIsLimitedToValidImmutableReads(t *testing.T) {
	s := Server{Config: config.Config{AllowedOrigins: map[string]bool{}}, IPFS: &media.IPFSProxy{Transport: ipfsAPITransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/css"}}, ContentLength: 4, Body: io.NopCloser(strings.NewReader("body"))}, nil
	})}}
	handler := s.Handler()
	for _, test := range []struct {
		method, path string
		status       int
	}{{"GET", "/ipfs/QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ/style.css", 200}, {"HEAD", "/ipfs/QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ/font.woff2", 200}, {"GET", "/config", 403}, {"POST", "/ipfs/QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ", 403}, {"GET", "/ipfs/invalid", 403}, {"GET", "/ipfs/QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ?token=x", 403}} {
		req := httptest.NewRequest(test.method, "https://api.aggro.pro"+test.path, nil)
		req.Header.Set("Origin", "null")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != test.status {
			t.Errorf("%s %s status=%d", test.method, test.path, w.Code)
		}
		if test.status == 200 && w.Header().Get("Access-Control-Allow-Origin") != "null" {
			t.Error("sandboxed resource not CORS-readable")
		}
		if test.status != 200 && w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s %s rejection was cacheable", test.method, test.path)
		}
		if w.Header().Get("Access-Control-Allow-Credentials") != "" {
			t.Error("opaque origin gained credentials")
		}
	}
}

func TestIPFSNativeRequestsStillVaryOnOrigin(t *testing.T) {
	s := Server{IPFS: &media.IPFSProxy{Transport: ipfsAPITransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"image/png"}}, ContentLength: 1, Body: io.NopCloser(strings.NewReader("x"))}, nil
	})}}
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest("GET", "https://api.aggro.pro/ipfs/QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ", nil))
	if w.Code != 200 || w.Header().Get("Vary") != "Origin" || w.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Fatalf("native cache varies incorrectly %d %v", w.Code, w.Header())
	}
}

func TestIPFSAdmissionFailureIsNotStored(t *testing.T) {
	calls := 0
	s := Server{IPFS: &media.IPFSProxy{Transport: ipfsAPITransport(func(*http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"image/png"}}, ContentLength: 1, Body: io.NopCloser(strings.NewReader("x"))}, nil
	})}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest("GET", "https://api.aggro.pro/ipfs/QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ", nil).WithContext(ctx))
	if w.Code != 503 || w.Header().Get("Cache-Control") != "no-store" || calls != 0 {
		t.Fatalf("admission failure cached or reached gateway: %d %q calls=%d", w.Code, w.Header().Get("Cache-Control"), calls)
	}
}
