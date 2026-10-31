package feeauthorizer

import (
	"crypto/tls"
	"crypto/x509"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/serviceauth"
)

const fixtureAuthorizerOrigin = "https://authorizer.internal"

// Unit tests supply the verified connection state produced by TLS. The real
// certificate handshake and client constructor are exercised separately.
func privateRequest(method, path string, body io.Reader) *http.Request {
	r := httptest.NewRequest(method, fixtureAuthorizerOrigin+path, body)
	identity, _ := url.Parse(serviceauth.API.URI())
	leaf := &x509.Certificate{URIs: []*url.URL{identity}}
	r.TLS = &tls.ConnectionState{Version: tls.VersionTLS13, PeerCertificates: []*x509.Certificate{leaf}, VerifiedChains: [][]*x509.Certificate{{leaf}}}
	return r
}

func TestPrivateRequestRejectsForgedOriginProxyAndTransportContext(t *testing.T) {
	for _, failure := range []string{"host", "browser-origin", "forwarded", "forwarded-host", "forwarded-host-list", "forwarded-scheme", "forwarded-scheme-list", "transport", "bearer", "duplicate-authorization", "proxy-cannot-authenticate"} {
		t.Run(failure, func(t *testing.T) {
			var calls atomic.Int32
			server := Server{Origin: fixtureAuthorizerOrigin}
			r := privateRequest(http.MethodPost, "/transactions/submit", strings.NewReader(`{"bodyHash":"unchanged"}`))
			switch failure {
			case "host":
				r.Host = "forged.internal"
			case "browser-origin":
				r.Header.Set("Origin", "https://aggro.pro")
			case "forwarded":
				r.Header.Set("Forwarded", "for=127.0.0.1;proto=https;host="+r.Host)
			case "forwarded-host":
				r.Header.Set("X-Forwarded-Host", "forged.internal")
			case "forwarded-host-list":
				r.Header.Add("X-Forwarded-Host", r.Host)
				r.Header.Add("X-Forwarded-Host", "forged.internal")
			case "forwarded-scheme":
				r.Header.Set("X-Forwarded-Proto", "http")
			case "forwarded-scheme-list":
				r.Header.Set("X-Forwarded-Proto", "https,http")
			case "transport":
				r.TLS = nil
				r.Header.Set("X-Forwarded-Proto", "https")
			case "bearer":
				r.Header.Set("Authorization", "Bearer synthetic")
			case "duplicate-authorization":
				r.Header.Add("Authorization", "Bearer synthetic")
				r.Header.Add("Authorization", "Bearer duplicate")
			case "proxy-cannot-authenticate":
				r.TLS.VerifiedChains = nil
				r.Header.Set("X-Serverless-Authorization", "Bearer forged")
			}
			w := httptest.NewRecorder()
			server.wrap(func(*http.Request) (any, error) { calls.Add(1); return nil, nil })(w, r)
			if w.Code != 403 || calls.Load() != 0 {
				t.Fatal("forged context reached private operation", w.Code, calls.Load())
			}
		})
	}
}

func TestAuthorizerConcurrencyIsBounded(t *testing.T) {
	server := Server{Origin: fixtureAuthorizerOrigin}
	started, done := make(chan struct{}, 16), make(chan struct{}, 16)
	release := make(chan struct{})
	defer close(release)
	handler := server.wrap(func(*http.Request) (any, error) {
		started <- struct{}{}
		<-release
		return map[string]bool{"ok": true}, nil
	})
	for range 16 {
		go func() {
			handler(httptest.NewRecorder(), privateRequest(http.MethodPost, "/transactions/submit", nil))
			done <- struct{}{}
		}()
	}
	for range 16 {
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("bounded work did not start")
		}
	}
	w := httptest.NewRecorder()
	handler(w, privateRequest(http.MethodPost, "/transactions/submit", nil))
	if w.Code != 503 || !strings.Contains(w.Body.String(), "busy") {
		t.Fatal("private capacity not bounded", w.Code)
	}
	// Let every accepted operation finish, then confirm capacity is returned.
	for range 16 {
		release <- struct{}{}
	}
	for range 16 {
		<-done
	}
	if server.inFlight.Load() != 0 {
		t.Fatal("private capacity leaked")
	}
}

func TestPrivateHealthAndConfigDoNotExposeIdentityOrSigningConfiguration(t *testing.T) {
	server := Server{Origin: fixtureAuthorizerOrigin}
	server.Config.DatabaseURL = "postgresql://fixture:never-public@database/private"
	server.Config.OgmiosKey = "never-public-provider"
	for _, tc := range []struct {
		path   string
		status int
	}{{"/health/live", 200}, {"/health/ready", 403}, {"/config", 404}, {"/sign", 404}} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, fixtureAuthorizerOrigin+tc.path, nil)
		r.TLS = nil
		r.Header.Set("X-Forwarded-Proto", "https")
		server.Handler().ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Fatal(tc.path, w.Code)
		}
		for _, secret := range []string{"never-public", fixtureAuthorizerOrigin, "postgresql://"} {
			if strings.Contains(w.Body.String(), secret) {
				t.Fatal("private configuration disclosed", tc.path)
			}
		}
	}
}
