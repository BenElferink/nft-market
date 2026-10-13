package provider

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/config"
)

type failingTransport struct{ err error }

func (f failingTransport) RoundTrip(*http.Request) (*http.Response, error) { return nil, f.err }

func TestTransportDiagnosticsNeverExposeProviderIdentity(t *testing.T) {
	secret := "private-token-provider-name"
	for _, tc := range []struct {
		category string
		err      error
	}{
		{"dns", &net.DNSError{Name: secret, Err: secret}},
		{"tls", &tls.CertificateVerificationError{Err: x509.HostnameError{Host: secret}}},
		{"tls", tls.RecordHeaderError{Msg: secret}},
		{"connect", &net.OpError{Op: "dial", Net: "tcp", Err: errors.New(secret)}},
		{"timeout", context.DeadlineExceeded},
		{"canceled", context.Canceled},
		{"transport", errors.New(secret)},
	} {
		t.Run(tc.category, func(t *testing.T) {
			c := New(config.Config{})
			c.HTTP = &http.Client{Transport: failingTransport{err: tc.err}}
			var out any
			err := c.Request(context.Background(), "GET", "https://"+secret+".example/data", secret, nil, &out, 1024)
			if err == nil || err.Error() != "upstream connection failed ("+tc.category+")" || strings.Contains(err.Error(), secret) {
				t.Fatalf("unsafe or missing diagnosis %v", err)
			}
			var transport transportError
			if !errors.As(err, &transport) {
				t.Fatal("transport class lost")
			}
			var original *url.Error
			if !errors.As(err, &original) {
				t.Fatal("cause unavailable for internal classification")
			}
		})
	}
}
