package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/store"
)

func cachedTestRead(s *Server, target string, headers http.Header, fn operation) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", target, nil)
	r.Pattern = "GET /cache-test"
	if headers != nil {
		r.Header = headers.Clone()
	}
	w := httptest.NewRecorder()
	w.Header().Set("Cache-Control", "no-store")
	s.serveCachedRead(w, r, 5*time.Second, fn)
	return w
}

func TestReadCacheHardExpiryETagAndAge(t *testing.T) {
	var calls atomic.Int32
	now := time.Unix(1700000000, 0)
	s := &Server{}
	s.readCache.now = func() time.Time { return now }
	fn := func(*http.Request) (any, error) { return store.Document{"generation": calls.Add(1)}, nil }
	first := cachedTestRead(s, "https://api.example/feed?cursor=a", nil, fn)
	if first.Code != 200 || first.Header().Get("ETag") == "" || !strings.Contains(first.Header().Get("Cache-Control"), "s-maxage=5") {
		t.Fatalf("missing cache headers: %v", first.Header())
	}
	now = now.Add(4 * time.Second)
	second := cachedTestRead(s, "https://api.example/feed?cursor=a", http.Header{"If-None-Match": {`"other", ` + first.Header().Get("ETag")}}, fn)
	if second.Code != 304 || second.Body.Len() != 0 || second.Header().Get("Age") != "4" || second.Header().Get("Date") != first.Header().Get("Date") || calls.Load() != 1 {
		t.Fatalf("fresh conditional read reset age or loaded: status=%d headers=%v calls=%d", second.Code, second.Header(), calls.Load())
	}
	now = now.Add(time.Second)
	third := cachedTestRead(s, "https://api.example/feed?cursor=a", http.Header{"If-None-Match": {first.Header().Get("ETag")}}, fn)
	if third.Code != 200 || third.Header().Get("ETag") == first.Header().Get("ETag") || calls.Load() != 2 {
		t.Fatal("expired representation was served stale")
	}
}

func TestReadCachePreservesExactIdentity(t *testing.T) {
	var calls atomic.Int32
	s := &Server{}
	fn := func(*http.Request) (any, error) { return store.Document{"generation": calls.Add(1)}, nil }
	targets := []string{
		"https://api.example/feed?chain=cardano&venue=aggro&cursor=A&from=1&to=2&asOf=3&unit=aa",
		"https://api.example/feed?chain=midnight&venue=aggro&cursor=A&from=1&to=2&asOf=3&unit=aa",
		"https://api.example/feed?chain=cardano&venue=jpg-v2&cursor=A&from=1&to=2&asOf=3&unit=aa",
		"https://api.example/feed?chain=cardano&venue=aggro&cursor=B&from=1&to=2&asOf=3&unit=aa",
		"https://api.example/feed?chain=cardano&venue=aggro&cursor=A&from=1&to=2&asOf=4&unit=aa",
		"https://api.example/feed?chain=cardano&venue=aggro&cursor=A&from=1&to=2&asOf=3&unit=bb",
		"https://other.example/feed?chain=cardano&venue=aggro&cursor=A&from=1&to=2&asOf=3&unit=aa",
		"https://api.example/feed?chain=cardano&chain=midnight&cursor=A",
		"https://api.example/feed?chain=midnight&chain=cardano&cursor=A",
	}
	for _, target := range targets {
		a := cachedTestRead(s, target, nil, fn)
		b := cachedTestRead(s, target, nil, fn)
		if !bytes.Equal(a.Body.Bytes(), b.Body.Bytes()) {
			t.Fatal("identical request missed")
		}
	}
	if calls.Load() != int32(len(targets)) {
		t.Fatalf("query/host identity crossed: %d", calls.Load())
	}
	cachedTestRead(s, targets[0], http.Header{"Origin": {"https://aggro.pro"}}, fn)
	cachedTestRead(s, targets[0], http.Header{"Origin": {"https://preview.example"}}, fn)
	s.Config.Public.Network = "preprod"
	cachedTestRead(s, targets[0], nil, fn)
	if calls.Load() != int32(len(targets)+3) {
		t.Fatal("origin or network identity crossed")
	}
}

func TestReadCacheAnonymousPolicyAndExcludedRoutes(t *testing.T) {
	for _, route := range []string{"/wallet/{chain}/holdings", "/wallet/{chain}/listings", "/wallet/{chain}/offers", "/assets/{chain}/{unit}/owner", "/config", "/health/live", "/health/ready", "/chain/protocol", "/chain/context", "/chain/transactions/{hash}", "/listings/{id}/auction-bids", "/market/activity-escrows", "/offers/{id}/activity-escrows"} {
		r := httptest.NewRequest("GET", "https://api.example/", nil)
		r.Pattern = "GET " + route
		if anonymousReadTTL(r) != 0 {
			t.Fatalf("critical route cacheable: %s", route)
		}
	}
	cases := []struct {
		method, target string
		headers        http.Header
	}{
		{"POST", "https://api.example/home", nil},
		{"GET", "https://api.example/home", http.Header{"Cookie": {"session=private"}}},
		{"GET", "https://api.example/home", http.Header{"Authorization": {"Bearer private"}}},
		{"GET", "https://api.example/home", http.Header{"Cookie": {""}}},
		{"GET", "https://api.example/home?ownership=live", nil},
		{"GET", "https://api.example/home?ownership=", nil},
		{"GET", "https://api.example/home?bad=%GG", nil},
		{"GET", "https://api.example/home", http.Header{"Cache-Control": {"no-cache"}}},
		{"GET", "https://api.example/home", http.Header{"Cache-Control": {"no-store"}}},
		{"GET", "https://api.example/home", http.Header{"Cache-Control": {"max-age=60", "no-cache"}}},
		{"GET", "https://api.example/home", http.Header{"Cache-Control": {"public", "NO-STORE"}}},
		{"GET", "https://api.example/home", http.Header{"Pragma": {"extension", "no-cache"}}},
		{"GET", "https://api.example/home", http.Header{"Pragma": {"extension, no-cache"}}},
		{"GET", "https://api.example/home", http.Header{"Range": {"bytes=0-1"}}},
		{"HEAD", "https://api.example/home", nil},
	}
	for _, tc := range cases {
		r := httptest.NewRequest(tc.method, tc.target, nil)
		r.Pattern = "GET /home"
		if tc.headers != nil {
			r.Header = tc.headers
		}
		if anonymousReadTTL(r) != 0 {
			t.Fatalf("private/unsupported request cacheable: %s %s %v", tc.method, tc.target, tc.headers)
		}
	}
	r := httptest.NewRequest("GET", "https://api.example/home", nil)
	r.Pattern = "GET /home"
	if anonymousReadTTL(r) != 5*time.Second {
		t.Fatal("market TTL missing")
	}
	r.Pattern = "GET /collections/{chain}/{policy}/mint-image"
	if anonymousReadTTL(r) != 60*time.Second {
		t.Fatal("metadata TTL missing")
	}
	for _, route := range []string{"POST /assets/batch", "POST /collections/batch", "POST /transactions/prepare", "POST /transactions/submit", "POST /loyalty/quote"} {
		r.Method = "POST"
		r.Pattern = route
		if anonymousReadTTL(r) != 0 {
			t.Fatalf("POST cacheable: %s", route)
		}
	}
}

func TestReadCacheHandlerBypassAndCORS(t *testing.T) {
	s := &Server{Config: config.Config{AllowedOrigins: map[string]bool{"https://aggro.pro": true}}}
	var calls atomic.Int32
	fn := func(*http.Request) (any, error) {
		calls.Add(1)
		return store.Document{"listings": []any{}, "offers": []any{}, "sales": []any{}, "collections": []any{}}, nil
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /home", s.wrap(fn, 0))
	handler := s.middleware(mux)
	call := func(headers http.Header) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "https://api.example/home", nil)
		r.Header = headers
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	for i := 0; i < 2; i++ {
		w := call(http.Header{"Origin": {"https://aggro.pro"}})
		if w.Code != 200 || w.Header().Get("Access-Control-Allow-Origin") != "https://aggro.pro" || w.Header().Get("Vary") != "Origin, Accept-Encoding" {
			t.Fatalf("CORS cache representation: %d %v", w.Code, w.Header())
		}
	}
	if calls.Load() != 1 {
		t.Fatal("anonymous reads did not share")
	}
	for _, headers := range []http.Header{
		{"Cookie": {"session=x"}}, {"Authorization": {"Bearer x"}},
		{"Cache-Control": {"max-age=60", "no-cache"}},
		{"Cache-Control": {"public", "no-store"}},
		{"Pragma": {"extension", "no-cache"}},
	} {
		headers.Set("Origin", "https://aggro.pro")
		for i := 0; i < 2; i++ {
			if w := call(headers); w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("credentialed response stored")
			}
		}
	}
	if calls.Load() != 11 {
		t.Fatal("credentialed or explicit bypass reads shared a load")
	}
	if stats := s.PublicReadCacheStats(); stats.Entries != 1 || stats.Misses != 1 || stats.Bypasses != 10 {
		t.Fatalf("explicit bypass hit or populated shared storage: %+v", stats)
	}
	if w := call(http.Header{"Origin": {"https://evil.example"}}); w.Code != 403 || w.Header().Get("Cache-Control") != "no-store" || calls.Load() != 11 {
		t.Fatal("forbidden origin reached shared read")
	}
}

func TestReadCacheErrorsAndPanicsAreNotStored(t *testing.T) {
	s := &Server{}
	calls := 0
	fn := func(*http.Request) (any, error) {
		calls++
		if calls == 1 {
			return nil, unavailable("offline")
		}
		return store.Document{"ok": true}, nil
	}
	first := cachedTestRead(s, "https://api.example/feed", nil, fn)
	second := cachedTestRead(s, "https://api.example/feed", nil, fn)
	if first.Code != 503 || first.Header().Get("Cache-Control") != "no-store" || first.Header().Get("ETag") != "" || second.Code != 200 || calls != 2 {
		t.Fatal("error response cached")
	}
	panicFn := func(*http.Request) (any, error) { panic("contained") }
	if w := cachedTestRead(s, "https://api.example/panic", nil, panicFn); w.Code != 503 {
		t.Fatal("panic did not release waiters")
	}
	if s.PublicReadCacheStats().InFlight != 0 {
		t.Fatal("failed flight retained")
	}
}

func waitCache(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for !condition() {
		select {
		case <-deadline.C:
			t.Fatal("cache wait deadline")
		case <-tick.C:
		}
	}
}

func TestReadCacheCoalescingSurvivesLeaderCancellationAndStopsWithoutWaiters(t *testing.T) {
	s := &Server{}
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	fn := func(r *http.Request) (any, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		select {
		case <-release:
			return store.Document{"ok": true}, nil
		case <-r.Context().Done():
			return nil, r.Context().Err()
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := httptest.NewRequest("GET", "https://api.example/shared", nil).WithContext(ctx)
	r.Pattern = "GET /cache-test"
	firstDone := make(chan struct{})
	go func() { s.serveCachedRead(httptest.NewRecorder(), r, 5*time.Second, fn); close(firstDone) }()
	<-started
	var wg sync.WaitGroup
	var failures atomic.Int32
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if w := cachedTestRead(s, "https://api.example/shared", nil, fn); w.Code != 200 {
				failures.Add(1)
			}
		}()
	}
	waitCache(t, func() bool { return s.PublicReadCacheStats().Coalesced == 12 })
	cancel()
	<-firstDone
	close(release)
	wg.Wait()
	if calls.Load() != 1 || failures.Load() != 0 {
		t.Fatalf("canceled leader affected coalesced readers: calls=%d failures=%d", calls.Load(), failures.Load())
	}
	canceled := make(chan struct{})
	ctx2, cancel2 := context.WithCancel(context.Background())
	r2 := httptest.NewRequest("GET", "https://api.example/abandoned", nil).WithContext(ctx2)
	r2.Pattern = "GET /cache-test"
	entered := make(chan struct{})
	done := make(chan struct{})
	go func() {
		s.serveCachedRead(httptest.NewRecorder(), r2, 5*time.Second, func(r *http.Request) (any, error) {
			close(entered)
			<-r.Context().Done()
			close(canceled)
			return nil, r.Context().Err()
		})
		close(done)
	}()
	<-entered
	cancel2()
	<-done
	<-canceled
	waitCache(t, func() bool { return s.PublicReadCacheStats().InFlight == 0 })
}

func TestReadCacheCompressionUsesSemanticETagAndRespectsGzipExclusion(t *testing.T) {
	s := &Server{}
	fn := func(*http.Request) (any, error) {
		return store.Document{"text": strings.Repeat("compressible ", 500)}, nil
	}
	plain := cachedTestRead(s, "https://api.example/large", nil, fn)
	compressed := cachedTestRead(s, "https://api.example/large", http.Header{"Accept-Encoding": {"gzip"}}, fn)
	reader, err := gzip.NewReader(compressed.Body)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(reader)
	_ = reader.Close()
	if err != nil || !bytes.Equal(body, plain.Body.Bytes()) || compressed.Header().Get("ETag") != plain.Header().Get("ETag") {
		t.Fatal("compressed content changed semantics")
	}
	for _, encoding := range []string{"gzip;q=0", "*;q=1, gzip;q=0", "gzip;q=invalid"} {
		w := cachedTestRead(s, "https://api.example/large", http.Header{"Accept-Encoding": {encoding}}, fn)
		if w.Header().Get("Content-Encoding") != "" {
			t.Fatalf("ignored gzip exclusion: %s", encoding)
		}
	}
	if w := cachedTestRead(s, "https://api.example/large", http.Header{"Accept-Encoding": {"gzip"}, "If-None-Match": {plain.Header().Get("ETag")}}, fn); w.Code != 304 || w.Body.Len() != 0 {
		t.Fatal("semantic ETag failed across compression")
	}
}

func TestReadCacheMemoryAndInflightBounds(t *testing.T) {
	s := &Server{}
	fn := func(*http.Request) (any, error) { return store.Document{"text": strings.Repeat("x", 1000)}, nil }
	for i := 0; i < maxReadCacheEntries+10; i++ {
		cachedTestRead(s, "https://api.example/item?key="+strconv.Itoa(i), nil, fn)
	}
	stats := s.PublicReadCacheStats()
	if stats.Entries > maxReadCacheEntries || stats.Bytes > maxReadCacheBytes {
		t.Fatalf("unbounded cache: %+v", stats)
	}
	var largeCalls atomic.Int32
	large := func(*http.Request) (any, error) {
		largeCalls.Add(1)
		return store.Document{"text": strings.Repeat("x", maxReadCacheEntryBytes+1)}, nil
	}
	cachedTestRead(s, "https://api.example/oversize", nil, large)
	cachedTestRead(s, "https://api.example/oversize", nil, large)
	if largeCalls.Load() != 2 {
		t.Fatal("oversize entry retained")
	}
	holding := &Server{}
	holding.readCache.slotWait = 50 * time.Millisecond
	release := make(chan struct{})
	var wg sync.WaitGroup
	blocked := func(*http.Request) (any, error) { <-release; return store.Document{"ok": true}, nil }
	for i := 0; i < maxReadCacheFlights; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			cachedTestRead(holding, "https://api.example/hold?key="+strconv.Itoa(i), nil, blocked)
		}(i)
	}
	waitCache(t, func() bool { return holding.PublicReadCacheStats().InFlight == maxReadCacheFlights })
	rejected := cachedTestRead(holding, "https://api.example/hold?key=extra", nil, blocked)
	// A read that finds every slot busy waits for one instead of failing at once.
	waited := make(chan *httptest.ResponseRecorder)
	holding.readCache.slotWait = 5 * time.Second
	go func() { waited <- cachedTestRead(holding, "https://api.example/hold?key=waiting", nil, blocked) }()
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()
	if w := <-waited; w.Code != 200 {
		t.Fatalf("read waiting for a load slot = %d, want 200 once a slot freed", w.Code)
	}
	if rejected.Code != 503 || rejected.Header().Get("Retry-After") != "1" || rejected.Header().Get("Cache-Control") != "no-store" || rejected.Body.Len() == 0 {
		t.Fatal("inflight saturation was not bounded and uncached")
	}
	if stats := holding.PublicReadCacheStats(); stats.InFlight != 0 || stats.Rejected != 1 {
		t.Fatalf("retained flight: %+v", stats)
	}
}

func TestReadCacheWireJSONKeepsExactAmounts(t *testing.T) {
	s := &Server{}
	fn := func(*http.Request) (any, error) {
		return store.Document{"amountLovelace": "900719925474099312345", "nativeValue": json.RawMessage(`{"asset":"18446744073709551615"}`)}, nil
	}
	a := cachedTestRead(s, "https://api.example/exact", nil, fn)
	b := cachedTestRead(s, "https://api.example/exact", nil, fn)
	if !bytes.Equal(a.Body.Bytes(), b.Body.Bytes()) || !strings.Contains(b.Body.String(), `"900719925474099312345"`) || !strings.Contains(b.Body.String(), `"18446744073709551615"`) {
		t.Fatal("cached wire rounded integer strings")
	}
}

func TestReadCacheRepeatedConditionalAndEncodingFields(t *testing.T) {
	s := &Server{}
	var calls atomic.Int32
	fn := func(*http.Request) (any, error) {
		calls.Add(1)
		return store.Document{"text": strings.Repeat("same public representation ", 300)}, nil
	}
	plain := cachedTestRead(s, "https://api.example/repeated", nil, fn)
	etag := plain.Header().Get("ETag")
	conditional := cachedTestRead(s, "https://api.example/repeated", http.Header{"If-None-Match": {`"nonmatching"`, etag}}, fn)
	if conditional.Code != http.StatusNotModified || conditional.Body.Len() != 0 || conditional.Header().Get("ETag") != etag {
		t.Fatal("repeated conditional validators failed", conditional.Code, conditional.Body.String())
	}
	compressed := cachedTestRead(s, "https://api.example/repeated", http.Header{"Accept-Encoding": {"identity;q=0", "gzip"}}, fn)
	if compressed.Code != http.StatusOK || compressed.Header().Get("Content-Encoding") != "gzip" || compressed.Header().Get("ETag") != etag {
		t.Fatal("repeated encoding values ignored allowed gzip", compressed.Code, compressed.Header())
	}
	reader, err := gzip.NewReader(compressed.Body)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(reader)
	_ = reader.Close()
	if err != nil || !bytes.Equal(body, plain.Body.Bytes()) {
		t.Fatal("repeated encoding values changed decoded bytes", err)
	}
	if calls.Load() != 1 {
		t.Fatal("conditional/encoding variants changed the semantic cache key", calls.Load())
	}
}

// #373: an expired representation answers in place of a failed reload, for a
// bounded time, and never replaces a successful one.
func TestReadCacheServesLastGoodCopyWhenReloadFails(t *testing.T) {
	now := time.Unix(1700000000, 0)
	s := &Server{}
	s.readCache.now = func() time.Time { return now }
	fail := false
	var calls atomic.Int32
	fn := func(*http.Request) (any, error) {
		calls.Add(1)
		if fail {
			return nil, unavailable("database stalled")
		}
		return store.Document{"generation": calls.Load()}, nil
	}
	good := cachedTestRead(s, "https://api.example/feed", nil, fn)
	if good.Code != 200 {
		t.Fatal(good.Code)
	}
	fail = true
	now = now.Add(5*time.Second + marketStaleIfError - time.Second)
	stale := cachedTestRead(s, "https://api.example/feed", nil, fn)
	if stale.Code != 200 || stale.Body.String() != good.Body.String() || stale.Header().Get("ETag") != good.Header().Get("ETag") || calls.Load() != 2 {
		t.Fatalf("failed reload: status=%d body=%q calls=%d", stale.Code, stale.Body.String(), calls.Load())
	}
	if age, _ := strconv.Atoi(stale.Header().Get("Age")); age <= 5 {
		t.Fatalf("stale copy must carry its true age so shared caches do not store it: Age=%d", age)
	}
	now = now.Add(time.Second)
	if expired := cachedTestRead(s, "https://api.example/feed", nil, fn); expired.Code != 503 {
		t.Fatalf("copy past its stale window = %d, want the error", expired.Code)
	}
	fail = false
	if fresh := cachedTestRead(s, "https://api.example/feed", nil, fn); fresh.Code != 200 || fresh.Body.String() == good.Body.String() {
		t.Fatal("successful reload did not replace the stale copy")
	}
	now = now.Add(6 * time.Second) // expired, still inside its stale window
	again := cachedTestRead(s, "https://api.example/feed", nil, fn)
	if st := s.PublicReadCacheStats(); again.Code != 200 || st.Entries != 1 || st.Bytes != len(again.Body.Bytes()) {
		t.Fatalf("revalidated key double-counted: %+v", st)
	}
	if s.PublicReadCacheStats().Stale != 1 {
		t.Fatalf("stale answers = %d", s.PublicReadCacheStats().Stale)
	}
}

// #373: when the request's own deadline ends before a shared load, the read
// answers (stale copy or 503) instead of returning an empty 200.
func TestReadCacheAnswersWhenTheRequestDeadlineEndsFirst(t *testing.T) {
	s := &Server{}
	release := make(chan struct{})
	defer close(release)
	slow := func(r *http.Request) (any, error) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
		return store.Document{"ok": true}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	r := httptest.NewRequest("GET", "https://api.example/slow", nil).WithContext(ctx)
	r.Pattern = "GET /cache-test"
	w := httptest.NewRecorder()
	s.serveCachedRead(w, r, 5*time.Second, slow)
	if w.Code != 503 || w.Body.Len() == 0 || w.Header().Get("Retry-After") != "1" {
		t.Fatalf("deadline answer = %d %q", w.Code, w.Body.String())
	}
}
