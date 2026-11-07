package feeauthorizer

import (
	"crypto/tls"
	"crypto/x509"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/serviceauth"
)

func TestMutualTLSAuthorizerContextAndCaller(t *testing.T) {
	s := &Server{Origin: "https://authorizer.internal:8443"}
	for _, tc := range []struct {
		name, identity, header, value string
		verified, want                bool
	}{
		{"API", serviceauth.API.URI(), "", "", true, true},
		{"broker denied", serviceauth.Broker.URI(), "", "", true, false},
		{"console denied", serviceauth.Console.URI(), "", "", true, false},
		{"unverified API denied", serviceauth.API.URI(), "", "", false, false},
		{"bearer cannot override", serviceauth.API.URI(), "Authorization", "Bearer synthetic", true, false},
		{"browser origin denied", serviceauth.API.URI(), "Origin", "https://aggro.pro", true, false},
		{"forwarded identity denied", serviceauth.API.URI(), "X-Forwarded-Host", "authorizer.internal:8443", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", s.Origin+"/loyalty/challenge", nil)
			u, _ := url.Parse(tc.identity)
			leaf := &x509.Certificate{URIs: []*url.URL{u}}
			r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}}
			if tc.verified {
				r.TLS.VerifiedChains = [][]*x509.Certificate{{leaf}}
			}
			if tc.header != "" {
				r.Header.Set(tc.header, tc.value)
			}
			ok := s.privateContext(r) == nil && s.authorizeRequest(r) == nil
			if ok != tc.want {
				t.Fatalf("authorized=%v want=%v", ok, tc.want)
			}
		})
	}
	r := httptest.NewRequest("POST", "https://wrong.internal/loyalty/challenge", nil)
	if s.privateContext(r) == nil {
		t.Fatal("wrong origin accepted")
	}
}

func TestMutualTLSAuthorizerRejectsEndpointAndRoleConfusion(t *testing.T) {
	for _, origin := range []string{"https://:8443", "http://authorizer.internal", "https://user:password@authorizer.internal", "https://authorizer.internal/path", "https://authorizer.internal?", "https://authorizer.internal#fragment", "https://authorizer.internal#"} {
		if _, err := privateOrigin(origin); err == nil {
			t.Fatalf("accepted %q", origin)
		}
	}
	if _, err := NewMutualTLSClient("https://authorizer.internal", serviceauth.Credentials{Role: serviceauth.Broker}); err == nil {
		t.Fatal("broker configured as API client")
	}
}
