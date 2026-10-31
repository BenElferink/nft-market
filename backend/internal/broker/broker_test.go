package broker

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/serviceauth"
)

type fixtureProvider struct {
	provider.Remote
	calls     int
	cbor      string
	err       error
	rows      []cardano.UTxO
	class     provider.AdmissionClass
	allowance int64
}

func (f *fixtureProvider) observe(ctx context.Context) {
	f.calls++
	f.class = provider.RemoteAdmissionClass(ctx)
	f.allowance = provider.PublicBudgetRemaining(ctx)
}
func (f *fixtureProvider) Protocol(ctx context.Context) (provider.Protocol, error) {
	f.observe(ctx)
	return provider.Protocol{}, f.err
}
func (f *fixtureProvider) Resolve(ctx context.Context, refs []cardano.Ref) ([]cardano.UTxO, error) {
	f.observe(ctx)
	return f.rows, f.err
}
func (f *fixtureProvider) Evaluate(ctx context.Context, raw string) ([]provider.Evaluation, error) {
	f.observe(ctx)
	f.cbor = raw
	return []provider.Evaluation{{Tag: "spend", Memory: "9007199254740993", CPU: "2"}}, f.err
}
func (f *fixtureProvider) Submit(ctx context.Context, raw string) (string, error) {
	f.observe(ctx)
	f.cbor = raw
	return strings.Repeat("a", 64), f.err
}
func (f *fixtureProvider) CanonicalPoint(ctx context.Context, p provider.Point) (bool, error) {
	f.observe(ctx)
	return false, f.err
}
func (f *fixtureProvider) Datum(ctx context.Context, hash string) (string, error) {
	f.observe(ctx)
	return "d8799f01ff", f.err
}

func identity(role serviceauth.Role) *tls.ConnectionState {
	u, _ := url.Parse(role.URI())
	leaf := &x509.Certificate{URIs: []*url.URL{u}}
	return &tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}, VerifiedChains: [][]*x509.Certificate{{leaf}}}
}
func request(role serviceauth.Role, op, body string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "https://broker.internal/v1/"+op, strings.NewReader(body))
	r.TLS = identity(role)
	r.Header.Set(allowanceHeader, "64")
	r.Header.Set(classHeader, strconv.Itoa(int(provider.AdmissionPublic)))
	return r
}
func perform(s *Server, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}

func TestBrokerRoleAndActivationBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name          string
		role          serviceauth.Role
		live          bool
		op            string
		status, calls int
	}{
		{"api-read", serviceauth.API, false, "protocol", 200, 1},
		{"authorizer-read", serviceauth.Authorizer, false, "protocol", 200, 1},
		{"console-denied", serviceauth.Console, true, "protocol", 403, 0},
		{"broker-not-client", serviceauth.Broker, true, "protocol", 403, 0},
		{"api-never-submit", serviceauth.API, true, "submit", 403, 0},
		{"authorizer-off", serviceauth.Authorizer, false, "submit", 403, 0},
		{"authorizer-live", serviceauth.Authorizer, true, "submit", 200, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fixtureProvider{}
			s := &Server{Provider: f, Activation: config.Activation{MarketIsLive: tc.live}, Network: "mainnet"}
			body := "{}"
			if tc.op == "submit" {
				body = `{"cbor":"8100"}`
			}
			w := perform(s, request(tc.role, tc.op, body))
			if w.Code != tc.status || f.calls != tc.calls {
				t.Fatalf("status %d calls %d: %s", w.Code, f.calls, w.Body.String())
			}
		})
	}
	for _, state := range []*tls.ConnectionState{nil, {}, {PeerCertificates: identity(serviceauth.API).PeerCertificates}} {
		f := &fixtureProvider{}
		r := request(serviceauth.API, "protocol", "{}")
		r.TLS = state
		if w := perform(&Server{Provider: f}, r); w.Code != 403 || f.calls != 0 {
			t.Fatal("unverified peer admitted")
		}
	}
}

func TestBrokerRejectsUnboundedAndGenericOperations(t *testing.T) {
	for _, tc := range []struct {
		op, body string
		status   int
	}{
		{"rpc", `{"method":"submitTransaction"}`, 404},
		{"request", `{"url":"https://provider.invalid"}`, 404},
		{"protocol", `{"url":"https://provider.invalid"}`, 400},
		{"protocol", `{} {}`, 400},
		{"protocol", strings.Repeat(" ", maxRequest) + "{}", 400},
		{"datum", `{"hash":"https://provider.invalid"}`, 400},
		{"script", `{"hash":"` + strings.Repeat("a", 64) + `"}`, 400},
		{"utxos", `{"address":"*","unit":""}`, 400},
		{"resolve", `{"refs":[]}`, 400},
		{"resolve", `{"refs":[{"txHash":"` + strings.Repeat("a", 64) + `","index":65536}]}`, 400},
		{"holder-snapshot", `{"refs":[],"history":[]}`, 400},
		{"canonical-point", `{"point":{"slot_no":0,"header_hash":"x"}}`, 400},
		{"evaluate", `{"cbor":"00ffx"}`, 400},
		{"evaluate", `{"cbor":"` + strings.Repeat("00", 16385) + `"}`, 400},
	} {
		t.Run(tc.op+strconv.Itoa(len(tc.body)), func(t *testing.T) {
			f := &fixtureProvider{}
			w := perform(&Server{Provider: f, Network: "mainnet"}, request(serviceauth.API, tc.op, tc.body))
			if w.Code != tc.status || f.calls != 0 {
				t.Fatalf("status%d calls%d: %s", w.Code, f.calls, w.Body.String())
			}
		})
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func localClient(s *Server, role serviceauth.Role) *Client {
	return &Client{origin: "https://broker.internal", role: role, http: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		r.TLS = identity(role)
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		return w.Result(), nil
	})}}
}
func TestTypedRoundTripPreservesExactValuesAndUnknownEmpty(t *testing.T) {
	raw := "9f1800ff" // noncanonical integer encoding remains byte-for-byte opaque here
	f := &fixtureProvider{}
	c := localClient(&Server{Provider: f}, serviceauth.API)
	evaluation, err := c.Evaluate(context.Background(), raw)
	if err != nil || f.cbor != raw || evaluation[0].Memory != "9007199254740993" {
		t.Fatalf("evaluation changed %v %s %v", evaluation, f.cbor, err)
	}
	ref := cardano.Ref{TxHash: strings.Repeat("b", 64), Index: 3}
	for _, rows := range [][]cardano.UTxO{nil, {}, {{Ref: ref, Address: "fixture", Lovelace: "9007199254740993", Assets: []cardano.Asset{}, Datum: "d8799f01ff", ReferenceScript: &cardano.Script{CBOR: "010203", Language: "PlutusV3"}}}} {
		f.rows = rows
		got, e := c.Resolve(context.Background(), []cardano.Ref{ref})
		if e != nil || !reflect.DeepEqual(rows, got) {
			t.Fatalf("data parity lost: %#v => %#v, %v", rows, got, e)
		}
	}
	value, err := c.CanonicalPoint(context.Background(), provider.Point{Slot: 12, Hash: strings.Repeat("a", 64)})
	if value || err != nil {
		t.Fatal("noncanonical point conflated with failure", value, err)
	}
}
func TestTypedErrorsSurviveBrokerWithoutLeakingUpstreamText(t *testing.T) {
	for code, target := range errorCodes {
		if code == "denied" || code == "operation" || code == "invalid" {
			continue
		}
		t.Run(code, func(t *testing.T) {
			f := &fixtureProvider{err: target}
			c := localClient(&Server{Provider: f}, serviceauth.API)
			_, err := c.Protocol(context.Background())
			if !errors.Is(err, target) {
				t.Fatalf("lost %s: %v", code, err)
			}
		})
	}
	f := &fixtureProvider{err: provider.AdmissionError{RetryAfter: 7 * time.Second}}
	c := localClient(&Server{Provider: f}, serviceauth.API)
	_, err := c.Protocol(context.Background())
	var capacity provider.AdmissionError
	if !errors.As(err, &capacity) || capacity.RetryAfter != 7*time.Second {
		t.Fatal("deferral lost", err)
	}
	f.err = provider.HTTPError{Status: 404}
	_, err = c.Protocol(context.Background())
	var upstream provider.HTTPError
	if !errors.As(err, &upstream) || upstream.Status != 404 {
		t.Fatal("HTTP class lost", err)
	}
	f.err = errors.New("https://secret-provider.invalid/token=private-key")
	_, err = c.Protocol(context.Background())
	if err == nil || strings.Contains(err.Error(), "private-key") {
		t.Fatal("upstream detail leak", err)
	}
}
func TestBrokerCarriesRestrictedAdmissionAndPublicAllowance(t *testing.T) {
	f := &fixtureProvider{}
	c := localClient(&Server{Provider: f}, serviceauth.API)
	ctx := provider.WithPublicBudgetLimit(provider.WithAdmissionClass(context.Background(), provider.AdmissionBatch), 5)
	if _, err := c.Protocol(ctx); err != nil || f.class != provider.AdmissionBatch || f.allowance != 5 || provider.PublicBudgetRemaining(ctx) != 5 {
		t.Fatal("context changed", f.class, f.allowance, err)
	}
	r := request(serviceauth.API, "protocol", "{}")
	r.Header.Set(classHeader, strconv.Itoa(int(provider.AdmissionIngestion)))
	if w := perform(&Server{Provider: f}, r); w.Code != 400 {
		t.Fatal("public ingestion priority escalation", w.Code)
	}
	r = request(serviceauth.API, "protocol", "{}")
	r.Header.Set(allowanceHeader, "65")
	if w := perform(&Server{Provider: f}, r); w.Code != 503 {
		t.Fatal("expanded allowance", w.Code)
	}
	c = localClient(&Server{Provider: f}, serviceauth.Authorizer)
	if _, err := c.Protocol(provider.WithAdmissionClass(context.Background(), provider.AdmissionIngestion)); err != nil || f.class != provider.AdmissionTransaction {
		t.Fatal("authorizer priority changed", err)
	}
}
func TestClientBoundsResponsesCancellationAndNoSubmitReplay(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
		want       error
	}{
		{"too-large", strings.Repeat("x", maxResponse+1), 200, provider.ErrResponseTooLarge},
		{"trailing", "{} {}", 200, nil},
		{"unknown-field", `{"unexpected":1}`, 200, nil},
		{"bad-error", strings.Repeat("x", 4097), 500, provider.ErrResponseTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &Client{origin: "https://broker.internal", role: serviceauth.API, http: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: tc.status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})}}
			_, err := c.Protocol(context.Background())
			if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) {
				t.Fatal(err)
			}
		})
	}
	calls := 0
	c := &Client{origin: "https://broker.internal", role: serviceauth.Authorizer, http: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) { calls++; return nil, errors.New("ambiguous dispatch") })}}
	if _, err := c.Submit(context.Background(), "8100"); err == nil || calls != 1 {
		t.Fatal("submit retried", calls, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := c.Protocol(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation lost", err)
	}
}
func TestClientRefusesNonAuthorizerSubmitAndInvalidOrigins(t *testing.T) {
	c := &Client{role: serviceauth.API}
	if _, err := c.Submit(context.Background(), "8100"); !errors.Is(err, errDenied) {
		t.Fatal(err)
	}
	for _, origin := range []string{"http://broker.internal", "https://x@y", "https://broker.internal/path", "https://broker.internal/?key=x", "https://broker.internal/#x", "https://broker.internal/?"} {
		if _, err := NewClient(origin, serviceauth.Credentials{Role: serviceauth.API}); err == nil {
			t.Fatal(origin)
		}
	}
}
func TestBrokerContextCancellationReachesProvider(t *testing.T) {
	var got bool
	f := &contextProvider{callback: func(ctx context.Context) { got = errors.Is(ctx.Err(), context.Canceled) }}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := request(serviceauth.API, "protocol", "{}").WithContext(ctx)
	perform(&Server{Provider: f}, r)
	if !got {
		t.Fatal("context cancellation lost")
	}
}

type contextProvider struct {
	provider.Remote
	callback func(context.Context)
}

func (f *contextProvider) Protocol(ctx context.Context) (provider.Protocol, error) {
	f.callback(ctx)
	return provider.Protocol{}, ctx.Err()
}

func TestBrokerResponseSizeBound(t *testing.T) {
	f := &fixtureProvider{rows: []cardano.UTxO{{Datum: strings.Repeat("x", maxResponse)}}}
	raw, _ := json.Marshal(refsRequest{[]cardano.Ref{{TxHash: strings.Repeat("a", 64)}}})
	w := perform(&Server{Provider: f}, request(serviceauth.API, "resolve", string(raw)))
	if w.Code != 502 || !bytes.Contains(w.Body.Bytes(), []byte("response-bound")) {
		t.Fatal(w.Code, w.Body.Len())
	}
}

// Each named operation can make several upstream calls. Remaining allowance
// follows the original public request across operation boundaries, not merely
// the number of HTTP requests to the broker.
type budgetProvider struct {
	provider.Remote
	local *provider.Client
}

func (f *budgetProvider) Protocol(ctx context.Context) (provider.Protocol, error) {
	for i := 0; i < 2; i++ {
		var out struct{}
		if err := f.local.Request(ctx, http.MethodGet, "https://fixture.invalid", "", nil, &out, 100); err != nil {
			return provider.Protocol{}, err
		}
	}
	return provider.Protocol{}, nil
}
func TestPublicWorkBudgetTransfersActualUpstreamConsumption(t *testing.T) {
	local := provider.New(config.Config{})
	local.HTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("{}"))}, nil
	})
	c := localClient(&Server{Provider: &budgetProvider{local: local}}, serviceauth.API)
	ctx := provider.WithPublicBudgetLimit(context.Background(), 5)
	for _, want := range []int64{3, 1} {
		if _, err := c.Protocol(ctx); err != nil || provider.PublicBudgetRemaining(ctx) != want {
			t.Fatal("budget reset across calls", provider.PublicBudgetRemaining(ctx), err)
		}
	}
	if _, err := c.Protocol(ctx); !errors.Is(err, provider.ErrPublicBudget) || provider.PublicBudgetRemaining(ctx) != 0 {
		t.Fatal("upstream allowance exceeded", err)
	}
	if _, err := c.Protocol(ctx); !errors.Is(err, provider.ErrPublicBudget) {
		t.Fatal("empty allowance dispatched", err)
	}
}

func TestRecoveryCarriesOriginalParsedEnvelope(t *testing.T) {
	// Indefinite outer array deliberately differs from a reconstructed four-item
	// array. Recovery must preserve its original bytes and must never submit it.
	raw := "9fa40081825820" + strings.Repeat("11", 32) + "00018002000301a0f5f6ff"
	tx, err := cardano.ParseTransaction(raw)
	if err != nil {
		t.Fatal(err)
	}
	f := &recoveryProvider{}
	c := localClient(&Server{Provider: f}, serviceauth.API)
	expired, err := c.ExpiredUnspent(context.Background(), tx)
	if err != nil || !expired || f.raw != raw {
		t.Fatal("recovery envelope changed", expired, f.raw, err)
	}
}

type recoveryProvider struct {
	provider.Remote
	raw string
}

func (f *recoveryProvider) ExpiredUnspent(_ context.Context, tx *cardano.Transaction) (bool, error) {
	f.raw = fmt.Sprintf("%x", tx.Ledger.Cbor())
	return true, nil
}

func TestParallelPublicReadsShareBudgetWithoutRejectingSiblings(t *testing.T) {
	local := provider.New(config.Config{})
	local.HTTP.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("{}"))}, nil
	})
	c := localClient(&Server{Provider: &budgetProvider{local: local}}, serviceauth.API)
	ctx := provider.WithPublicBudgetLimit(context.Background(), 8)
	results := make(chan error, 4)
	for i := 0; i < 4; i++ {
		go func() { _, err := c.Protocol(ctx); results <- err }()
	}
	for i := 0; i < 4; i++ {
		if err := <-results; err != nil {
			t.Fatal("parallel sibling rejected", err)
		}
	}
	if provider.PublicBudgetRemaining(ctx) != 0 {
		t.Fatal("parallel allowance inflated")
	}
}
