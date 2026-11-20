package main

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/serviceauth"
)

func TestOfflineMaterialAuthenticatesExactServiceAndHostname(t *testing.T) {
	base := t.TempDir()
	ca := filepath.Join(base, "ca")
	now := time.Now().UTC()
	if err := createCA(ca, now); err != nil {
		t.Fatal(err)
	}
	creds := map[serviceauth.Role]serviceauth.Credentials{}
	for _, role := range []serviceauth.Role{serviceauth.API, serviceauth.Authorizer, serviceauth.Broker} {
		dir := filepath.Join(base, string(role))
		if err := createLeaf(ca, dir, role, []string{string(role) + ".internal"}, 30, now); err != nil {
			t.Fatal(err)
		}
		creds[role] = serviceauth.Credentials{Role: role, CAFile: filepath.Join(dir, "ca.crt"), CertFile: filepath.Join(dir, "service.crt"), KeyFile: filepath.Join(dir, "service.key")}
		for _, name := range []string{"", "ca.crt", "service.crt", "service.key"} {
			info, err := os.Stat(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			want := os.FileMode(0600)
			if name == "" {
				want = 0700
			}
			if info.Mode().Perm() != want {
				t.Fatalf("insecure permissions: %s %o", name, info.Mode().Perm())
			}
		}
		pair, err := tls.LoadX509KeyPair(creds[role].CertFile, creds[role].KeyFile)
		if err != nil {
			t.Fatal(err)
		}
		cert, err := x509.ParseCertificate(pair.Certificate[0])
		if err != nil {
			t.Fatal(err)
		}
		if len(cert.URIs) != 1 || cert.URIs[0].String() != role.URI() || cert.IsCA || cert.NotAfter.Sub(cert.NotBefore) > 30*24*time.Hour {
			t.Fatal("incorrect leaf identity/lifetime")
		}
		if cert.VerifyHostname(string(role)+".internal") != nil || cert.VerifyHostname("other.internal") == nil {
			t.Fatal("hostname binding failed")
		}
	}
	serverTLS, err := creds[serviceauth.Authorizer].ServerTLS()
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(serviceauth.Allow(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }), serviceauth.API))
	server.TLS = serverTLS
	server.StartTLS()
	defer server.Close()
	for _, role := range []serviceauth.Role{serviceauth.API, serviceauth.Broker} {
		cfg, err := creds[role].ClientTLS("authorizer.internal", serviceauth.Authorizer)
		if err != nil {
			t.Fatal(err)
		}
		tr := &http.Transport{TLSClientConfig: cfg}
		client := &http.Client{Transport: tr, Timeout: time.Second}
		resp, err := client.Get(server.URL)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		tr.CloseIdleConnections()
		want := 403
		if role == serviceauth.API {
			want = 204
		}
		if resp.StatusCode != want {
			t.Fatalf("role %s status=%d", role, resp.StatusCode)
		}
	}
	cfg, err := creds[serviceauth.API].ClientTLS("wrong.internal", serviceauth.Authorizer)
	if err != nil {
		t.Fatal(err)
	}
	tr := &http.Transport{TLSClientConfig: cfg}
	defer tr.CloseIdleConnections()
	if resp, err := (&http.Client{Transport: tr, Timeout: time.Second}).Get(server.URL); err == nil {
		resp.Body.Close()
		t.Fatal("wrong hostname authenticated")
	}
}
func TestOfflineHelperNeverOverwritesAndRefusesAmbiguousIdentities(t *testing.T) {
	base := t.TempDir()
	ca := filepath.Join(base, "ca")
	now := time.Now().UTC()
	if err := createCA(ca, now); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(ca, "ca.key"))
	if err != nil {
		t.Fatal(err)
	}
	if createCA(ca, now) == nil {
		t.Fatal("existing CA overwritten")
	}
	after, _ := os.ReadFile(filepath.Join(ca, "ca.key"))
	if string(before) != string(after) {
		t.Fatal("CA key changed")
	}
	for _, names := range [][]string{{"*.internal"}, {"authorizer.internal", "authorizer.internal"}, {"127.0.0.1"}, {""}, {"authorizer.internal/path"}, {"authorizer.internal."}} {
		if createLeaf(ca, filepath.Join(base, "leaf"), serviceauth.Authorizer, names, 30, now) == nil {
			t.Fatalf("bad DNS accepted: %v", names)
		}
	}
	for _, days := range []int{0, 31} {
		if createLeaf(ca, filepath.Join(base, "leaf"), serviceauth.API, []string{"api.internal"}, days, now) == nil {
			t.Fatal("invalid lifetime accepted")
		}
	}
	if createLeaf(ca, filepath.Join(base, "leaf"), serviceauth.Role("console"), []string{"console.internal"}, 30, now) == nil {
		t.Fatal("retired console role accepted")
	}
	if createLeaf(ca, filepath.Join(base, "leaf"), serviceauth.Role("api/other"), []string{"api.internal"}, 30, now) == nil {
		t.Fatal("unknown role accepted")
	}
	if createLeaf(ca, filepath.Join(base, "leaf"), serviceauth.API, []string{"api.internal"}, 30, now.Add(350*24*time.Hour)) == nil {
		t.Fatal("leaf exceeds CA lifetime")
	}
	if createCA("relative", now) == nil {
		t.Fatal("relative output accepted")
	}
}
