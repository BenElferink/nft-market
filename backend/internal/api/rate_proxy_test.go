package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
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
					return rateResponse(200, spotBody("0.45")), nil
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
				return rateResponse(200, spotBody(value)), nil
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
		return rateResponse(200, spotBody("0.45")), nil
	})
	assertRate(t, s, 0.45)
}

func TestADARateRejectsInvalidOverridesAndCanceledColdRequest(t *testing.T) {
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
	_, err := s.rate(rateRequest())
	publicStatus(t, err, 503)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = s.rate(rateRequest().WithContext(ctx))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled uncached request did not stop: %v", err)
	}
}

func TestClientIdentityUsesSocketPeerAndIgnoresForwardedHeaders(t *testing.T) {
	s := Server{}
	cases := []struct{ peer, want string }{
		{"192.0.2.9:1234", "192.0.2.9"},
		{"35.191.8.9:1234", "35.191.8.9"},
		{"[::ffff:35.191.8.9]:1234", "35.191.8.9"},
		{"[2001:db8::123]:1234", "2001:db8::123"},
		{"2001:db8::123", "2001:db8::123"},
	}
	for _, c := range cases {
		r := request(c.peer, "GET /test")
		r.Header.Add("X-Forwarded-For", "198.51.100.99")
		r.Header.Add("X-Forwarded-For", "203.0.113.5,34.1.2.3")
		r.Header.Set("X-Real-IP", "198.51.100.88")
		r.Header.Set("Forwarded", "for=203.0.113.5")
		if got := s.clientIP(r); got != c.want {
			t.Errorf("peer=%s client=%q want=%q", c.peer, got, c.want)
		}
	}
}

func TestPeerLimiterRejectsForwardedHeaderAndPortRotation(t *testing.T) {
	db := integrationDB(t)
	s := Server{DB: db}
	first := request("192.0.2.9:1000", "GET /proxy")
	first.Header.Set("X-Forwarded-For", "203.0.113.5")
	if ok, err := s.allow(first, 1); err != nil || !ok {
		t.Fatalf("first peer denied: %v %v", ok, err)
	}
	repeat := request("192.0.2.9:2000", "GET /proxy")
	repeat.Header.Set("X-Forwarded-For", "203.0.113.6")
	if ok, err := s.allow(repeat, 1); err != nil || ok {
		t.Fatalf("header/port rotation bypassed peer budget: %v %v", ok, err)
	}
	other := request("192.0.2.10:1000", "GET /proxy")
	other.Header.Set("X-Forwarded-For", "203.0.113.5")
	if ok, err := s.allow(other, 1); err != nil || !ok {
		t.Fatalf("different peer shared budget: %v %v", ok, err)
	}
}

func spotBody(amount string) string {
	return `{"data":{"amount":"` + amount + `","base":"ADA","currency":"USD"}}`
}

// remoteRateServer sends the rate reads through the API's Remote allowlist and bound.
func remoteRateServer(t *testing.T, transport rateTransport) *Server {
	t.Helper()
	s := rateServer(t, transport)
	s.Provider.Remote = struct{ provider.Remote }{}
	return s
}

func TestADARateFallbackPassesRemoteAllowlistAndBound(t *testing.T) {
	var spotCalls int
	s := remoteRateServer(t, func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "api.coingecko.com":
			return rateResponse(503, `{}`), nil
		case "api.coinbase.com":
			spotCalls++
			if r.URL.String() != "https://api.coinbase.com/v2/prices/ADA-USD/spot" {
				t.Errorf("fallback url %s", r.URL)
			}
			return rateResponse(200, spotBody("0.14591")), nil
		}
		t.Fatalf("unexpected host %s", r.URL.Host)
		return nil, errors.New("unexpected")
	})
	assertRate(t, s, 0.14591)
	if spotCalls != 1 {
		t.Fatalf("spot calls=%d", spotCalls)
	}
}

func TestADARateRejectsWrongSpotPair(t *testing.T) {
	for _, body := range []string{
		`{"data":{"amount":"0.45","base":"BTC","currency":"USD"}}`,
		`{"data":{"amount":"0.45","base":"ADA","currency":"EUR"}}`,
		`{"data":{"base":"ADA","currency":"USD"}}`,
	} {
		s := remoteRateServer(t, func(r *http.Request) (*http.Response, error) {
			if r.URL.Host == "api.coingecko.com" {
				return rateResponse(503, `{}`), nil
			}
			return rateResponse(200, body), nil
		})
		_, err := s.rate(rateRequest())
		publicStatus(t, err, 503)
	}
}

func TestADARateRateLimitedPrimaryLeavesFallbackTime(t *testing.T) {
	s := remoteRateServer(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "api.coingecko.com" {
			return rateResponse(429, `{}`), nil
		}
		if err := r.Context().Err(); err != nil {
			return nil, err
		}
		return rateResponse(200, spotBody("0.45")), nil
	})
	assertRate(t, s, 0.45)
}

func TestADARateHangingPrimaryThroughRemote(t *testing.T) {
	s := remoteRateServer(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "api.coingecko.com" {
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		return rateResponse(200, spotBody("0.45")), nil
	})
	assertRate(t, s, 0.45)
}

func TestADARateServesLastKnownThenExpires(t *testing.T) {
	var calls atomic.Int64
	s := rateServer(t, func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return rateResponse(503, `{}`), nil
	})
	s.rateValue = 0.5
	s.rateUpdated = time.Now().Add(-10 * time.Minute)
	assertRate(t, s, 0.5)
	if calls.Load() != 2 {
		t.Fatalf("calls=%d want primary and fallback", calls.Load())
	}
	// Past the maximum age the value is no longer served.
	s.rateUpdated = time.Now().Add(-rateMaxStale - time.Second)
	s.rateRetryAt = time.Time{}
	_, err := s.rate(rateRequest())
	publicStatus(t, err, 503)
}

func TestADARateColdCacheBothDownIs503(t *testing.T) {
	s := rateServer(t, func(*http.Request) (*http.Response, error) { return rateResponse(503, `{}`), nil })
	_, err := s.rate(rateRequest())
	publicStatus(t, err, 503)
}

func TestADARateNoRefetchDuringBackoff(t *testing.T) {
	var calls atomic.Int64
	s := rateServer(t, func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return rateResponse(503, `{}`), nil
	})
	s.rateValue, s.rateUpdated = 0.5, time.Now().Add(-10*time.Minute)
	assertRate(t, s, 0.5)
	after := calls.Load()
	for i := 0; i < 5; i++ {
		assertRate(t, s, 0.5)
	}
	if calls.Load() != after {
		t.Fatalf("refetched during backoff: %d calls", calls.Load()-after)
	}
	s.rateRetryAt = time.Now().Add(-time.Second)
	assertRate(t, s, 0.5)
	if calls.Load() == after {
		t.Fatal("did not retry after backoff")
	}
}

func TestADARateCancellationDoesNotPoisonBackoffOrCache(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var calls atomic.Int64
	s := rateServer(t, func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			cancel()
			return nil, r.Context().Err()
		}
		return rateResponse(200, `{"cardano":{"usd":0.7}}`), nil
	})
	s.rateValue, s.rateUpdated = 0.5, time.Now().Add(-10*time.Minute)
	if _, err := s.rate(rateRequest().WithContext(ctx)); !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v", err)
	}
	if !s.rateRetryAt.IsZero() || s.rateValue != 0.5 {
		t.Fatal("cancellation changed backoff or cache")
	}
	assertRate(t, s, 0.7)
}

type rateLogs struct {
	mu    sync.Mutex
	lines []string
}

func (h *rateLogs) Enabled(context.Context, slog.Level) bool { return true }
func (h *rateLogs) WithAttrs([]slog.Attr) slog.Handler       { return h }
func (h *rateLogs) WithGroup(string) slog.Handler            { return h }
func (h *rateLogs) Handle(_ context.Context, r slog.Record) error {
	line := r.Message
	r.Attrs(func(a slog.Attr) bool { line += fmt.Sprintf(" %s=%s", a.Key, a.Value); return true })
	h.mu.Lock()
	h.lines = append(h.lines, line)
	h.mu.Unlock()
	return nil
}

func captureRateLogs(t *testing.T) *rateLogs {
	t.Helper()
	h := &rateLogs{}
	prev := slog.Default()
	slog.SetDefault(slog.New(h))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return h
}

func (h *rateLogs) want(t *testing.T, lines ...string) {
	t.Helper()
	h.mu.Lock()
	defer h.mu.Unlock()
	if fmt.Sprint(h.lines) != fmt.Sprint(lines) {
		t.Fatalf("log lines %q want %q", h.lines, lines)
	}
}

func TestADARateLogsFallbackTimeoutWhenBothSourcesHang(t *testing.T) {
	logs := captureRateLogs(t)
	s := remoteRateServer(t, func(r *http.Request) (*http.Response, error) {
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	_, err := s.rate(rateRequest())
	publicStatus(t, err, 503)
	logs.want(t, "ADA rate source failed source=coingecko class=timeout", "ADA rate source failed source=coinbase class=timeout")
	// A second failure inside the log interval, past the backoff, adds no lines.
	s.rateRetryAt = time.Time{}
	s.Provider.HTTP.Transport = rateTransport(func(*http.Request) (*http.Response, error) { return rateResponse(503, `{}`), nil })
	_, _ = s.rate(rateRequest())
	logs.want(t, "ADA rate source failed source=coingecko class=timeout", "ADA rate source failed source=coinbase class=timeout")
}

func TestADARateLogClassesSeparateRateLimitFromTimeoutAndStatus(t *testing.T) {
	logs := captureRateLogs(t)
	s := remoteRateServer(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "api.coingecko.com" {
			return rateResponse(429, `secret upstream body`), nil
		}
		return rateResponse(503, `secret upstream body`), nil
	})
	_, err := s.rate(rateRequest())
	publicStatus(t, err, 503)
	logs.want(t, "ADA rate source failed source=coingecko class=rate_limited", "ADA rate source failed source=coinbase class=http_503")
}

func TestADARateLogsNothingWhenCallerLeaves(t *testing.T) {
	logs := captureRateLogs(t)
	ctx, cancel := context.WithCancel(context.Background())
	s := remoteRateServer(t, func(r *http.Request) (*http.Response, error) {
		cancel()
		return nil, r.Context().Err()
	})
	if _, err := s.rate(rateRequest().WithContext(ctx)); !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v", err)
	}
	logs.want(t)
}
