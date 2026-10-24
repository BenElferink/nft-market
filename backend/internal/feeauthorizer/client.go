package feeauthorizer

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"golang.org/x/oauth2"
	"google.golang.org/api/idtoken"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Caller exposes named operations, never a general signing or arbitrary URL API.
type Caller interface {
	Call(context.Context, string, any) (json.RawMessage, error)
}
type Client struct {
	origin string
	http   *http.Client
}
type RemoteError struct {
	Status  int
	Message string
}

func (e *RemoteError) Error() string { return e.Message }

var operations = map[string]bool{"/loyalty/challenge": true, "/loyalty/verify": true, "/loyalty/summary": true, "/loyalty/quote": true, "/loyalty/holder/challenge": true, "/loyalty/holder/verify": true, "/transactions/prepare": true, "/transactions/validate": true, "/transactions/submit": true, "/registry/validate": true, "/registry/submit": true}

func NewClient(ctx context.Context, origin, audience, caFile string) (*Client, error) {
	u, e := url.Parse(origin)
	if e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || audience == "" || caFile == "" {
		return nil, errors.New("invalid private authorizer endpoint")
	}
	raw, e := os.ReadFile(caFile)
	if e != nil {
		return nil, e
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(raw) {
		return nil, errors.New("invalid authorizer TLS CA")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots}
	transport.ResponseHeaderTimeout = 25 * time.Second
	base := &http.Client{Transport: transport, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	source, e := idtoken.NewTokenSource(ctx, audience)
	if e != nil {
		return nil, e
	}
	authenticated := &http.Client{Transport: &oauth2.Transport{Base: transport, Source: source}, Timeout: base.Timeout, CheckRedirect: base.CheckRedirect}
	return &Client{strings.TrimSuffix(origin, "/"), authenticated}, nil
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
