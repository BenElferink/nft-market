package broker

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/serviceauth"
)

// This test exercises NewClient's actual transport, certificates, role check and
// redirect policy against loopback only. No provider or transaction is contacted.
func TestPrivateBrokerTLSClientAndRedirectRefusal(t *testing.T) {
	key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, e := x509.CreateCertificate(rand.Reader, ca, ca, &key.PublicKey, key)
	if e != nil {
		t.Fatal(e)
	}
	ca, e = x509.ParseCertificate(der)
	if e != nil {
		t.Fatal(e)
	}
	dir := t.TempDir()
	caPath := filepath.Join(dir, "ca.pem")
	if e = os.WriteFile(caPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); e != nil {
		t.Fatal(e)
	}
	credentials := func(role serviceauth.Role) serviceauth.Credentials {
		t.Helper()
		k, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if e != nil {
			t.Fatal(e)
		}
		uri, _ := url.Parse(role.URI())
		serial, e := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
		if e != nil {
			t.Fatal(e)
		}
		cert := &x509.Certificate{SerialNumber: serial, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), URIs: []*url.URL{uri}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")}, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth, x509.ExtKeyUsageServerAuth}}
		leaf, e := x509.CreateCertificate(rand.Reader, cert, ca, &k.PublicKey, key)
		if e != nil {
			t.Fatal(e)
		}
		rawKey, e := x509.MarshalPKCS8PrivateKey(k)
		if e != nil {
			t.Fatal(e)
		}
		out := serviceauth.Credentials{Role: role, CAFile: caPath, CertFile: filepath.Join(dir, string(role)+".pem"), KeyFile: filepath.Join(dir, string(role)+".key")}
		for path, data := range map[string][]byte{out.CertFile: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leaf}), out.KeyFile: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: rawKey})} {
			if e = os.WriteFile(path, data, 0600); e != nil {
				t.Fatal(e)
			}
		}
		return out
	}
	api := credentials(serviceauth.API)
	start := func(role serviceauth.Role, handler http.Handler) *httptest.Server {
		t.Helper()
		cfg, e := credentials(role).ServerTLS()
		if e != nil {
			t.Fatal(e)
		}
		s := httptest.NewUnstartedServer(handler)
		s.Config.ErrorLog = log.New(io.Discard, "", 0)
		s.TLS = cfg
		s.StartTLS()
		t.Cleanup(s.Close)
		return s
	}
	f := &fixtureProvider{}
	server := start(serviceauth.Broker, (&Server{Provider: f}).Handler())
	client, e := NewClient(server.URL, api)
	if e != nil {
		t.Fatal(e)
	}
	defer client.Close()
	if _, e = client.Protocol(context.Background()); e != nil {
		t.Fatal(e)
	}
	if f.calls != 1 {
		t.Fatal("provider not reached", f.calls)
	}
	wrong := start(serviceauth.Console, (&Server{Provider: f}).Handler())
	bad, e := NewClient(wrong.URL, api)
	if e != nil {
		t.Fatal(e)
	}
	defer bad.Close()
	if _, e = bad.Protocol(context.Background()); e == nil || f.calls != 1 {
		t.Fatal("wrong server role trusted", e)
	}
	redirect := start(serviceauth.Broker, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, server.URL+"/v1/protocol", http.StatusTemporaryRedirect)
	}))
	moved, e := NewClient(redirect.URL, api)
	if e != nil {
		t.Fatal(e)
	}
	defer moved.Close()
	if _, e = moved.Protocol(context.Background()); e == nil || f.calls != 1 {
		t.Fatal("redirect followed", e)
	}
	for _, role := range []serviceauth.Role{serviceauth.Console, serviceauth.Broker} {
		if _, e = NewClient(server.URL, credentials(role)); e == nil {
			t.Fatal("client role accepted", role)
		}
	}
}
