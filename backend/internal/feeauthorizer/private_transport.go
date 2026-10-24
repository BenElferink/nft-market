package feeauthorizer

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"time"

	"golang.org/x/oauth2"
	"google.golang.org/api/idtoken"
)

// This prefix is the reviewed Private Google Access route, not an arbitrary
// private-address allowlist. A public/mixed answer fails before any request write.
var authorizerPrivateRange = netip.MustParsePrefix("199.36.153.8/30")

type clientDependencies struct {
	tokenSource func(context.Context, string) (oauth2.TokenSource, error)
	lookupIP    func(context.Context, string, string) ([]netip.Addr, error)
	dial        func(context.Context, string, string) (net.Conn, error)
	systemRoots func() (*x509.CertPool, error)
}

func defaultClientDependencies() clientDependencies {
	return clientDependencies{
		tokenSource: func(ctx context.Context, audience string) (oauth2.TokenSource, error) {
			return idtoken.NewTokenSource(ctx, audience)
		},
		lookupIP:    net.DefaultResolver.LookupNetIP,
		dial:        (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		systemRoots: x509.SystemCertPool,
	}
}

func privateAuthorizerDial(host string, dependencies clientDependencies) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		if network != "tcp" || address != net.JoinHostPort(host, "443") {
			return nil, errors.New("private authorizer refused a different network target")
		}
		bound, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		addresses, err := dependencies.lookupIP(bound, "ip", host)
		if err != nil || len(addresses) == 0 || len(addresses) > 4 {
			return nil, errors.New("private authorizer DNS route is unavailable")
		}
		seen := map[netip.Addr]bool{}
		for _, ip := range addresses {
			// Reject mapped IPv6 too; the canonical exact-host record has four A
			// answers and no alternate family or public endpoint fallback.
			if !ip.Is4() || !authorizerPrivateRange.Contains(ip) || seen[ip] {
				return nil, errors.New("private authorizer DNS route differs from reviewed Private Google Access")
			}
			seen[ip] = true
		}
		for _, ip := range addresses {
			connection, err := dependencies.dial(bound, "tcp", net.JoinHostPort(ip.String(), "443"))
			if err == nil {
				return connection, nil
			}
			if bound.Err() != nil {
				break
			}
		}
		return nil, errors.New("private authorizer network route is unavailable")
	}
}

// Cloud Run validates X-Serverless-Authorization and removes its signature. The
// independent application validator needs the original Authorization token.
// Neither header is copied from the public caller; the API's ADC supplies both.
type platformAuthorizationTransport struct{ base *http.Transport }

func (t platformAuthorizationTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	copy := request.Clone(request.Context())
	copy.Header.Set("X-Serverless-Authorization", copy.Header.Get("Authorization"))
	return t.base.RoundTrip(copy)
}

func configuredTLS(roots *x509.CertPool, hostname string) *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, ServerName: hostname}
}
