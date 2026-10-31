package feeauthorizer

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/serviceauth"
)

type tlsFixture struct {
	ca        *x509.Certificate
	key       ed25519.PrivateKey
	directory string
	serial    int64
}

func newTLSFixture(t *testing.T) *tlsFixture {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, ca, ca, pub, key)
	if err != nil {
		t.Fatal(err)
	}
	f := &tlsFixture{ca: ca, key: key, directory: t.TempDir(), serial: 1}
	if err = os.WriteFile(filepath.Join(f.directory, "ca.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	return f
}
func (f *tlsFixture) credentials(t *testing.T, role serviceauth.Role) serviceauth.Credentials {
	t.Helper()
	f.serial++
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	identity, _ := url.Parse(role.URI())
	leaf := &x509.Certificate{SerialNumber: big.NewInt(f.serial), DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, URIs: []*url.URL{identity}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth}, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, leaf, f.ca, pub, f.key)
	if err != nil {
		t.Fatal(err)
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certFile := filepath.Join(f.directory, string(role)+".pem")
	keyFile := filepath.Join(f.directory, string(role)+".key")
	for path, body := range map[string][]byte{certFile: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), keyFile: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private})} {
		if err = os.WriteFile(path, body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return serviceauth.Credentials{CAFile: filepath.Join(f.directory, "ca.pem"), CertFile: certFile, KeyFile: keyFile, Role: role}
}
func (f *tlsFixture) server(t *testing.T, s *Server, handler http.Handler, role serviceauth.Role) *httptest.Server {
	t.Helper()
	credentials := f.credentials(t, role)
	config, err := credentials.ServerTLS()
	if err != nil {
		t.Fatal(err)
	}
	peer := httptest.NewUnstartedServer(handler)
	peer.TLS = config
	s.Origin = "https://" + peer.Listener.Addr().String()
	peer.StartTLS()
	t.Cleanup(peer.Close)
	return peer
}
func privateTLSClient(t *testing.T, s *Server, handler http.Handler) (*Client, *httptest.Server) {
	t.Helper()
	f := newTLSFixture(t)
	peer := f.server(t, s, handler, serviceauth.Authorizer)
	client, err := NewMutualTLSClient(peer.URL, f.credentials(t, serviceauth.API))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	return client, peer
}

func TestMutualTLSCryptographicRoleAdmissionPreservesIntent(t *testing.T) {
	for _, role := range []serviceauth.Role{serviceauth.API, serviceauth.Broker, serviceauth.Console} {
		t.Run(string(role), func(t *testing.T) {
			f := newTLSFixture(t)
			s := &Server{}
			var calls atomic.Int32
			intent := `{"bodyHash":"same-reviewed-hash","witnesses":"same-wallet-witnesses"}`
			peer := f.server(t, s, s.wrap(func(r *http.Request) (any, error) {
				calls.Add(1)
				raw, _ := io.ReadAll(r.Body)
				if string(raw) != intent || r.Header.Get("Authorization") != "" {
					t.Error("private boundary changed intent or added bearer identity")
				}
				return map[string]any{"txHash": "same-reviewed-hash", "pending": true}, nil
			}), serviceauth.Authorizer)
			credentials := f.credentials(t, role)
			tlsConfig, err := credentials.ClientTLS("127.0.0.1", serviceauth.Authorizer)
			if err != nil {
				t.Fatal(err)
			}
			transport := &http.Transport{TLSClientConfig: tlsConfig}
			defer transport.CloseIdleConnections()
			client := &Client{origin: peer.URL, http: &http.Client{Transport: transport, Timeout: 5 * time.Second}}
			result, err := client.Call(context.Background(), "/transactions/submit", json.RawMessage(intent))
			if role == serviceauth.API {
				if err != nil || !strings.Contains(string(result), `"pending":true`) || calls.Load() != 1 {
					t.Fatal("API intent failed", err, calls.Load())
				}
			} else if err == nil || result != nil || calls.Load() != 0 {
				t.Fatal("non-API certificate reached private operation", err, calls.Load())
			}
		})
	}
}

func TestMutualTLSClientRejectsPeerTrustFailureRedirectAndProxy(t *testing.T) {
	for _, failure := range []string{"valid", "untrusted-ca", "wrong-peer-role", "hostname", "redirect", "proxy-configured", "cancelled"} {
		t.Run(failure, func(t *testing.T) {
			var calls, fallback atomic.Int32
			alternate := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { fallback.Add(1) }))
			defer alternate.Close()
			if failure == "proxy-configured" {
				t.Setenv("HTTPS_PROXY", alternate.URL)
				t.Setenv("HTTP_PROXY", alternate.URL)
			}
			f := newTLSFixture(t)
			s := &Server{}
			peerRole := serviceauth.Authorizer
			if failure == "wrong-peer-role" {
				peerRole = serviceauth.Broker
			}
			var handler http.Handler = s.wrap(func(*http.Request) (any, error) { calls.Add(1); return map[string]bool{"ok": true}, nil })
			if failure == "redirect" {
				handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls.Add(1)
					w.Header().Set("Location", alternate.URL)
					w.WriteHeader(http.StatusTemporaryRedirect)
					io.WriteString(w, `{"error":"redirect refused"}`)
				})
			}
			peer := f.server(t, s, handler, peerRole)
			credentials := f.credentials(t, serviceauth.API)
			if failure == "untrusted-ca" {
				credentials.CAFile = newTLSFixture(t).credentials(t, serviceauth.API).CAFile
			}
			client, err := NewMutualTLSClient(peer.URL, credentials)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			if failure == "hostname" {
				client.transport.TLSClientConfig.ServerName = "wrong.internal"
			}
			if client.transport.Proxy != nil || client.transport.TLSClientConfig.InsecureSkipVerify || client.transport.TLSClientConfig.MinVersion != tls.VersionTLS13 {
				t.Fatal("mTLS trust contract lost")
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if failure == "cancelled" {
				cancel()
			}
			result, err := client.Call(ctx, "/transactions/submit", json.RawMessage(`{"bodyHash":"unchanged"}`))
			if failure == "valid" || failure == "proxy-configured" {
				if err != nil || result == nil || calls.Load() != 1 {
					t.Fatal("qualified private request failed", err, calls.Load())
				}
			} else {
				if err == nil || result != nil {
					t.Fatal("failed trust returned authority", err)
				}
				expected := int32(0)
				if failure == "redirect" {
					expected = 1
				}
				if calls.Load() != expected {
					t.Fatal("failed trust reached operation or replayed request", calls.Load())
				}
			}
			if fallback.Load() != 0 {
				t.Fatal("proxy or redirect received private intent")
			}
		})
	}
}
