package serviceauth

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"log"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"
)

type testCA struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	path string
}

func newCA(t *testing.T) testCA {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "private test CA"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	return testCA{cert, key, path}
}

func (ca testCA) credentials(t *testing.T, role Role, identities ...string) Credentials {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		t.Fatal(err)
	}
	if identities == nil {
		identities = []string{role.URI()}
	}
	var uris []*url.URL
	for _, identity := range identities {
		u, err := url.Parse(identity)
		if err != nil {
			t.Fatal(err)
		}
		uris = append(uris, u)
	}
	template := &x509.Certificate{SerialNumber: serial, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), DNSNames: []string{"broker.internal"}, URIs: uris, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	c := Credentials{CAFile: ca.path, CertFile: filepath.Join(dir, "cert.pem"), KeyFile: filepath.Join(dir, "key.pem"), Role: role}
	for path, data := range map[string][]byte{c.CertFile: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), c.KeyFile: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})} {
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return c
}

func TestPrivateServiceTLSAndOperationAuthorization(t *testing.T) {
	ca := newCA(t)
	serverTLS, err := ca.credentials(t, Broker).ServerTLS()
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/read", Allow(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }), API, Authorizer))
	mux.Handle("/submit", Allow(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }), Authorizer))
	server := httptest.NewUnstartedServer(mux)
	server.TLS = serverTLS
	server.Config.ErrorLog = log.New(io.Discard, "", 0)
	server.StartTLS()
	defer server.Close()
	for _, tc := range []struct {
		name               string
		role               Role
		peer               Role
		host               string
		path               string
		status             int
		untrusted, missing bool
	}{
		{"API reads", API, Broker, "broker.internal", "/read", 204, false, false},
		{"API cannot submit", API, Broker, "broker.internal", "/submit", 403, false, false},
		{"authorizer submits", Authorizer, Broker, "broker.internal", "/submit", 204, false, false},
		{"broker denied", Broker, Broker, "broker.internal", "/read", 403, false, false},
		{"wrong peer", API, Authorizer, "broker.internal", "/read", 0, false, false},
		{"wrong hostname", API, Broker, "other.internal", "/read", 0, false, false},
		{"untrusted caller", API, Broker, "broker.internal", "/read", 0, true, false},
		{"missing caller", API, Broker, "broker.internal", "/read", 0, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			creds := ca.credentials(t, tc.role)
			if tc.untrusted {
				creds = newCA(t).credentials(t, tc.role)
				creds.CAFile = ca.path
			}
			cfg, err := creds.ClientTLS(tc.host, tc.peer)
			if err != nil {
				t.Fatal(err)
			}
			if tc.missing {
				cfg.Certificates = nil
			}
			transport := &http.Transport{TLSClientConfig: cfg}
			defer transport.CloseIdleConnections()
			client := &http.Client{Transport: transport, Timeout: 3 * time.Second}
			response, err := client.Get(server.URL + tc.path)
			if tc.status == 0 {
				if err == nil {
					response.Body.Close()
					t.Fatal("TLS identity unexpectedly accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			if response.StatusCode != tc.status {
				t.Fatalf("status=%d want=%d", response.StatusCode, tc.status)
			}
		})
	}
}

func TestAmbiguousAndUnverifiedIdentitiesFailClosed(t *testing.T) {
	ca := newCA(t)
	for _, uris := range [][]string{{API.URI(), Authorizer.URI()}, {"spiffe://aggro.internal/api/"}, {"spiffe://aggro.internal/api?admin=true"}, {"spiffe://other.internal/api"}, {}} {
		creds := ca.credentials(t, API, uris...)
		if _, err := creds.ServerTLS(); err == nil {
			t.Fatalf("accepted identities %v", uris)
		}
	}
	u, _ := url.Parse(API.URI())
	for _, state := range []*tls.ConnectionState{nil, {}, {PeerCertificates: []*x509.Certificate{{URIs: []*url.URL{u}}}}} {
		if _, err := Identity(state); err == nil {
			t.Fatal("accepted unverified identity")
		}
	}
}

func TestRetiredConsoleIdentityIsRefused(t *testing.T) {
	const console = "spiffe://aggro.internal/console"
	u, err := url.Parse(console)
	if err != nil {
		t.Fatal(err)
	}
	leaf := &x509.Certificate{URIs: []*url.URL{u}}
	state := &tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}, VerifiedChains: [][]*x509.Certificate{{leaf}}}
	if role, err := Identity(state); err == nil || role != "" {
		t.Fatalf("accepted retired console identity: %q", role)
	}
	if Role("console").valid() {
		t.Fatal("console role is valid")
	}
	creds := newCA(t).credentials(t, Role("console"), console)
	if _, err := creds.ServerTLS(); err == nil {
		t.Fatal("console credentials accepted")
	}
}
