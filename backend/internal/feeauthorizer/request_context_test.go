package feeauthorizer

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

func privateRequest(mode string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, fixtureAuthorizerOrigin+"/transactions/submit", strings.NewReader(`{"bodyHash":"unchanged"}`))
	r.Header.Set("Authorization", "Bearer fixture")
	if mode == CloudRunPlatformTLS {
		r.TLS = nil
		r.Header.Set("X-Forwarded-Proto", "https")
	} else {
		r.TLS = &tls.ConnectionState{Version: tls.VersionTLS12}
	}
	return r
}
func TestPrivateRequestRejectsForgedOriginProxyAndTransportContext(t *testing.T) {
	for _, mode := range []string{ApplicationTLS, CloudRunPlatformTLS} {
		t.Run(mode, func(t *testing.T) {
			for _, failure := range []string{"host", "browser-origin", "forwarded", "forwarded-host", "forwarded-host-list", "forwarded-scheme", "forwarded-scheme-list", "transport", "duplicate-authorization", "proxy-cannot-authenticate"} {
				t.Run(failure, func(t *testing.T) {
					var calls, auth atomic.Int32
					server := Server{Audience: fixtureAuthorizerOrigin, CallerEmail: fixtureAPICaller, Transport: mode, VerifyCaller: func(context.Context, string) error { auth.Add(1); return nil }}
					r := privateRequest(mode)
					switch failure {
					case "host":
						r.Host = "forged.run.app"
					case "browser-origin":
						r.Header.Set("Origin", "https://aggro.pro")
					case "forwarded":
						r.Header.Set("Forwarded", "for=127.0.0.1;proto=https;host="+r.Host)
					case "forwarded-host":
						r.Header.Set("X-Forwarded-Host", "forged.run.app")
					case "forwarded-host-list":
						r.Header.Add("X-Forwarded-Host", r.Host)
						r.Header.Add("X-Forwarded-Host", "forged.run.app")
					case "forwarded-scheme":
						r.Header.Set("X-Forwarded-Proto", "http")
					case "forwarded-scheme-list":
						r.Header.Set("X-Forwarded-Proto", "https,http")
					case "transport":
						if mode == CloudRunPlatformTLS {
							r.Header.Del("X-Forwarded-Proto")
						} else {
							r.TLS = nil
							r.Header.Set("X-Forwarded-Proto", "https")
							r.Header.Set("X-Fee-Authorizer-Transport", CloudRunPlatformTLS)
						}
					case "duplicate-authorization":
						server.VerifyCaller = nil
						r.Header.Add("Authorization", "Bearer duplicate")
					case "proxy-cannot-authenticate":
						server.VerifyCaller = nil
						r.Header.Del("Authorization")
						r.Header.Set("X-Serverless-Authorization", "Bearer forged-platform-header")
						r.Header.Set("X-Goog-Authenticated-User-Email", fixtureAPICaller)
						r.Header.Set("X-Forwarded-For", "127.0.0.1")
					}
					w := httptest.NewRecorder()
					server.wrap(func(*http.Request) (any, error) { calls.Add(1); return nil, nil })(w, r)
					if w.Code != 403 || calls.Load() != 0 || auth.Load() != 0 {
						t.Fatal("forged request context reached identity discovery or private operation", w.Code, calls.Load(), auth.Load())
					}
				})
			}
		})
	}
}
func TestCloudAuthorizerConcurrencyIsBoundedWithoutBlockingOtherInstances(t *testing.T) {
	server := Server{Audience: fixtureAuthorizerOrigin, CallerEmail: fixtureAPICaller, Transport: CloudRunPlatformTLS, VerifyCaller: func(context.Context, string) error { return nil }}
	started := make(chan struct{}, 4)
	release := make(chan struct{})
	done := make(chan struct{}, 4)
	handler := server.wrap(func(*http.Request) (any, error) {
		started <- struct{}{}
		<-release
		return map[string]bool{"ok": true}, nil
	})
	for range 4 {
		go func() { handler(httptest.NewRecorder(), privateRequest(CloudRunPlatformTLS)); done <- struct{}{} }()
	}
	for range 4 {
		select {
		case <-started:
		case <-time.After(time.Second):
			close(release)
			t.Fatal("bounded authorizer work did not start")
		}
	}
	w := httptest.NewRecorder()
	handler(w, privateRequest(CloudRunPlatformTLS))
	close(release)
	for range 4 {
		<-done
	}
	if w.Code != 503 || server.inFlight.Load() != 0 || !strings.Contains(w.Body.String(), "busy") {
		t.Fatal("per-instance private capacity was multiplied", w.Code, server.inFlight.Load())
	}
}
func TestAuthorizerClientRejectsKeyMaterialAndUnboundIdentityBeforeDiscovery(t *testing.T) {
	for _, failure := range []string{"kms-key", "serving-key", "audience", "missing-caller", "ca-in-platform", "unknown-mode", "unavailable-system-roots"} {
		t.Run(failure, func(t *testing.T) {
			settings := cloudClientSettings()
			deps := clientDependencies{tokenSource: func(context.Context, string) (oauth2.TokenSource, error) {
				t.Error("invalid settings reached credentials discovery")
				return nil, errors.New("unexpected credentials")
			}, systemRoots: func() (*x509.CertPool, error) { return x509.NewCertPool(), nil }}
			switch failure {
			case "kms-key":
				settings.KMSVersion = "unapproved-key"
			case "serving-key":
				settings.TLSKey = "unapproved-key-file"
			case "audience":
				settings.Audience = "https://other.run.app"
			case "missing-caller":
				settings.CallerEmail = ""
			case "ca-in-platform":
				settings.CAFile = "unapproved-ca-file"
			case "unknown-mode":
				settings.Transport = "auto"
			case "unavailable-system-roots":
				deps.systemRoots = func() (*x509.CertPool, error) { return nil, errors.New("system roots unavailable") }
			}
			if client, err := newConfiguredClient(context.Background(), settings, deps); err == nil || client != nil {
				t.Fatal("unqualified API client acquired a private caller", err)
			}
		})
	}
	// The legacy constructor must also bind the audience exactly and may not
	// silently switch from its explicit custom CA to public system trust.
	for _, audience := range []string{"", "https://other.example"} {
		if client, err := NewClient(context.Background(), "https://private.example", audience, "unread-ca-file"); err == nil || client != nil {
			t.Fatal("legacy client accepted an unbound audience")
		}
	}
}

func TestPrivateHealthAndConfigDoNotExposeIdentityOrSigningConfiguration(t *testing.T) {
	server := Server{Audience: fixtureAuthorizerOrigin, CallerEmail: fixtureAPICaller, Transport: CloudRunPlatformTLS}
	server.Config.DatabaseURL = "postgresql://fixture:never-public@cloudsql/private"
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
			t.Fatal("private health/config contract changed", tc.path, w.Code)
		}
		for _, sensitive := range []string{"never-public", fixtureAPICaller, fixtureAuthorizerOrigin, "cloudkms", "postgresql://"} {
			if strings.Contains(w.Body.String(), sensitive) {
				t.Fatal("private health/config disclosed configuration", tc.path)
			}
		}
	}
}
