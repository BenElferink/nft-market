package feeauthorizer

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/benelferink/nft-market/backend/internal/serviceauth"
)

// NewMutualTLSClient authenticates the exact API and authorizer identities.
// Origins are fixed at startup; proxies and redirects cannot move requests.
func NewMutualTLSClient(origin string, credentials serviceauth.Credentials) (*Client, error) {
	u, err := privateOrigin(origin)
	if err != nil {
		return nil, err
	}
	if credentials.Role != serviceauth.API {
		return nil, errors.New("authorizer client requires API service identity")
	}
	tlsConfig, err := credentials.ClientTLS(u.Hostname(), serviceauth.Authorizer)
	if err != nil {
		return nil, err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialTLS = nil
	transport.DialTLSContext = nil
	transport.TLSClientConfig = tlsConfig
	transport.ResponseHeaderTimeout = 25 * time.Second
	transport.TLSHandshakeTimeout = 5 * time.Second
	transport.MaxConnsPerHost = 4
	transport.MaxIdleConnsPerHost = 2
	transport.IdleConnTimeout = 60 * time.Second
	client := &http.Client{Transport: transport, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &Client{origin: origin, http: client, transport: transport}, nil
}

func privateOrigin(origin string) (*url.URL, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.Path != "" || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(origin, "#") {
		return nil, errors.New("private service requires an exact HTTPS origin")
	}
	return u, nil
}

func (s *Server) authorizeRequest(r *http.Request) error {
	role, err := serviceauth.Identity(r.TLS)
	if err != nil || role != serviceauth.API {
		return errors.New("private caller is not the API service")
	}
	return nil
}
