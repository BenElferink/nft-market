package feeauthorizer

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/transactions"
	"golang.org/x/oauth2"
	"google.golang.org/api/idtoken"
	"google.golang.org/api/option"
)

// These keys, credentials, TLS peers and JWKS responses are synthetic local
// fixtures. No Google token, KMS, provider or cloud endpoint is contacted.
func callerTokenFixture(t *testing.T) (func(map[string]any) string, func(context.Context, string, string) (*idtoken.Payload, error)) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	jwks, _ := json.Marshal(map[string]any{"keys": []any{map[string]any{"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "synthetic", "n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes())}}})
	validator, err := idtoken.NewValidator(context.Background(), option.WithHTTPClient(&http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != "https://www.googleapis.com/oauth2/v3/certs" || r.Method != http.MethodGet {
			t.Error("unexpected identity discovery endpoint", r.URL)
			return nil, errors.New("unexpected identity endpoint")
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Cache-Control": {"max-age=3600"}}, Body: io.NopCloser(strings.NewReader(string(jwks)))}, nil
	})}))
	if err != nil {
		t.Fatal(err)
	}
	return func(claims map[string]any) string {
		header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT","kid":"synthetic"}`))
		payload, err := json.Marshal(claims)
		if err != nil {
			t.Fatal(err)
		}
		content := header + "." + base64.RawURLEncoding.EncodeToString(payload)
		digest := sha256.Sum256([]byte(content))
		signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
		if err != nil {
			t.Fatal(err)
		}
		return content + "." + base64.RawURLEncoding.EncodeToString(signature)
	}, validator.Validate
}
func validCallerClaims(origin string) map[string]any {
	return map[string]any{"aud": origin, "iss": "https://accounts.google.com", "sub": "123456789012345678901", "email": fixtureAPICaller, "email_verified": true, "iat": time.Now().Add(-time.Minute).Unix(), "exp": time.Now().Add(time.Hour).Unix()}
}
func platformTLSFixture(t *testing.T, hostname string, handler http.Handler) (*httptest.Server, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	certificate := &x509.Certificate{SerialNumber: big.NewInt(193), Subject: pkix.Name{CommonName: "Synthetic authorizer TLS peer"}, DNSNames: []string{hostname}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, certificate, certificate, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(parsed)
	peer := httptest.NewUnstartedServer(handler)
	peer.TLS = &tls.Config{MinVersion: tls.VersionTLS12, Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	peer.StartTLS()
	t.Cleanup(peer.Close)
	return peer, roots
}
func platformClientDependencies(t *testing.T, peer *httptest.Server, roots *x509.CertPool, token string, dials *atomic.Int32) clientDependencies {
	t.Helper()
	return clientDependencies{
		systemRoots: func() (*x509.CertPool, error) { return roots, nil },
		tokenSource: func(_ context.Context, audience string) (oauth2.TokenSource, error) {
			if audience != fixtureAuthorizerOrigin {
				t.Error("token source audience changed", audience)
			}
			return oauth2.StaticTokenSource(&oauth2.Token{AccessToken: token, TokenType: "Bearer", Expiry: time.Now().Add(time.Hour)}), nil
		},
		lookupIP: func(_ context.Context, network, host string) ([]netip.Addr, error) {
			if network != "ip" || "https://"+host != fixtureAuthorizerOrigin {
				t.Error("different private DNS target", network, host)
			}
			return []netip.Addr{netip.MustParseAddr("199.36.153.8")}, nil
		},
		dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			dials.Add(1)
			if network != "tcp" || address != "199.36.153.8:443" {
				t.Error("private route was bypassed", network, address)
				return nil, errors.New("unapproved private target")
			}
			return (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", peer.Listener.Addr().String())
		},
	}
}
func cloudClientSettings() Settings {
	return Settings{URL: fixtureAuthorizerOrigin, Audience: fixtureAuthorizerOrigin, CallerEmail: fixtureAPICaller, Transport: CloudRunPlatformTLS}
}

func TestBothPrivateTransportsCryptographicallyValidateCallerAndPreserveIntent(t *testing.T) {
	sign, validate := callerTokenFixture(t)
	for _, mode := range []string{ApplicationTLS, CloudRunPlatformTLS} {
		t.Run(mode, func(t *testing.T) {
			var operations atomic.Int32
			intent := `{"bodyHash":"same-reviewed-hash","witnesses":"same-wallet-witnesses"}`
			server := &Server{Transport: mode, CallerEmail: fixtureAPICaller, validateIDToken: validate}
			handler := server.wrap(func(r *http.Request) (any, error) {
				operations.Add(1)
				raw, _ := io.ReadAll(r.Body)
				if string(raw) != intent {
					t.Error("transport changed reviewed wallet intent")
				}
				return submissionResponse("", &transactions.PendingSubmissionError{Hash: "same-reviewed-hash"})
			})
			var peer *httptest.Server
			var roots *x509.CertPool
			settings := cloudClientSettings()
			if mode == ApplicationTLS {
				peer = httptest.NewTLSServer(handler)
				defer peer.Close()
				ca := filepath.Join(t.TempDir(), "synthetic-ca.pem")
				if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: peer.Certificate().Raw}), 0600); err != nil {
					t.Fatal(err)
				}
				settings = Settings{URL: peer.URL, Audience: peer.URL, CallerEmail: fixtureAPICaller, Transport: mode, CAFile: ca}
			} else {
				// This proxy models TLS termination and the documented removal of
				// the platform token signature, not live IAM/ingress enforcement.
				container := httptest.NewServer(handler)
				defer container.Close()
				target, _ := url.Parse(container.URL)
				proxy := httputil.NewSingleHostReverseProxy(target)
				original := proxy.Director
				proxy.Director = func(r *http.Request) {
					if r.Header.Get("Authorization") == "" || r.Header.Get("X-Serverless-Authorization") != r.Header.Get("Authorization") {
						t.Error("platform and independent application token copies differ")
					}
					original(r)
					r.Header.Set("X-Forwarded-Proto", "https")
					parts := strings.Split(r.Header.Get("X-Serverless-Authorization"), ".")
					if len(parts) == 3 {
						r.Header.Set("X-Serverless-Authorization", parts[0]+"."+parts[1]+".SIGNATURE_REMOVED_BY_PLATFORM")
					}
				}
				proxy.Transport = &http.Transport{Proxy: nil}
				peer, roots = platformTLSFixture(t, strings.TrimPrefix(fixtureAuthorizerOrigin, "https://"), proxy)
			}
			server.Audience = settings.Audience
			for _, failure := range []string{"valid", "audience", "issuer", "caller", "unverified-email", "subject", "expired", "signature", "missing-token"} {
				t.Run(failure, func(t *testing.T) {
					claims := validCallerClaims(settings.Audience)
					switch failure {
					case "audience":
						claims["aud"] = "https://other.run.app"
					case "issuer":
						claims["iss"] = "https://forged.invalid"
					case "caller":
						claims["email"] = "aggro-worker@example-project.iam.gserviceaccount.com"
					case "unverified-email":
						claims["email_verified"] = false
					case "subject":
						delete(claims, "sub")
					case "expired":
						claims["exp"] = time.Now().Add(-time.Minute).Unix()
					}
					token := sign(claims)
					if failure == "signature" {
						parts := strings.Split(token, ".")
						token = parts[0] + "." + parts[1] + "." + base64.RawURLEncoding.EncodeToString(make([]byte, 256))
					}
					if failure == "missing-token" {
						token = "not-a-signed-token"
					}
					var dials atomic.Int32
					deps := platformClientDependencies(t, peer, roots, token, &dials)
					if mode == ApplicationTLS {
						deps.tokenSource = func(context.Context, string) (oauth2.TokenSource, error) {
							return oauth2.StaticTokenSource(&oauth2.Token{AccessToken: token}), nil
						}
					}
					client, err := newConfiguredClient(context.Background(), settings, deps)
					if err != nil {
						t.Fatal(err)
					}
					defer client.Close()
					before := operations.Load()
					out, err := client.Call(context.Background(), "/transactions/submit", json.RawMessage(intent))
					if failure == "valid" {
						var result struct {
							Hash    string `json:"txHash"`
							Pending bool   `json:"pending"`
						}
						if err != nil || json.Unmarshal(out, &result) != nil || result.Hash != "same-reviewed-hash" || !result.Pending || operations.Load() != before+1 {
							t.Fatal("valid private intent lost its pending hash or was replayed", string(out), err)
						}
					} else {
						var remote *RemoteError
						if !errors.As(err, &remote) || remote.Status != 403 || out != nil || operations.Load() != before {
							t.Fatal("invalid caller crossed the private operation boundary", string(out), err)
						}
					}
				})
			}
		})
	}
}

func TestPlatformClientRejectsBadTLSRedirectProxyAndPrivateRouteLoss(t *testing.T) {
	for _, failure := range []string{"untrusted-ca", "hostname", "redirect", "public-dns", "route-loss", "proxy-configured", "valid"} {
		t.Run(failure, func(t *testing.T) {
			var calls, fallback, dials atomic.Int32
			alternate := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fallback.Add(1)
				io.WriteString(w, `{"unexpected":true}`)
			}))
			defer alternate.Close()
			t.Setenv("HTTPS_PROXY", alternate.URL)
			t.Setenv("HTTP_PROXY", alternate.URL)
			hostname := strings.TrimPrefix(fixtureAuthorizerOrigin, "https://")
			if failure == "hostname" {
				hostname = "other.run.app"
			}
			peer, roots := platformTLSFixture(t, hostname, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if failure == "redirect" {
					w.Header().Set("Location", alternate.URL)
					w.WriteHeader(http.StatusTemporaryRedirect)
					io.WriteString(w, `{"error":"private redirect refused"}`)
					return
				}
				io.WriteString(w, `{"txHash":"same-reviewed-hash","pending":true}`)
			}))
			deps := platformClientDependencies(t, peer, roots, "synthetic-token", &dials)
			switch failure {
			case "untrusted-ca":
				deps.systemRoots = func() (*x509.CertPool, error) { return x509.NewCertPool(), nil }
			case "public-dns":
				deps.lookupIP = func(context.Context, string, string) ([]netip.Addr, error) {
					return []netip.Addr{netip.MustParseAddr("203.0.113.1")}, nil
				}
			case "route-loss":
				deps.dial = func(context.Context, string, string) (net.Conn, error) {
					dials.Add(1)
					return nil, errors.New("private route is unavailable")
				}
			}
			client, err := newConfiguredClient(context.Background(), cloudClientSettings(), deps)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			if client.transport.Proxy != nil || client.transport.TLSClientConfig.InsecureSkipVerify || client.transport.TLSClientConfig.ServerName != strings.TrimPrefix(fixtureAuthorizerOrigin, "https://") {
				t.Fatal("private client lost its TLS/proxy contract")
			}
			out, err := client.Call(context.Background(), "/transactions/submit", json.RawMessage(`{"bodyHash":"same-reviewed-hash"}`))
			if failure == "valid" || failure == "proxy-configured" {
				if err != nil || out == nil || calls.Load() != 1 || dials.Load() != 1 {
					t.Fatal("qualified local route unavailable", err, calls.Load(), dials.Load())
				}
			} else {
				if err == nil || out != nil {
					t.Fatal("failed private transport returned successful intent", string(out), err)
				}
				if failure != "redirect" && calls.Load() != 0 {
					t.Fatal("failed TLS/route reached private operation", calls.Load())
				}
				if failure == "public-dns" && dials.Load() != 0 {
					t.Fatal("public DNS reached a network peer")
				}
				if failure == "redirect" && calls.Load() != 1 {
					t.Fatal("redirect replayed the private request", calls.Load())
				}
			}
			if fallback.Load() != 0 {
				t.Fatal("private failure used an environment proxy or redirect fallback", fallback.Load())
			}
		})
	}
}

func TestLegacyConfiguredClientRejectsHostnameMismatchAndRedirect(t *testing.T) {
	for _, failure := range []string{"hostname", "redirect"} {
		t.Run(failure, func(t *testing.T) {
			var calls, redirects atomic.Int32
			alternate := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirects.Add(1) }))
			defer alternate.Close()
			peer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Location", alternate.URL)
				w.WriteHeader(http.StatusTemporaryRedirect)
				io.WriteString(w, `{"error":"private redirect refused"}`)
			}))
			defer peer.Close()
			ca := filepath.Join(t.TempDir(), "legacy-ca.pem")
			if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: peer.Certificate().Raw}), 0600); err != nil {
				t.Fatal(err)
			}
			origin := peer.URL
			if failure == "hostname" {
				origin = strings.Replace(origin, "127.0.0.1", "localhost", 1)
			}
			settings := Settings{URL: origin, Audience: origin, CAFile: ca, Transport: ApplicationTLS}
			deps := defaultClientDependencies()
			deps.tokenSource = func(context.Context, string) (oauth2.TokenSource, error) {
				return oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "synthetic"}), nil
			}
			client, err := newConfiguredClient(context.Background(), settings, deps)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			out, err := client.Call(ctx, "/transactions/submit", json.RawMessage(`{"bodyHash":"same-reviewed-hash"}`))
			if err == nil || out != nil || redirects.Load() != 0 {
				t.Fatal("legacy transport used an invalid TLS peer or redirect", string(out), err, redirects.Load())
			}
			if failure == "hostname" {
				var certificate *tls.CertificateVerificationError
				if !errors.As(err, &certificate) || calls.Load() != 0 {
					t.Fatal("legacy hostname failure reached the private operation", err, calls.Load())
				}
			} else if calls.Load() != 1 {
				t.Fatal("legacy redirect replayed intent", calls.Load())
			}
		})
	}
}
