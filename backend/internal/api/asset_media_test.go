package api

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/media"
	"github.com/benelferink/nft-market/backend/internal/nftcdn"
	"github.com/benelferink/nft-market/backend/internal/store"
)

const (
	assetTestPolicy = "7eae28af2208be856f7a119668ae52a49b73725e326dc16579dcc373"
	assetTestUnit   = assetTestPolicy + "504154415445"
	assetTestFP     = "asset13n25uv0yaf5kus35fm2k86cqy60z58d9xmde92"
)

type assetTransport func(*http.Request) (*http.Response, error)

func (fn assetTransport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func assetPNG(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"image/webp"}, "Etag": {`"abc"`}, "Accept-Ranges": {"bytes"}}, ContentLength: int64(len(body)), Body: io.NopCloser(strings.NewReader(body))}
}

type assetHarness struct {
	server  Server
	lookups atomic.Int32
	calls   atomic.Int32
	last    atomic.Pointer[http.Request]
}

func newAssetHarness(network string, verdict store.AssetImage, upstream func(*http.Request) (*http.Response, error)) *assetHarness {
	h := &assetHarness{}
	h.server = Server{
		Config: config.Config{AllowedOrigins: map[string]bool{"https://aggro.pro": true, "http://localhost:3000": true}},
		NFTCDN: nftcdn.ForNetwork(network, nil),
		IPFS:   &media.IPFSProxy{Transport: assetTransport(func(*http.Request) (*http.Response, error) { return nil, errors.New("IPFS must not be called") })},
		AssetGate: func(context.Context, string) (store.AssetImage, error) {
			h.lookups.Add(1)
			return verdict, nil
		},
	}
	h.server.AssetMedia = &media.AssetProxy{HeaderTimeout: 50 * time.Millisecond, Transport: assetTransport(func(r *http.Request) (*http.Response, error) {
		h.calls.Add(1)
		h.last.Store(r)
		return upstream(r)
	})}
	return h
}

func (h *assetHarness) get(path string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", "https://api.aggro.pro"+path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	func() {
		defer func() {
			if recovered := recover(); recovered != nil && recovered != http.ErrAbortHandler {
				panic(recovered)
			}
		}()
		h.server.Handler().ServeHTTP(w, req)
	}()
	return w
}

func okUpstream(*http.Request) (*http.Response, error) { return assetPNG(200, "pixels"), nil }

func TestAssetRoutePrefersLiteralOverIPFSWildcardAndVariantsMap(t *testing.T) {
	for _, test := range []struct {
		variant, path, query string
		gif                  bool
	}{
		{"thumb256", "/image", "size=256", false}, {"thumb512", "/image", "size=512", false}, {"large", "/image", "size=1024", false}, {"original", "/image", "", false},
		{"thumb256", "/preview", "size=256", true}, {"thumb512", "/preview", "size=512", true}, {"large", "/preview", "size=1024", true}, {"original", "/image", "", true},
	} {
		h := newAssetHarness("preprod", store.AssetImage{Listed: true, GIF: test.gif}, okUpstream)
		w := h.get("/ipfs/asset/"+assetTestUnit+"/"+test.variant, nil)
		up := h.last.Load()
		if w.Code != 200 || w.Body.String() != "pixels" || up == nil {
			t.Fatalf("%s %s: %d", test.variant, test.path, w.Code)
		}
		if up.URL.Host != assetTestFP+".preprod.nftcdn.io" || up.URL.Path != test.path || !strings.HasPrefix(up.URL.RawQuery, test.query) || !strings.Contains(up.URL.RawQuery, "tk=") {
			t.Fatalf("%s: upstream %s", test.variant, up.URL.Redacted())
		}
	}
	h := newAssetHarness("preprod", store.AssetImage{Listed: true}, okUpstream)
	if w := h.get("/ipfs/QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ", nil); w.Code != 502 || h.calls.Load() != 0 {
		t.Fatal("ordinary CID no longer reaches the IPFS proxy")
	}
}

func TestAssetRouteHeadersAndCORS(t *testing.T) {
	h := newAssetHarness("preprod", store.AssetImage{Listed: true}, func(r *http.Request) (*http.Response, error) {
		res := assetPNG(200, "pixels")
		for k, v := range map[string]string{"Content-Security-Policy": "default-src https://x.nftcdn.io", "Set-Cookie": "a=b", "Access-Control-Allow-Origin": "*", "Content-Disposition": "attachment", "Server": "nginx", "Location": "https://evil.nftcdn.io", "X-Served-By": "edge", "Cache-Control": "no-cache", "Vary": "Origin"} {
			res.Header.Set(k, v)
		}
		return res, nil
	})
	w := h.get("/ipfs/asset/"+assetTestUnit+"/thumb256", map[string]string{"Origin": "https://aggro.pro", "Cookie": "s=1", "Referer": "https://aggro.pro/x", "User-Agent": "client", "Authorization": "x", "If-None-Match": `"abc"`, "Range": "bytes=0-2"})
	up := h.last.Load()
	for _, name := range []string{"Cookie", "Referer", "Origin", "Authorization"} {
		if up.Header.Get(name) != "" {
			t.Errorf("client %s forwarded upstream", name)
		}
	}
	if up.Header.Get("User-Agent") == "client" || up.Header.Get("If-None-Match") != `"abc"` || up.Header.Get("Range") != "bytes=0-2" {
		t.Errorf("upstream request headers %v", up.Header)
	}
	want := map[string]string{
		"Cache-Control": "public, max-age=86400", "CDN-Cache-Control": "public, max-age=86400", "Content-Type": "image/webp", "Etag": `"abc"`, "Accept-Ranges": "bytes",
		"X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer", "Access-Control-Allow-Origin": "https://aggro.pro", "Content-Length": "6",
	}
	for k, v := range want {
		if w.Header().Get(k) != v {
			t.Errorf("%s = %q want %q", k, w.Header().Get(k), v)
		}
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.HasPrefix(csp, "sandbox") || strings.Contains(csp, "nftcdn") {
		t.Errorf("CSP %q", csp)
	}
	for _, name := range []string{"Set-Cookie", "Content-Disposition", "Server", "Location", "X-Served-By", "Vary", "Access-Control-Allow-Credentials"} {
		if w.Header().Get(name) != "" {
			t.Errorf("upstream %s leaked: %q", name, w.Header().Get(name))
		}
	}
	// No Origin header: still the constant identity and no Vary.
	if w = h.get("/ipfs/asset/"+assetTestUnit+"/thumb256", nil); w.Header().Get("Access-Control-Allow-Origin") != "https://aggro.pro" || w.Header().Get("Vary") != "" {
		t.Error("CORS identity not constant")
	}
	for _, origin := range []string{"https://evil.example", "http://localhost:3000", "null"} {
		before := h.calls.Load()
		if w = h.get("/ipfs/asset/"+assetTestUnit+"/thumb256", map[string]string{"Origin": origin}); w.Code != 403 || h.calls.Load() != before {
			t.Errorf("origin %q: %d", origin, w.Code)
		}
	}
	// Other routes keep their reflected, Vary: Origin behaviour.
	if w = h.get("/health/live", map[string]string{"Origin": "http://localhost:3000"}); w.Header().Get("Access-Control-Allow-Origin") != "http://localhost:3000" || w.Header().Get("Vary") != "Origin" || w.Header().Get("CDN-Cache-Control") != "" {
		t.Errorf("non-media CORS or edge policy changed: %v", w.Header())
	}
}

func TestAssetRouteConditionalAndRange(t *testing.T) {
	h := newAssetHarness("preprod", store.AssetImage{Listed: true}, func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("If-None-Match") != "" {
			res := &http.Response{StatusCode: 304, Header: http.Header{"Etag": {`"abc"`}, "Set-Cookie": {"a=b"}}, Body: http.NoBody}
			return res, nil
		}
		res := assetPNG(206, "ix")
		res.Header.Set("Content-Range", "bytes 0-1/6")
		return res, nil
	})
	w := h.get("/ipfs/asset/"+assetTestUnit+"/original", map[string]string{"If-None-Match": `"abc"`})
	if w.Code != 304 || w.Header().Get("Etag") != `"abc"` || w.Header().Get("Cache-Control") != "public, max-age=86400" || w.Body.Len() != 0 || w.Header().Get("Set-Cookie") != "" {
		t.Fatalf("304 pass-through: %d %v", w.Code, w.Header())
	}
	w = h.get("/ipfs/asset/"+assetTestUnit+"/original", map[string]string{"Range": "bytes=0-1"})
	if w.Code != 206 || w.Header().Get("Content-Range") != "bytes 0-1/6" || w.Body.String() != "ix" {
		t.Fatalf("range: %d %v", w.Code, w.Header())
	}
	for _, rng := range []string{"bytes=0-1,3-4", "items=0-1", "bytes=9-1"} {
		if w = h.get("/ipfs/asset/"+assetTestUnit+"/original", map[string]string{"Range": rng}); w.Code != 416 {
			t.Errorf("range %q: %d", rng, w.Code)
		}
	}
	// A malformed validator is dropped rather than forwarded.
	h.get("/ipfs/asset/"+assetTestUnit+"/original", map[string]string{"If-None-Match": `*, "a"`})
	if h.last.Load().Header.Get("If-None-Match") != "" {
		t.Error("unvalidated If-None-Match forwarded")
	}
}

func TestAssetRouteRejectsBeforeCatalogueOrNetwork(t *testing.T) {
	h := newAssetHarness("preprod", store.AssetImage{Listed: true}, okUpstream)
	for _, path := range []string{
		"/ipfs/asset/" + assetTestUnit + "/huge", "/ipfs/asset/" + assetTestUnit + "/THUMB256", "/ipfs/asset/nothex/thumb256",
		"/ipfs/asset/" + assetTestPolicy[:54] + "/thumb256", "/ipfs/asset/" + assetTestPolicy + "000643b0aa/thumb256", "/ipfs/asset/" + assetTestUnit + "/thumb256/extra",
		"/ipfs/asset/" + assetTestUnit,
	} {
		w := h.get(path, nil)
		if w.Code == 200 || (w.Code != 404 && w.Code != 502 && w.Code != 400) {
			t.Errorf("%s: %d", path, w.Code)
		}
		if strings.Contains(path, "000643b0") && w.Code != 404 {
			t.Errorf("reference token: %d", w.Code)
		}
	}
	if h.lookups.Load() != 0 || h.calls.Load() != 0 {
		t.Fatalf("rejected input reached catalogue=%d network=%d", h.lookups.Load(), h.calls.Load())
	}
	if w := h.get("/ipfs/asset/"+assetTestUnit+"/huge", nil); w.Code != 404 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("bad variant must be an uncacheable 404")
	}
}

func TestAssetCatalogueGateAndCaching(t *testing.T) {
	h := newAssetHarness("preprod", store.AssetImage{}, okUpstream)
	for i := 0; i < 3; i++ {
		w := h.get("/ipfs/asset/"+assetTestUnit+"/thumb256", nil)
		if w.Code != 404 || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("CDN-Cache-Control") != "no-store" {
			t.Fatalf("uncatalogued: %d %v", w.Code, w.Header())
		}
	}
	if h.lookups.Load() != 1 || h.calls.Load() != 0 {
		t.Fatalf("negative verdict not cached or proxied: lookups=%d calls=%d", h.lookups.Load(), h.calls.Load())
	}
	h = newAssetHarness("preprod", store.AssetImage{Listed: true}, okUpstream)
	for i := 0; i < 3; i++ {
		h.get("/ipfs/asset/"+assetTestUnit+"/thumb256", nil)
	}
	if h.lookups.Load() != 1 {
		t.Fatalf("positive verdict not cached: %d", h.lookups.Load())
	}
	h = newAssetHarness("preprod", store.AssetImage{}, okUpstream)
	var attempts atomic.Int32
	h.server.AssetGate = func(context.Context, string) (store.AssetImage, error) {
		if attempts.Add(1) == 1 {
			return store.AssetImage{}, errors.New("db down")
		}
		return store.AssetImage{Listed: true}, nil
	}
	w := h.get("/ipfs/asset/"+assetTestUnit+"/thumb256", nil)
	if w.Code != 503 || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("CDN-Cache-Control") != "no-store" {
		t.Fatalf("lookup failure: %d %v", w.Code, w.Header())
	}
	if w = h.get("/ipfs/asset/"+assetTestUnit+"/thumb256", nil); w.Code != 200 || attempts.Load() != 2 {
		t.Fatalf("failure was cached: %d attempts=%d", w.Code, attempts.Load())
	}
}

func TestAssetGateCacheTTLAndLRUBound(t *testing.T) {
	var c assetGateCache
	now := time.Unix(1000, 0)
	c.now = func() time.Time { return now }
	c.put("a", store.AssetImage{Listed: true})
	if v, ok := c.get("a"); !ok || !v.Listed {
		t.Fatal("fresh entry missing")
	}
	now = now.Add(assetGateTTL - time.Second)
	if _, ok := c.get("a"); !ok {
		t.Fatal("entry expired early")
	}
	now = now.Add(2 * time.Second)
	if _, ok := c.get("a"); ok {
		t.Fatal("entry outlived its TTL")
	}
	for i := 0; i < assetGateEntries+10; i++ {
		c.put(fmt.Sprint(i), store.AssetImage{})
	}
	if c.order.Len() != assetGateEntries || len(c.entries) != assetGateEntries {
		t.Fatalf("size unbounded: %d/%d", c.order.Len(), len(c.entries))
	}
	if _, ok := c.get("0"); ok {
		t.Fatal("least recently used entry survived")
	}
	if _, ok := c.get(fmt.Sprint(assetGateEntries + 9)); !ok {
		t.Fatal("newest entry evicted")
	}
}

func TestAssetFeatureOffWithoutMainnetKey(t *testing.T) {
	h := newAssetHarness("mainnet", store.AssetImage{Listed: true}, okUpstream)
	h.server.NFTCDN = nftcdn.ForNetwork("mainnet", nil)
	w := h.get("/ipfs/asset/"+assetTestUnit+"/thumb256", nil)
	if w.Code != 503 || w.Header().Get("Cache-Control") != "no-store" || h.calls.Load() != 0 || h.lookups.Load() != 0 {
		t.Fatalf("absent key: %d %v", w.Code, w.Header())
	}
}

func TestJSONResponsesIdenticalWithAndWithoutFeature(t *testing.T) {
	on := newAssetHarness("preprod", store.AssetImage{Listed: true}, okUpstream)
	off := newAssetHarness("mainnet", store.AssetImage{Listed: true}, okUpstream)
	off.server.NFTCDN = nil
	for _, path := range []string{"/health/live", "/config", "/no/such/route"} {
		a, b := on.get(path, nil), off.get(path, nil)
		if a.Code != b.Code || !bytes.Equal(a.Body.Bytes(), b.Body.Bytes()) || fmt.Sprint(a.Header()) != fmt.Sprint(b.Header()) {
			t.Errorf("%s differs: %d/%d %q/%q", path, a.Code, b.Code, a.Body, b.Body)
		}
		if a.Header().Get("CDN-Cache-Control") != "" || a.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s caching headers changed: %v", path, a.Header())
		}
	}
}

// Nothing derived from the signed URL, the key or the upstream host may leave
// the process on any path, including each failure.
func TestAssetNoLeakAcrossOutcomes(t *testing.T) {
	var logs bytes.Buffer
	var mu sync.Mutex
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(writerFunc(func(p []byte) (int, error) { mu.Lock(); defer mu.Unlock(); return logs.Write(p) }), &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	leaky := func(r *http.Request) error {
		return &url.Error{Op: "Get", URL: r.URL.String(), Err: fmt.Errorf("dial tcp: lookup %s: no such host", r.URL.Host)}
	}
	huge := assetPNG(200, "x")
	huge.ContentLength = 65 << 20
	for name, test := range map[string]struct {
		upstream func(*http.Request) (*http.Response, error)
		status   int
	}{
		"success": {okUpstream, 200},
		"404": {func(r *http.Request) (*http.Response, error) {
			res := assetPNG(404, "missing "+r.URL.String())
			res.Header.Set("Content-Type", "text/plain")
			return res, nil
		}, 404},
		"500": {func(r *http.Request) (*http.Response, error) { return assetPNG(500, r.URL.String()), nil }, 502},
		"timeout": {func(r *http.Request) (*http.Response, error) {
			<-r.Context().Done()
			return nil, &url.Error{Op: "Get", URL: r.URL.String(), Err: r.Context().Err()}
		}, 502},
		"network": {func(r *http.Request) (*http.Response, error) { return nil, leaky(r) }, 502},
		"redirect": {func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://other.nftcdn.io/x?tk=zzz"}}, Body: http.NoBody}, nil
		}, 502},
		"oversize": {func(*http.Request) (*http.Response, error) { return huge, nil }, 502},
		"bad mime": {func(*http.Request) (*http.Response, error) {
			res := assetPNG(200, "<script>")
			res.Header.Set("Content-Type", "text/html")
			return res, nil
		}, 502},
		"bad content-encoding": {func(*http.Request) (*http.Response, error) {
			res := assetPNG(200, "x")
			res.Header.Set("Content-Encoding", "gzip")
			return res, nil
		}, 502},
	} {
		t.Run(name, func(t *testing.T) {
			h := newAssetHarness("preprod", store.AssetImage{Listed: true}, test.upstream)
			for _, method := range []string{"GET", "HEAD"} {
				req := httptest.NewRequest(method, "https://api.aggro.pro/ipfs/asset/"+assetTestUnit+"/thumb256", nil)
				w := httptest.NewRecorder()
				h.server.Handler().ServeHTTP(w, req)
				if w.Code != test.status {
					t.Fatalf("%s status %d want %d", method, w.Code, test.status)
				}
				blob := w.Body.String()
				for key, values := range w.Header() {
					blob += "\n" + key + ": " + strings.Join(values, ",")
				}
				assertNoLeak(t, "response", blob)
				if test.status != 200 && w.Header().Get("Cache-Control") != "no-store" {
					t.Errorf("failure is cacheable: %v", w.Header())
				}
			}
			mu.Lock()
			captured := logs.String()
			mu.Unlock()
			// The fixed upstream=nftcdn label is the one allowed mention.
			assertNoLeak(t, "log", strings.ReplaceAll(captured, "upstream=nftcdn", ""))
		})
	}
}

type writerFunc func([]byte) (int, error)

func (fn writerFunc) Write(p []byte) (int, error) { return fn(p) }

func assertNoLeak(t *testing.T, where, text string) {
	t.Helper()
	lower := strings.ToLower(text)
	for _, needle := range []string{"tk=", "nftcdn", "asset1", "7foxf"} {
		if strings.Contains(lower, needle) {
			t.Fatalf("%s leaks %q: %s", where, needle, text)
		}
	}
}

func TestAssetStreamTruncationAbortsAndNeverLeaks(t *testing.T) {
	h := newAssetHarness("preprod", store.AssetImage{Listed: true}, func(*http.Request) (*http.Response, error) {
		res := assetPNG(200, "")
		res.ContentLength = 100000
		res.Body = io.NopCloser(io.MultiReader(strings.NewReader(strings.Repeat("a", 40000)), errReader{}))
		return res, nil
	})
	req := httptest.NewRequest("GET", "https://api.aggro.pro/ipfs/asset/"+assetTestUnit+"/large", nil)
	w := httptest.NewRecorder()
	aborted := false
	func() {
		defer func() { aborted = recover() == http.ErrAbortHandler }()
		h.server.Handler().ServeHTTP(w, req)
	}()
	if !aborted {
		t.Fatal("truncated upstream body was not aborted")
	}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("connection reset by peer") }

// One real TLS exchange: the signed request must reach a server that checks
// the host label, path and tk shape, and the client must see none of it.
func TestAssetThroughRealTLSServer(t *testing.T) {
	var seen atomic.Pointer[http.Request]
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen.Store(r.Clone(context.Background()))
		if r.URL.Path == "/image" && r.URL.Query().Get("size") == "256" {
			w.Header().Set("Content-Type", "image/webp")
			w.Header().Set("Content-Security-Policy", "default-src https://x.nftcdn.io")
			w.Header().Set("Set-Cookie", "a=b")
			_, _ = w.Write([]byte("RIFFwebp"))
			return
		}
		http.Redirect(w, r, "https://elsewhere.nftcdn.io/?tk=secret", http.StatusFound)
	}))
	defer upstream.Close()
	pool := x509.NewCertPool()
	pool.AddCert(upstream.Certificate())
	h := newAssetHarness("preprod", store.AssetImage{Listed: true}, nil)
	h.server.AssetMedia = &media.AssetProxy{Transport: &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, upstream.Listener.Addr().String())
		},
		TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "example.com"},
	}}
	w := h.get("/ipfs/asset/"+assetTestUnit+"/thumb256", nil)
	if w.Code != 200 || w.Body.String() != "RIFFwebp" {
		t.Fatalf("TLS exchange: %d %q", w.Code, w.Body.String())
	}
	got := seen.Load()
	if got.Host != assetTestFP+".preprod.nftcdn.io" || !strings.HasSuffix(got.URL.RawQuery, "&tk="+got.URL.Query().Get("tk")) || len(got.URL.Query().Get("tk")) != 43 {
		t.Fatalf("upstream saw %s %s", got.Host, got.URL.RawQuery)
	}
	blob := w.Body.String()
	for key, values := range w.Header() {
		blob += key + strings.Join(values, ",")
	}
	assertNoLeak(t, "TLS response", blob)
	if w = h.get("/ipfs/asset/"+assetTestUnit+"/large", nil); w.Code != 502 || w.Header().Get("Location") != "" {
		t.Fatalf("redirect followed or leaked: %d %v", w.Code, w.Header())
	}
}

// Existing caching policy is unchanged: only /ipfs/asset success opts the edge in.
func TestExistingRoutesCarryNoCDNCacheControl(t *testing.T) {
	h := newAssetHarness("preprod", store.AssetImage{Listed: true}, okUpstream)
	h.server.IPFS = &media.IPFSProxy{Transport: assetTransport(func(*http.Request) (*http.Response, error) { return assetPNG(200, "x"), nil })}
	for _, path := range []string{"/health/live", "/ipfs/QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ"} {
		w := h.get(path, map[string]string{"Origin": "https://aggro.pro"})
		if w.Code != 200 {
			t.Fatalf("%s: %d", path, w.Code)
		}
		if _, present := w.Header()["Cdn-Cache-Control"]; present {
			t.Errorf("%s gained CDN-Cache-Control: %v", path, w.Header())
		}
	}
	if w := h.get("/ipfs/QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ", nil); w.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" || w.Header().Get("Vary") != "Origin" {
		t.Errorf("IPFS caching changed: %v", w.Header())
	}
}

func TestAssetEncodedPathGetsTheSameCORSAsLiteralPath(t *testing.T) {
	h := newAssetHarness("preprod", store.AssetImage{Listed: true}, okUpstream)
	for _, prefix := range []string{"/ipfs/asset/", "/ipfs/%61sset/", "/ipfs/%61%73%73%65%74/"} {
		path := prefix + assetTestUnit + "/thumb256"
		w := h.get(path, map[string]string{"Origin": "http://localhost:3000"})
		if w.Code != 403 || w.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%s: foreign origin got %d %v", path, w.Code, w.Header())
		}
		w = h.get(path, nil)
		if w.Code != 200 || w.Header().Get("Access-Control-Allow-Origin") != "https://aggro.pro" || w.Header().Get("Vary") != "" {
			t.Errorf("%s: %d %v", path, w.Code, w.Header())
		}
	}
}

func TestAssetSVGIsServedUnderScriptFreeCSP(t *testing.T) {
	h := newAssetHarness("preprod", store.AssetImage{Listed: true}, func(*http.Request) (*http.Response, error) {
		res := assetPNG(200, `<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
		res.Header.Set("Content-Type", "image/svg+xml")
		return res, nil
	})
	w := h.get("/ipfs/asset/"+assetTestUnit+"/original", nil)
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/svg+xml" {
		t.Fatalf("SVG not served: %d %v", w.Code, w.Header())
	}
	const want = "sandbox; default-src 'none'; img-src data:; style-src 'unsafe-inline'"
	if csp := w.Header().Get("Content-Security-Policy"); csp != want {
		t.Errorf("CSP %q", csp)
	}
	bad := newAssetHarness("preprod", store.AssetImage{Listed: true}, func(*http.Request) (*http.Response, error) { return assetPNG(500, "x"), nil })
	if csp := bad.get("/ipfs/asset/"+assetTestUnit+"/original", nil).Header().Get("Content-Security-Policy"); csp != want {
		t.Errorf("502 CSP %q", csp)
	}
}

func TestAssetColdLookupsAreCoalescedAndSerialized(t *testing.T) {
	var lookups, inflight, peak atomic.Int32
	enter := func() {
		n := inflight.Add(1)
		for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
		}
	}
	h := newAssetHarness("preprod", store.AssetImage{Listed: true}, okUpstream)
	h.server.AssetGate = func(context.Context, string) (store.AssetImage, error) {
		lookups.Add(1)
		enter()
		time.Sleep(100 * time.Millisecond)
		inflight.Add(-1)
		return store.AssetImage{Listed: true}, nil
	}
	handler := h.server.Handler()
	var wg sync.WaitGroup
	codes := make(chan int, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequest("GET", "https://api.aggro.pro/ipfs/asset/"+assetTestUnit+"/thumb256", nil))
			codes <- w.Code
		}()
	}
	wg.Wait()
	close(codes)
	for code := range codes {
		if code != 200 {
			t.Fatalf("status %d", code)
		}
	}
	if lookups.Load() != 1 {
		t.Fatalf("20 cold requests caused %d lookups", lookups.Load())
	}
	// Distinct cold units never overlap on the two-connection pool.
	h2 := newAssetHarness("preprod", store.AssetImage{Listed: true}, okUpstream)
	h2.server.AssetGate = func(context.Context, string) (store.AssetImage, error) {
		enter()
		time.Sleep(20 * time.Millisecond)
		inflight.Add(-1)
		return store.AssetImage{Listed: true}, nil
	}
	peak.Store(0)
	handler = h2.server.Handler()
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			unit := assetTestPolicy + fmt.Sprintf("%02x", i)
			handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "https://api.aggro.pro/ipfs/asset/"+unit+"/thumb256", nil))
		}(i)
	}
	wg.Wait()
	if peak.Load() != 1 {
		t.Fatalf("lookups overlapped: %d", peak.Load())
	}
}

func TestAssetSlowLookupTimesOutUncached(t *testing.T) {
	h := newAssetHarness("preprod", store.AssetImage{Listed: true}, okUpstream)
	h.server.AssetGate = func(ctx context.Context, _ string) (store.AssetImage, error) {
		<-ctx.Done()
		return store.AssetImage{}, ctx.Err()
	}
	started := time.Now()
	w := h.get("/ipfs/asset/"+assetTestUnit+"/thumb256", nil)
	if w.Code != 503 || w.Header().Get("Cache-Control") != "no-store" || time.Since(started) > 4*time.Second {
		t.Fatalf("slow lookup: %d after %v", w.Code, time.Since(started))
	}
	if _, cached := h.server.assetGate.get(assetTestUnit); cached {
		t.Fatal("timeout was cached")
	}
}
