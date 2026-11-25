package media

import (
	"encoding/base32"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func testCID(i int) string {
	digest := make([]byte, 32)
	digest[0], digest[1] = byte(i), byte(i>>8)
	b := append([]byte{1, 112, 18, 32}, digest...)
	return "b" + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b))
}

func cidRequest(cid, ip string) *http.Request {
	r := httptest.NewRequest("GET", "https://api.aggro.pro/ipfs/"+cid, nil)
	r.Header.Set("X-Test-IP", ip)
	return r
}

func newLimitedProxy(clock *fakeClock, transport func(*http.Request) (*http.Response, error)) *IPFSProxy {
	return &IPFSProxy{
		Transport: ipfsTransport(transport),
		timeout:   20 * time.Millisecond,
		now:       clock.now,
	}
}

func TestIPFSSlowCIDTakesOneUpstreamFetch(t *testing.T) {
	var calls atomic.Int32
	p := newLimitedProxy(&fakeClock{t: time.Unix(1e9, 0)}, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	var wg sync.WaitGroup
	codes := make([]int, 20)
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := httptest.NewRecorder()
			p.ServeHTTP(w, cidRequest(testIPFSCID, "203.0.113.1"))
			codes[i] = w.Code
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("slow CID used %d upstream fetches, want 1", calls.Load())
	}
	for i, code := range codes {
		if code != 502 {
			t.Fatalf("request %d returned %d", i, code)
		}
	}
	if p.active.Load() != 0 {
		t.Fatalf("admission leaked: %d", p.active.Load())
	}
}

func TestIPFSDeadCIDNegativeCacheExpires(t *testing.T) {
	clock := &fakeClock{t: time.Unix(1e9, 0)}
	var calls atomic.Int32
	healthy := false
	p := newLimitedProxy(clock, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if healthy {
			return ipfsResponse(200, "image/png", "pixels"), nil
		}
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	w := httptest.NewRecorder()
	p.ServeHTTP(w, cidRequest(testIPFSCID, "203.0.113.1"))
	if w.Code != 502 || calls.Load() != 1 {
		t.Fatalf("first: %d calls=%d", w.Code, calls.Load())
	}
	clock.advance(59 * time.Second)
	start := time.Now()
	w = httptest.NewRecorder()
	p.ServeHTTP(w, cidRequest(testIPFSCID, "203.0.113.2"))
	if w.Code != 502 || w.Header().Get("Cache-Control") != "no-store" || calls.Load() != 1 || time.Since(start) > 50*time.Millisecond {
		t.Fatalf("cached: %d cc=%q calls=%d in %v", w.Code, w.Header().Get("Cache-Control"), calls.Load(), time.Since(start))
	}
	clock.advance(2 * time.Second)
	healthy = true
	w = httptest.NewRecorder()
	p.ServeHTTP(w, cidRequest(testIPFSCID, "203.0.113.2"))
	if w.Code != 200 || calls.Load() != 2 {
		t.Fatalf("after 60s: %d calls=%d, want a retry", w.Code, calls.Load())
	}
	w = httptest.NewRecorder()
	p.ServeHTTP(w, cidRequest(testIPFSCID, "203.0.113.2"))
	if w.Code != 200 || calls.Load() != 3 {
		t.Fatalf("recovered CID not served: %d calls=%d", w.Code, calls.Load())
	}
}

func TestIPFSBadGatewayAndGatewayTimeoutAreCached(t *testing.T) {
	for _, status := range []int{502, 504} {
		var calls atomic.Int32
		p := newLimitedProxy(&fakeClock{t: time.Unix(1e9, 0)}, func(*http.Request) (*http.Response, error) {
			calls.Add(1)
			return ipfsResponse(status, "text/plain", "x"), nil
		})
		for i := 0; i < 3; i++ {
			w := httptest.NewRecorder()
			p.ServeHTTP(w, cidRequest(testIPFSCID, "203.0.113.1"))
			if w.Code != 502 {
				t.Fatalf("%d: got %d", status, w.Code)
			}
		}
		if calls.Load() != 1 {
			t.Fatalf("%d: %d upstream fetches, want 1", status, calls.Load())
		}
	}
	// A 404 or 429 is not a dead-CID signal and is not cached.
	var calls atomic.Int32
	p := newLimitedProxy(&fakeClock{t: time.Unix(1e9, 0)}, func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return ipfsResponse(404, "text/plain", "x"), nil
	})
	for i := 0; i < 3; i++ {
		p.ServeHTTP(httptest.NewRecorder(), cidRequest(testIPFSCID, "203.0.113.1"))
	}
	if calls.Load() != 3 {
		t.Fatalf("404 cached: %d fetches", calls.Load())
	}
}

func TestIPFSNegativeCacheIsBounded(t *testing.T) {
	var l ipfsLimits
	now := time.Unix(1e9, 0)
	first := ipfsDeadKey("first")
	l.markDead(first, now)
	for i := 0; i < 2*ipfsDeadMax; i++ {
		l.markDead(ipfsDeadKey(string(rune('a'))+strings.Repeat("x", i%7)+time.Duration(i).String()), now)
	}
	if n := l.deadLen(); n > ipfsDeadMax || len(l.dead) != l.order.Len() {
		t.Fatalf("negative cache holds %d entries (list %d)", n, l.order.Len())
	}
	if l.isDead(first, now) {
		t.Fatal("oldest entry survived eviction")
	}
	newest := ipfsDeadKey("newest")
	l.markDead(newest, now)
	if !l.isDead(newest, now) {
		t.Fatal("newest entry missing")
	}
	// Expired entries are dropped on the next insert, before any live one.
	later := now.Add(ipfsDeadTTL + time.Second)
	l.markDead(ipfsDeadKey("fresh"), later)
	if n := l.deadLen(); n != 1 {
		t.Fatalf("expired entries kept: %d", n)
	}
	if l.isDead(newest, later) {
		t.Fatal("expired entry still dead")
	}
}

func TestIPFSHealthyCIDUnaffectedByDeadCID(t *testing.T) {
	deadCID := testIPFSCID
	healthyCID := testCID(7)
	var healthyCalls atomic.Int32
	p := newLimitedProxy(&fakeClock{t: time.Unix(1e9, 0)}, func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, deadCID) {
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		healthyCalls.Add(1)
		return ipfsResponse(200, "image/png", "pixels"), nil
	})
	p.ServeHTTP(httptest.NewRecorder(), cidRequest(deadCID, "203.0.113.1"))
	for i := 0; i < 5; i++ {
		w := httptest.NewRecorder()
		p.ServeHTTP(w, cidRequest(healthyCID, "203.0.113.1"))
		if w.Code != 200 || w.Body.String() != "pixels" {
			t.Fatalf("healthy CID got %d", w.Code)
		}
	}
	if healthyCalls.Load() != 5 {
		t.Fatalf("healthy fetches %d", healthyCalls.Load())
	}
}

func TestIPFSDistinctCIDsFetchConcurrentlyAndGatesDrain(t *testing.T) {
	release := make(chan struct{})
	var inflight atomic.Int32
	p := newLimitedProxy(&fakeClock{t: time.Unix(1e9, 0)}, func(r *http.Request) (*http.Response, error) {
		inflight.Add(1)
		<-release
		return ipfsResponse(200, "image/png", "pixels"), nil
	})
	p.timeout = 10 * time.Second
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p.ServeHTTP(httptest.NewRecorder(), cidRequest(testCID(100+i), "203.0.113.1"))
		}()
	}
	for deadline := time.Now().Add(2 * time.Second); inflight.Load() < 8 && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	if n := inflight.Load(); n != 8 {
		t.Fatalf("distinct CIDs were serialised: %d in flight", n)
	}
	close(release)
	wg.Wait()
	if len(p.limits.cids) != 0 || p.active.Load() != 0 {
		t.Fatalf("gates leaked: %d cids, active %d", len(p.limits.cids), p.active.Load())
	}
}

func TestIPFSStalledBodyIsCachedAsTimeout(t *testing.T) {
	var calls atomic.Int32
	p := newLimitedProxy(&fakeClock{t: time.Unix(1e9, 0)}, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		pr, pw := io.Pipe()
		go func() { <-r.Context().Done(); pw.CloseWithError(r.Context().Err()) }()
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"image/png"}}, ContentLength: 1000, Body: pr}, nil
	})
	for i := 0; i < 3; i++ {
		w := httptest.NewRecorder()
		p.ServeHTTP(w, cidRequest(testIPFSCID, "203.0.113.1"))
		if w.Code != 502 {
			t.Fatalf("stalled body returned %d", w.Code)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("stalled body fetched %d times, want 1", calls.Load())
	}
}
