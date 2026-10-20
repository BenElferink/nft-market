package feeauthorizer

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

func TestNewClientUsesConfiguredCATokenAudienceAndFailsClosed(t *testing.T) {
	// Only synthetic credentials and loopback OAuth/TLS endpoints are involved.
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	privatePEM := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	var privateCalls, tokenCalls atomic.Int32
	var denyToken atomic.Bool
	var token string
	private := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		privateCalls.Add(1)
		if r.Header.Get("Authorization") != "Bearer "+token || r.URL.Path != "/transactions/submit" {
			t.Error("production client lost caller token or named-operation path")
		}
		io.WriteString(w, `{"txHash":"fixture"}`)
	}))
	defer private.Close()
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims, _ := json.Marshal(map[string]any{"aud": private.URL, "exp": time.Now().Add(time.Hour).Unix()})
	token = header + "." + base64.RawURLEncoding.EncodeToString(claims) + ".Zml4dHVyZQ"
	oauth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tokenCalls.Add(1)
		if err := r.ParseForm(); err != nil {
			t.Error(err)
		}
		parts := strings.Split(r.Form.Get("assertion"), ".")
		if len(parts) != 3 {
			t.Error("caller token request did not use a service-account assertion")
		} else {
			raw, err := base64.RawURLEncoding.DecodeString(parts[1])
			var claims map[string]any
			if err != nil || json.Unmarshal(raw, &claims) != nil || claims["target_audience"] != private.URL {
				t.Error("production client did not pin the requested token audience")
			}
		}
		w.Header().Set("Content-Type", "application/json")
		if denyToken.Load() {
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, `{"error":"access_denied","error_description":"fixture caller token denied"}`)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"id_token": token})
	}))
	defer oauth.Close()
	directory := t.TempDir()
	credentials, _ := json.Marshal(map[string]string{
		"type": "service_account", "client_email": "fixture@aggro-local.iam.gserviceaccount.com",
		"private_key": string(privatePEM), "private_key_id": "fixture", "token_uri": oauth.URL,
	})
	credentialsFile := filepath.Join(directory, "synthetic-credentials.json")
	if err := os.WriteFile(credentialsFile, credentials, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", credentialsFile)
	trustedCA := filepath.Join(directory, "trusted-ca.pem")
	if err := os.WriteFile(trustedCA, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: private.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Unrelated fixture CA"}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	unrelatedDER, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	untrustedCA := filepath.Join(directory, "unrelated-ca.pem")
	if err := os.WriteFile(untrustedCA, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: unrelatedDER}), 0600); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"trusted", "untrusted-ca", "caller-token-denied"} {
		t.Run(mode, func(t *testing.T) {
			privateCalls.Store(0)
			tokenCalls.Store(0)
			denyToken.Store(mode == "caller-token-denied")
			caFile := trustedCA
			if mode == "untrusted-ca" {
				caFile = untrustedCA
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			client, err := NewClient(ctx, private.URL, private.URL, caFile)
			var response []byte
			if err == nil {
				defer client.http.CloseIdleConnections()
				response, err = client.Call(ctx, "/transactions/submit", map[string]string{"bodyHash": "fixture"})
			}
			if mode == "trusted" {
				if err != nil || string(response) != `{"txHash":"fixture"}` || privateCalls.Load() != 1 || tokenCalls.Load() != 1 {
					t.Fatal("configured production caller did not reach its trusted endpoint", err, privateCalls.Load(), tokenCalls.Load())
				}
			} else {
				if err == nil || response != nil || privateCalls.Load() != 0 || tokenCalls.Load() == 0 {
					t.Fatal("trust/auth failure reached private authorization or skipped caller auth", err, privateCalls.Load(), tokenCalls.Load())
				}
				if mode == "untrusted-ca" {
					var certificateError *tls.CertificateVerificationError
					if !errors.As(err, &certificateError) {
						t.Fatal("request failed before exercising configured CA trust", err)
					}
				} else if !strings.Contains(err.Error(), "access_denied") {
					t.Fatal("request failed for a cause other than caller token denial", err)
				}
			}
		})
	}
}

func TestPrivateClientAuthTLSAndTransportFailuresFailClosed(t *testing.T) {
	for _, mode := range []string{"token-unavailable", "untrusted-ca", "caller-denied", "authorizer-unavailable", "invalid-response", "oversized-response", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != http.MethodPost || r.URL.Path != "/transactions/submit" {
					t.Error("unexpected private operation", r.Method, r.URL.Path)
				}
				switch mode {
				case "caller-denied":
					w.WriteHeader(http.StatusForbidden)
					io.WriteString(w, `{"error":"Private caller is not authorized."}`)
				case "authorizer-unavailable":
					w.WriteHeader(http.StatusServiceUnavailable)
					io.WriteString(w, `{"error":"Fee authorization unavailable."}`)
				case "oversized-response":
					io.WriteString(w, `{"data":"`+strings.Repeat("x", 500001)+`"}`)
				default:
					io.WriteString(w, "invalid JSON")
				}
			}))
			defer server.Close()
			httpClient := server.Client()
			defer httpClient.CloseIdleConnections()
			switch mode {
			case "token-unavailable":
				httpClient.Transport = &oauth2.Transport{Base: httpClient.Transport, Source: failedTokenSource{}}
			case "untrusted-ca":
				httpClient.Transport = &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}
			}
			client := &Client{origin: server.URL, http: httpClient}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if mode == "cancelled" {
				cancel()
			}
			response, err := client.Call(ctx, "/transactions/submit", map[string]string{"bodyHash": "fixture"})
			if err == nil || response != nil {
				t.Fatal("private failure returned a successful authorization", string(response), err)
			}
			if mode == "token-unavailable" || mode == "untrusted-ca" || mode == "cancelled" {
				if calls.Load() != 0 {
					t.Fatal("failed trust boundary reached the private operation", calls.Load())
				}
			} else if calls.Load() != 1 {
				t.Fatal("private failure was retried or redirected", calls.Load())
			}
			if mode == "caller-denied" || mode == "authorizer-unavailable" {
				var remote *RemoteError
				if !errors.As(err, &remote) || (mode == "caller-denied" && remote.Status != 403) || (mode == "authorizer-unavailable" && remote.Status != 503) {
					t.Fatal("private failure status lost", err)
				}
			}
		})
	}
}

type failedTokenSource struct{}

func (failedTokenSource) Token() (*oauth2.Token, error) {
	return nil, errors.New("fixture caller token unavailable")
}

func TestKMSDenialOutageAndCancellationNeverReturnWitness(t *testing.T) {
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{19}, 32))
	for _, status := range []int{http.StatusForbidden, http.StatusTooManyRequests, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			calls := 0
			signer := &KMSSigner{resource: "fixture", public: key.Public().(ed25519.PublicKey), client: &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
				calls++
				return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{"error":"fixture KMS unavailable"}`))}, nil
			})}}
			pub, witness, err := signer.Sign(context.Background(), bytes.Repeat([]byte{42}, 32))
			if err == nil || pub != nil || witness != nil || calls != 1 {
				t.Fatal("KMS failure authorized a body or retried", err, calls)
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	signer := &KMSSigner{resource: "fixture", public: key.Public().(ed25519.PublicKey), client: &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		return nil, r.Context().Err()
	})}}
	pub, witness, err := signer.Sign(ctx, bytes.Repeat([]byte{42}, 32))
	if !errors.Is(err, context.Canceled) || pub != nil || witness != nil {
		t.Fatal("cancelled KMS request returned an authorization", err)
	}
}
