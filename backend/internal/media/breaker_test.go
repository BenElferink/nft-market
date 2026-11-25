package media

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

type writerFunc func([]byte) (int, error)

func (fn writerFunc) Write(p []byte) (int, error) { return fn(p) }

func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	var mu sync.Mutex
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(writerFunc(func(p []byte) (int, error) { mu.Lock(); defer mu.Unlock(); return buf.Write(p) }), nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &buf
}

// newTestProxy answers with the status held in st: 200 serves an image, -1 is a
// network error, anything else is that HTTP status.
func newTestProxy(clock *fakeClock, st, calls *atomic.Int32) *IPFSProxy {
	p := &IPFSProxy{Transport: ipfsTransport(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		switch s := int(st.Load()); s {
		case 200:
			return ipfsResponse(200, "image/png", "pixels"), nil
		case -1:
			return nil, errors.New("dial tcp 1.2.3.4: refused")
		default:
			return ipfsResponse(s, "text/plain", "x"), nil
		}
	})}
	p.breaker.now = clock.now
	return p
}

// serve uses a fresh CID per call so the per-CID dead cache never hides an
// upstream outcome from the breaker.
var serveSeq atomic.Int32

func serve(p *IPFSProxy, header http.Header) *httptest.ResponseRecorder {
	req := cidRequest(testCID(int(serveSeq.Add(1))), "198.51.100.1")
	for k, v := range header {
		req.Header[k] = v
	}
	w := httptest.NewRecorder()
	p.ServeHTTP(w, req)
	return w
}

func assetGet(a *AssetProxy, ctx context.Context) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", "https://api.aggro.pro/ipfs/asset/u/original", nil).WithContext(ctx)
	w := httptest.NewRecorder()
	a.Serve(w, req, "https://x.invalid/a?tk=SECRET")
	return w
}

func TestBreakerOpensAtTwentiethCountedFailure(t *testing.T) {
	for name, status := range map[string]int32{"429": 429, "502": 502, "503": 503, "network": -1} {
		t.Run(name, func(t *testing.T) {
			clock := &fakeClock{t: time.Unix(1000, 0)}
			var st, calls atomic.Int32
			st.Store(status)
			p := newTestProxy(clock, &st, &calls)
			for i := 1; i <= 19; i++ {
				if w := serve(p, nil); w.Code != 502 {
					t.Fatalf("failure %d: %d", i, w.Code)
				}
				clock.advance(time.Second / 2)
			}
			if p.breaker.state() != "closed" {
				t.Fatal("opened before the 20th failure")
			}
			if w := serve(p, nil); w.Code != 502 {
				t.Fatalf("20th failure should still be the upstream's 502: %d", w.Code)
			}
			before := calls.Load()
			w := serve(p, nil)
			if w.Code != 503 || w.Header().Get("Cache-Control") != "no-store" || calls.Load() != before {
				t.Fatalf("open breaker: %d %v calls %d->%d", w.Code, w.Header(), before, calls.Load())
			}
		})
	}
}

func TestBreakerIgnoresNotFoundOtherStatusesAndSlowFailures(t *testing.T) {
	clock := &fakeClock{t: time.Unix(1000, 0)}
	var st, calls atomic.Int32
	p := newTestProxy(clock, &st, &calls)
	for _, status := range []int32{404, 400, 416, 403, 500, 504} {
		st.Store(status)
		for i := 0; i < 40; i++ {
			serve(p, nil)
		}
	}
	if p.breaker.state() != "closed" {
		t.Fatal("uncounted statuses opened the breaker")
	}
	// Failures spread wider than the rolling window never accumulate to 20.
	st.Store(503)
	for i := 0; i < 60; i++ {
		serve(p, nil)
		clock.advance(2 * time.Second) // at most 15 inside any 30s window
	}
	if p.breaker.state() != "closed" {
		t.Fatal("failures outside the rolling window were counted")
	}
}

func TestBreakerNFTCDNNotFoundDoesNotCount(t *testing.T) {
	clock := &fakeClock{t: time.Unix(1000, 0)}
	var notFound atomic.Bool
	notFound.Store(true)
	asset := &AssetProxy{Transport: ipfsTransport(func(r *http.Request) (*http.Response, error) {
		if notFound.Load() {
			return ipfsResponse(404, "text/plain", "gone"), nil
		}
		<-r.Context().Done()
		return nil, r.Context().Err()
	})}
	asset.breaker.now = clock.now
	for i := 0; i < 50; i++ {
		if w := assetGet(asset, context.Background()); w.Code != 404 {
			t.Fatalf("404 expected, got %d", w.Code)
		}
	}
	if asset.breaker.state() != "closed" {
		t.Fatal("404s opened the nftcdn breaker")
	}
}

func TestBreakerRecoversAfterThirtySeconds(t *testing.T) {
	clock := &fakeClock{t: time.Unix(1000, 0)}
	var st, calls atomic.Int32
	st.Store(503)
	p := newTestProxy(clock, &st, &calls)
	for i := 0; i < 20; i++ {
		serve(p, nil)
	}
	if w := serve(p, nil); w.Code != 503 {
		t.Fatalf("not open: %d", w.Code)
	}
	clock.advance(29 * time.Second)
	if w := serve(p, nil); w.Code != 503 {
		t.Fatalf("closed early: %d", w.Code)
	}
	clock.advance(time.Second)
	st.Store(200)
	before := calls.Load()
	if w := serve(p, nil); w.Code != 200 || calls.Load() != before+1 {
		t.Fatalf("not recovered: %d", w.Code)
	}
	// After re-closing the count starts fresh: 19 failures do not reopen it.
	st.Store(503)
	for i := 0; i < 19; i++ {
		serve(p, nil)
	}
	if p.breaker.state() != "closed" {
		t.Fatal("stale failures survived re-close")
	}
}

func TestBreakersAreIndependentPerUpstream(t *testing.T) {
	clock := &fakeClock{t: time.Unix(1000, 0)}
	var st, calls atomic.Int32
	st.Store(503)
	p := newTestProxy(clock, &st, &calls)
	asset := &AssetProxy{Transport: ipfsTransport(func(*http.Request) (*http.Response, error) {
		return ipfsResponse(200, "image/png", "pixels"), nil
	})}
	for i := 0; i < 21; i++ {
		serve(p, nil)
	}
	if w := assetGet(asset, context.Background()); w.Code != 200 {
		t.Fatalf("ipfs breaker leaked into nftcdn: %d", w.Code)
	}
}

func TestAssetBreakerReturns503NoStore(t *testing.T) {
	clock := &fakeClock{t: time.Unix(1000, 0)}
	var calls atomic.Int32
	asset := &AssetProxy{Transport: ipfsTransport(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return ipfsResponse(429, "text/plain", "slow down"), nil
	})}
	asset.breaker.now = clock.now
	for i := 0; i < 20; i++ {
		assetGet(asset, context.Background())
	}
	before := calls.Load()
	w := assetGet(asset, context.Background())
	if w.Code != 503 || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("CDN-Cache-Control") != "no-store" || calls.Load() != before {
		t.Fatalf("asset breaker: %d %v", w.Code, w.Header())
	}
}

func TestBreakerConcurrentAccessIsSafe(t *testing.T) {
	clock := &fakeClock{t: time.Unix(1000, 0)}
	var st, calls atomic.Int32
	st.Store(503)
	p := newTestProxy(clock, &st, &calls)
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				serve(p, nil)
				clock.advance(100 * time.Millisecond)
			}
		}()
	}
	wg.Wait()
	if c := calls.Load(); c < 20 || c > 800 {
		t.Fatalf("unexpected upstream calls %d", c)
	}
}

func TestIPFSConditionalPassThrough(t *testing.T) {
	var forwarded atomic.Value
	p := &IPFSProxy{Transport: ipfsTransport(func(r *http.Request) (*http.Response, error) {
		forwarded.Store(r.Header.Get("If-None-Match"))
		return &http.Response{StatusCode: 304, Header: http.Header{"Etag": {`"abc"`}, "Set-Cookie": {"a=b"}}, Body: http.NoBody}, nil
	})}
	w := serve(p, http.Header{"If-None-Match": {`"abc"`}})
	if w.Code != 304 || w.Body.Len() != 0 || w.Header().Get("ETag") != `"abc"` || w.Header().Get("Cache-Control") != ipfsImmutableCache || w.Header().Get("Set-Cookie") != "" {
		t.Fatalf("304: %d %v", w.Code, w.Header())
	}
	if forwarded.Load() != `"abc"` {
		t.Fatal("validator not forwarded")
	}
	// A malformed validator is dropped, so the upstream 304 is a plain failure.
	w = serve(p, http.Header{"If-None-Match": {`*, "a"`}})
	if forwarded.Load() != "" || w.Code != 502 {
		t.Fatalf("bad validator: %d %q", w.Code, forwarded.Load())
	}
}

func TestFailureLogIsSanitized(t *testing.T) {
	logs := captureLogs(t)
	clock := &fakeClock{t: time.Unix(1000, 0)}
	p := &IPFSProxy{Transport: ipfsTransport(func(r *http.Request) (*http.Response, error) {
		return nil, errors.New("Get " + r.URL.String() + ": dial tcp 1.2.3.4: refused")
	})}
	p.breaker.now = clock.now
	req := ipfsRequest("GET", "/a.png?filename=x.png")
	req.Header.Set("Cookie", "session=secret")
	for i := 0; i < 21; i++ {
		p.ServeHTTP(httptest.NewRecorder(), req)
	}
	out := logs.String()
	for _, want := range []string{`msg="media upstream failure"`, "upstream=ipfs", "class=network", "kind=network", "status=0", "state=closed", `msg="media upstream breaker opened"`, "state=open"} {
		if !strings.Contains(out, want) {
			t.Errorf("log missing %q:\n%s", want, out)
		}
	}
	for _, leak := range []string{testIPFSCID, "tk=", "a.png", "x.png", "gateway", "pinata", "1.2.3.4", "secret", "session"} {
		if strings.Contains(out, leak) {
			t.Errorf("log leaks %q:\n%s", leak, out)
		}
	}
	clock.advance(31 * time.Second)
	p.Transport = ipfsTransport(func(*http.Request) (*http.Response, error) { return ipfsResponse(200, "image/png", "p"), nil })
	p.ServeHTTP(httptest.NewRecorder(), req)
	if !strings.Contains(logs.String(), `msg="media upstream breaker closed"`) {
		t.Errorf("close not logged:\n%s", logs)
	}
}

func TestFailureClassTable(t *testing.T) {
	for _, tc := range []struct {
		name, kind string
		status     int
		class      string
		counted    bool
	}{
		{"ipfs", "status", 429, "429", true}, {"ipfs", "status", 502, "5xx", true}, {"ipfs", "status", 503, "5xx", true},
		{"ipfs", "status", 403, "403", false}, {"ipfs", "status", 500, "5xx", false}, {"ipfs", "status", 504, "5xx", false},
		{"ipfs", "status", 404, "other", false}, {"ipfs", "status", 400, "other", false},
		{"ipfs", "timeout", 0, "timeout", false}, {"ipfs", "body", 200, "body", false}, {"ipfs", "network", 0, "network", true},
		{"ipfs", "content", 200, "other", false}, {"ipfs", "range", 206, "other", false},
		{"asset", "status", 403, "403", true}, {"asset", "status", 429, "429", true}, {"asset", "status", 503, "5xx", true},
		{"asset", "status", 504, "5xx", false}, {"asset", "timeout", 0, "timeout", false}, {"asset", "network", 0, "network", true},
	} {
		if c, n := failureClass(tc.name, tc.kind, tc.status); c != tc.class || n != tc.counted {
			t.Errorf("%s %s/%d: %s %v", tc.name, tc.kind, tc.status, c, n)
		}
	}
}

// Review repro: one dead CID must not black out the whole route.
func TestBreakerOneDeadCIDTimeoutsDoNotOpen(t *testing.T) {
	const healthy = "QmYwAPJzv5CZsnA625s3Xf2nemtYgPpHdWEz79ojWnPbdG"
	p := &IPFSProxy{timeout: 30 * time.Millisecond, Transport: ipfsTransport(func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, healthy) {
			return ipfsResponse(200, "image/png", "pixels"), nil
		}
		<-r.Context().Done()
		return nil, r.Context().Err()
	})}
	var wg sync.WaitGroup
	for i := 0; i < 25; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if w := serve(p, nil); w.Code != 502 {
				t.Errorf("dead CID: %d", w.Code)
			}
		}()
	}
	wg.Wait()
	if p.breaker.state() != "closed" {
		t.Fatal("timeouts on one CID opened the breaker")
	}
	req := httptest.NewRequest("GET", "https://api.aggro.pro/ipfs/"+healthy, nil)
	w := httptest.NewRecorder()
	p.ServeHTTP(w, req)
	if w.Code != 200 || w.Body.String() != "pixels" {
		t.Fatalf("healthy CID blacked out: %d", w.Code)
	}
}

func TestBreakerRatioGate(t *testing.T) {
	run := func(pattern func(i int) bool, failures int) string {
		clock := &fakeClock{t: time.Unix(1000, 0)}
		var st, calls atomic.Int32
		p := newTestProxy(clock, &st, &calls)
		seen := 0
		for seen < failures {
			if pattern(seen) {
				st.Store(200)
				serve(p, nil)
				continue
			}
			st.Store(503)
			serve(p, nil)
			seen++
		}
		return p.breaker.state()
	}
	// 20 x 503 and no success opens it.
	if got := run(func(int) bool { return false }, 20); got != "open" {
		t.Errorf("20x503 with no successes: %s", got)
	}
	// 20 x 503 interleaved with 30 successes (two successes per failure
	// until 30 are spent) stays under 50%: 20 of 50 attempts.
	succ := 0
	pattern := func(failureIndex int) bool {
		if succ < 30 && succ < 2*(failureIndex+1) {
			succ++
			return true
		}
		return false
	}
	if got := run(pattern, 20); got != "closed" {
		t.Errorf("20x503 with 30 successes: %s", got)
	}
}

func TestBreakerCancellationMidFlightNeverCounts(t *testing.T) {
	logs := captureLogs(t)
	entered := make(chan struct{}, 1)
	asset := &AssetProxy{Transport: ipfsTransport(func(r *http.Request) (*http.Response, error) {
		entered <- struct{}{}
		<-r.Context().Done()
		return nil, r.Context().Err()
	})}
	for i := 0; i < 30; i++ {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { assetGet(asset, ctx); close(done) }()
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatalf("request %d never reached the upstream: the breaker counted earlier cancellations", i)
		}
		cancel()
		<-done
	}
	if asset.breaker.state() != "closed" {
		t.Fatal("mid-flight cancellations opened the breaker")
	}
	for _, c := range asset.breaker.buckets {
		if c.attempts != 0 || c.failures != 0 {
			t.Fatalf("cancellation was recorded: %+v", c)
		}
	}
	if !strings.Contains(logs.String(), "class=cancel") {
		t.Errorf("cancel not logged:\n%s", logs)
	}
}

func TestAssetBreakerCounts403ButIPFSDoesNot(t *testing.T) {
	clock := &fakeClock{t: time.Unix(1000, 0)}
	asset := &AssetProxy{Transport: ipfsTransport(func(*http.Request) (*http.Response, error) {
		return ipfsResponse(403, "text/plain", "bad signature"), nil
	})}
	asset.breaker.now = clock.now
	for i := 0; i < 20; i++ {
		assetGet(asset, context.Background())
	}
	if asset.breaker.state() != "open" {
		t.Error("nftcdn 403s did not open the breaker")
	}
	var st, calls atomic.Int32
	st.Store(403)
	p := newTestProxy(clock, &st, &calls)
	for i := 0; i < 40; i++ {
		serve(p, nil)
	}
	if p.breaker.state() != "closed" {
		t.Error("pinata 403s opened the breaker")
	}
}
