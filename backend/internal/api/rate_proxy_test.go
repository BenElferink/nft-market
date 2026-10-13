package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
)

type rateTransport func(*http.Request) (*http.Response, error)

func (f rateTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func rateResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
}
func rateRequest() *http.Request {
	return httptest.NewRequest("GET", "https://api.aggro.pro/rates/ada-usd", nil)
}
func rateServer(t *testing.T, transport rateTransport) *Server {
	t.Helper()
	p := provider.New(config.Config{KupoKey: "private-kupo", OgmiosKey: "private-ogmios", BlockfrostKey: "private-blockfrost"})
	p.HTTP.Transport = rateTransport(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("dmtr-api-key") != "" || r.Header.Get("project_id") != "" {
			t.Error("provider credentials sent to exchange-rate service")
		}
		return transport(r)
	})
	return &Server{Provider: p}
}
func assertRate(t *testing.T, s *Server, want float64) {
	t.Helper()
	value, err := s.rate(rateRequest())
	if err != nil {
		t.Fatal(err)
	}
	doc, ok := value.(store.Document)
	if !ok || doc["usdPerAda"] != want {
		t.Fatalf("rate=%v want=%v", value, want)
	}
}

func TestADARateFallbackAndResponseBounds(t *testing.T) {
	for _, primary := range []string{`{"cardano":{"usd":0}}`, `{"cardano":{"usd":-1}}`, `{"cardano":{"usd":1000.01}}`, `{"cardano":{"usd":"wrong"}}`, `invalid`, strings.Repeat(" ", 10001), "http-error"} {
		t.Run(primary[:min(len(primary), 40)], func(t *testing.T) {
			var calls int
			s := rateServer(t, func(r *http.Request) (*http.Response, error) {
				calls++
				switch r.URL.Host {
				case "api.coingecko.com":
					if primary == "http-error" {
						return rateResponse(503, `{}`), nil
					}
					return rateResponse(200, primary), nil
				case "api.coinbase.com":
					return rateResponse(200, `{"data":{"rates":{"USD":"0.45"}}}`), nil
				default:
					t.Fatalf("unexpected quote service %s", r.URL.Host)
					return nil, errors.New("unexpected")
				}
			})
			assertRate(t, s, 0.45)
			if calls != 2 {
				t.Fatalf("fallback calls=%d want 2", calls)
			}
		})
	}
	for _, value := range []string{"", "0", "-1", "NaN", "Infinity", "1000.01", "wrong"} {
		t.Run("bad-fallback-"+value, func(t *testing.T) {
			s := rateServer(t, func(r *http.Request) (*http.Response, error) {
				if r.URL.Host == "api.coingecko.com" {
					return rateResponse(503, `{}`), nil
				}
				return rateResponse(200, `{"data":{"rates":{"USD":"`+value+`"}}}`), nil
			})
			_, err := s.rate(rateRequest())
			publicStatus(t, err, 503)
		})
	}
}

func TestADARateCacheCoalescesConcurrentReadsAndExpires(t *testing.T) {
	var calls atomic.Int64
	s := rateServer(t, func(r *http.Request) (*http.Response, error) {
		n := calls.Add(1)
		if n == 1 {
			return rateResponse(200, `{"cardano":{"usd":0.5}}`), nil
		}
		return rateResponse(200, `{"cardano":{"usd":0.6}}`), nil
	})
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			value, err := s.rate(rateRequest())
			if err != nil {
				t.Error(err)
				return
			}
			if value.(store.Document)["usdPerAda"] != 0.5 {
				t.Errorf("inconsistent cached rate: %v", value)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("concurrent cache missed coalescing: %d calls", calls.Load())
	}
	s.rateMu.Lock()
	s.rateUpdated = time.Now().Add(-121 * time.Second)
	s.rateMu.Unlock()
	assertRate(t, s, 0.6)
	if calls.Load() != 2 {
		t.Fatalf("expired cache did not refresh: %d calls", calls.Load())
	}
}

func TestADARateTimeoutStillLeavesFallbackBudget(t *testing.T) {
	s := rateServer(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "api.coingecko.com" {
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		if err := r.Context().Err(); err != nil {
			return nil, err
		}
		return rateResponse(200, `{"data":{"rates":{"USD":"0.45"}}}`), nil
	})
	assertRate(t, s, 0.45)
}

func TestADARateRejectsInvalidOverridesAndExpiredFailureCache(t *testing.T) {
	for _, value := range []string{"0", "-1", "NaN", "Inf", "1000.01", "bad"} {
		s := Server{Config: config.Config{ADAUSDOverride: value}}
		_, err := s.rate(rateRequest())
		publicStatus(t, err, 503)
	}
	for _, value := range []string{"0.000001", "1000"} {
		s := Server{Config: config.Config{ADAUSDOverride: value}}
		if _, err := s.rate(rateRequest()); err != nil {
			t.Fatalf("valid override rejected: %v", err)
		}
	}
	s := rateServer(t, func(*http.Request) (*http.Response, error) { return rateResponse(503, `{}`), nil })
	s.rateValue = 0.5
	s.rateUpdated = time.Now().Add(-121 * time.Second)
	_, err := s.rate(rateRequest())
	publicStatus(t, err, 503)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = s.rate(rateRequest().WithContext(ctx))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled uncached request did not stop: %v", err)
	}
}

func proxyConfig() config.Config {
	return config.Config{TrustedProxyCIDRs: []netip.Prefix{netip.MustParsePrefix("35.191.0.0/16")}, TrustedFrontendIP: netip.MustParseAddr("34.1.2.3")}
}
func TestProxyIdentityRequiresTrustedPeerAndExactAuthenticatedSuffix(t *testing.T) {
	s := Server{Config: proxyConfig()}
	cases := []struct{ peer, xff, want string }{
		{"192.0.2.9:1234", "203.0.113.5,34.1.2.3", "192.0.2.9"},
		{"35.191.8.9:1234", "198.51.100.99,203.0.113.5,34.1.2.3", "203.0.113.5"},
		{"35.191.8.9:1234", "198.51.100.99,203.0.113.5,34.1.2.4", "35.191.8.9"},
		{"35.191.8.9:1234", "203.0.113.5", "35.191.8.9"}, {"35.191.8.9:1234", "", "35.191.8.9"},
		{"35.191.8.9:1234", "bad,34.1.2.3", "35.191.8.9"}, {"35.191.8.9:1234", "127.0.0.1,34.1.2.3", "35.191.8.9"}, {"35.191.8.9:1234", "0.0.0.0,34.1.2.3", "35.191.8.9"},
		{"[::ffff:35.191.8.9]:1234", "::ffff:203.0.113.5,::ffff:34.1.2.3", "203.0.113.5"},
		{"35.191.8.9:1234", "2001:db8::123,34.1.2.3", "2001:db8::123"},
	}
	for _, c := range cases {
		r := request(c.peer, "GET /test")
		r.Header.Set("X-Forwarded-For", c.xff)
		r.Header.Set("X-Real-IP", "198.51.100.88")
		if got := s.clientIP(r); got != c.want {
			t.Errorf("peer=%s header=%q client=%q want=%q", c.peer, c.xff, got, c.want)
		}
	}
	r := request("35.191.8.9:1234", "GET /test")
	r.Header.Add("X-Forwarded-For", "198.51.100.99")
	r.Header.Add("X-Forwarded-For", "203.0.113.5,34.1.2.3")
	if got := s.clientIP(r); got != "203.0.113.5" {
		t.Fatalf("multi-header authenticated suffix not used: %q", got)
	}
}
func TestTrustedProxyLimiterSeparatesActualClientsAndIgnoresSpoofedPrefix(t *testing.T) {
	db := integrationDB(t)
	s := Server{DB: db, Config: proxyConfig()}
	first := request("35.191.8.9:1000", "GET /proxy")
	first.Header.Set("X-Forwarded-For", "198.51.100.99,203.0.113.5,34.1.2.3")
	if ok, err := s.allow(first, 1); err != nil || !ok {
		t.Fatalf("first client denied: %v %v", ok, err)
	}
	repeat := request("35.191.8.10:2000", "GET /proxy")
	repeat.Header.Set("X-Forwarded-For", "198.51.100.100,203.0.113.5,34.1.2.3")
	if ok, err := s.allow(repeat, 1); err != nil || ok {
		t.Fatalf("prefix/proxy-port rotation bypassed client budget: %v %v", ok, err)
	}
	other := request("35.191.8.9:1000", "GET /proxy")
	other.Header.Set("X-Forwarded-For", "203.0.113.6,34.1.2.3")
	if ok, err := s.allow(other, 1); err != nil || !ok {
		t.Fatalf("different client shared proxy budget: %v %v", ok, err)
	}
}
