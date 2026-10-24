package feeauthorizer

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/benelferink/nft-market/backend/internal/provider"
	"golang.org/x/oauth2"
)

// Caller exposes named operations, never a general signing or arbitrary URL API.
type Caller interface {
	Call(context.Context, string, any) (json.RawMessage, error)
}
type Client struct {
	origin    string
	http      *http.Client
	transport *http.Transport
}
type RemoteError struct {
	Status  int
	Message string
}

func (e *RemoteError) Error() string { return e.Message }

var operations = map[string]bool{"/loyalty/challenge": true, "/loyalty/verify": true, "/loyalty/summary": true, "/loyalty/quote": true, "/loyalty/holder/challenge": true, "/loyalty/holder/verify": true, "/transactions/prepare": true, "/transactions/validate": true, "/transactions/submit": true, "/registry/validate": true, "/registry/submit": true}

// NewClient preserves the existing application-TLS/custom-CA constructor.
func NewClient(ctx context.Context, origin, audience, caFile string) (*Client, error) {
	return NewConfiguredClient(ctx, Settings{URL: origin, Audience: audience, CAFile: caFile, Transport: ApplicationTLS})
}

func NewConfiguredClient(ctx context.Context, settings Settings) (*Client, error) {
	return newConfiguredClient(ctx, settings, defaultClientDependencies())
}

func newConfiguredClient(ctx context.Context, settings Settings, dependencies clientDependencies) (*Client, error) {
	if settings.KMSVersion != "" || settings.TLSCert != "" || settings.TLSKey != "" {
		return nil, errors.New("authorizer API client cannot configure signing or serving keys")
	}
	u, err := settings.endpoint()
	if err != nil {
		return nil, err
	}
	var roots *x509.CertPool
	switch settings.Transport {
	case ApplicationTLS:
		if settings.CAFile == "" {
			return nil, errors.New("application authorizer TLS requires its explicit CA")
		}
		raw, err := os.ReadFile(settings.CAFile)
		if err != nil {
			return nil, errors.New("authorizer TLS CA is unavailable")
		}
		roots = x509.NewCertPool()
		if !roots.AppendCertsFromPEM(raw) {
			return nil, errors.New("invalid authorizer TLS CA")
		}
	case CloudRunPlatformTLS:
		if settings.CAFile != "" || settings.TLSCert != "" || settings.TLSKey != "" || !serviceAccountEmail.MatchString(settings.CallerEmail) {
			return nil, errors.New("platform authorizer requires its exact caller and verified system TLS without application keys")
		}
		roots, err = dependencies.systemRoots()
		if err != nil || roots == nil {
			return nil, errors.New("authorizer system TLS roots are unavailable")
		}
	default:
		return nil, errors.New("unsupported fee authorizer transport")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialTLSContext = nil
	transport.DialTLS = nil
	transport.TLSClientConfig = configuredTLS(roots, u.Hostname())
	transport.ResponseHeaderTimeout = 25 * time.Second
	transport.TLSHandshakeTimeout = 5 * time.Second
	transport.MaxConnsPerHost = 4
	transport.MaxIdleConnsPerHost = 2
	transport.IdleConnTimeout = 60 * time.Second
	var base http.RoundTripper = transport
	if settings.Transport == CloudRunPlatformTLS {
		transport.DialContext = privateAuthorizerDial(u.Host, dependencies)
		base = platformAuthorizationTransport{base: transport}
	}
	source, err := dependencies.tokenSource(ctx, settings.Audience)
	if err != nil {
		transport.CloseIdleConnections()
		return nil, err
	}
	authenticated := &http.Client{Transport: &oauth2.Transport{Base: base, Source: source}, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &Client{origin: settings.URL, http: authenticated, transport: transport}, nil
}

func (c *Client) Close() error {
	if c.transport != nil {
		c.transport.CloseIdleConnections()
	}
	return nil
}
func (c *Client) Call(ctx context.Context, path string, payload any) (json.RawMessage, error) {
	if !operations[path] {
		return nil, errors.New("unsupported private authorizer operation")
	}
	body, e := json.Marshal(payload)
	if e != nil {
		return nil, e
	}
	if len(body) > 360000 {
		return nil, errors.New("authorizer request exceeds its limit")
	}
	r, e := http.NewRequestWithContext(ctx, "POST", c.origin+path, bytes.NewReader(body))
	if e != nil {
		return nil, e
	}
	r.Header.Set("Content-Type", "application/json")
	response, e := c.http.Do(r)
	if e != nil {
		return nil, e
	}
	defer response.Body.Close()
	raw, e := io.ReadAll(io.LimitReader(response.Body, 500001))
	if e != nil || len(raw) > 500000 || !json.Valid(raw) {
		return nil, errors.New("invalid authorizer response")
	}
	if response.StatusCode == http.StatusTooManyRequests {
		retry := 1
		if values := response.Header.Values("Retry-After"); len(values) == 1 {
			if seconds, err := strconv.Atoi(values[0]); err == nil && seconds >= 1 && seconds <= 60 {
				retry = seconds
			}
		}
		return nil, provider.AdmissionError{RetryAfter: time.Duration(retry) * time.Second}
	}
	if response.StatusCode != 200 {
		var b struct {
			Error string `json:"error"`
		}
		json.Unmarshal(raw, &b)
		if b.Error == "" {
			b.Error = "Fee authorization unavailable."
		}
		return nil, &RemoteError{response.StatusCode, b.Error}
	}
	return raw, nil
}
