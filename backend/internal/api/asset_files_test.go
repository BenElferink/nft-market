package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/indexer"
	"github.com/benelferink/nft-market/backend/internal/store"
)

const filesBase = "/ipfs/asset/" + assetTestUnit + "/files/"

func fileUpstream(contentType, body string) func(*http.Request) (*http.Response, error) {
	return func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, ContentLength: int64(len(body)), Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{
			"Content-Type":                {contentType},
			"Content-Security-Policy":     {"default-src 'self' 'unsafe-inline' 'unsafe-eval' data: blob:"},
			"Access-Control-Allow-Origin": {"*"},
			"Accept-Ranges":               {"bytes"},
			"Set-Cookie":                  {"a=b"},
		}}, nil
	}
}

// filesHarness serves index as the unit's files[k] to nftcdn index mapping.
func filesHarness(index []int16, upstream func(*http.Request) (*http.Response, error)) *assetHarness {
	h := newAssetHarness("preprod", store.AssetImage{Listed: true}, upstream)
	h.server.AssetFilesGate = func(context.Context, string) (store.AssetImage, error) {
		h.lookups.Add(1)
		return store.AssetImage{Listed: true, FileIndex: index}, nil
	}
	return h
}

func TestAssetFileIndexMapping(t *testing.T) {
	const a, b, c = "https://gateway.pinata.cloud/ipfs/QmA/a.png", "https://gateway.pinata.cloud/ipfs/QmB/index.html", "https://gateway.pinata.cloud/ipfs/QmC/c.mp3"
	// Raw on-chain files: [html (object), image (bare string), audio (object, src chunks)].
	metadata := `{"files":[{"src":"ipfs://QmB/index.html","mediaType":"text/html"},"ipfs://QmA/a.png",{"src":["ipfs://QmC/","c.mp3"],"mediaType":"audio/mpeg"}]}`
	for name, test := range map[string]struct {
		files, metadata string
		want            []int16
	}{
		// The indexer synthesizes files[0] from the image and dedups by src, so
		// positions differ from the on-chain array.
		"synthesized image first": {fmt.Sprintf(`[{"src":%q},{"src":%q},{"src":%q}]`, a, b, c), metadata, []int16{1, 0, 2}},
		// Rows written before ipfs:// references hold gateway URLs; rows written
		// after hold ipfs://. Both must map, including a mix in one catalogue.
		"old gateway-form catalogue":             {fmt.Sprintf(`[{"src":%q},{"src":%q},{"src":%q}]`, a, b, c), metadata, []int16{1, 0, 2}},
		"new ipfs-form catalogue":                {`[{"src":"ipfs://QmA/a.png"},{"src":"ipfs://QmB/index.html"},{"src":"ipfs://QmC/c.mp3"}]`, metadata, []int16{1, 0, 2}},
		"mixed-form catalogue":                   {fmt.Sprintf(`[{"src":%q},{"src":"ipfs://QmB/index.html"}]`, a), metadata, []int16{1, 0}},
		"old form with filename":                 {`[{"src":"https://gateway.pinata.cloud/ipfs/QmA/a.png?filename=a.png"}]`, `{"files":["ipfs://QmA/a.png?filename=a.png"]}`, []int16{0}},
		"synthesized image absent from metadata": {fmt.Sprintf(`[{"src":"https://gateway.pinata.cloud/ipfs/QmZ/z.png"},{"src":%q}]`, b), metadata, []int16{-1, 0}},
		"metadata files not an array":            {fmt.Sprintf(`[{"src":%q}]`, a), `{"files":{"src":"ipfs://QmA/a.png"}}`, []int16{-1}},
		"no metadata":                            {fmt.Sprintf(`[{"src":%q}]`, a), `{}`, []int16{-1}},
		"first of duplicate sources":             {fmt.Sprintf(`[{"src":%q}]`, a), `{"files":["ipfs://QmA/a.png","ipfs://QmA/a.png"]}`, []int16{0}},
		"empty src":                              {`[{"mime":"x"}]`, metadata, []int16{-1}},
		"invalid json":                           {`nope`, metadata, nil},
	} {
		t.Run(name, func(t *testing.T) {
			got := assetFileIndex([]byte(test.files), []byte(test.metadata))
			if fmt.Sprint(got) != fmt.Sprint(test.want) {
				t.Fatalf("got %v want %v", got, test.want)
			}
		})
	}
}

// Rows written before ipfs:// references are the legacy gateway prefix plus the
// raw on-chain content verbatim, so paths that need escaping must still map.
func TestAssetFileIndexMapsLegacyRowsWithEscapedPaths(t *testing.T) {
	const legacy = "https://gateway.pinata.cloud/ipfs/"
	for _, name := range []string{"a b.mp3", "ártwork.mp3", "a (1).mp3", "a#b.mp3", "a%zz.mp3", "a%20b.mp3", "a%2Fb.mp3", "a?filename=a b.mp3"} {
		raw := "QmA/" + name
		metadata, _ := json.Marshal(map[string]any{"files": []any{"ipfs://QmOther/x.png", "ipfs://" + raw}})
		for form, src := range map[string]string{"legacy": legacy + raw, "ref": "ipfs://" + raw} {
			files, _ := json.Marshal([]map[string]string{{"src": src}})
			if got := assetFileIndex(files, metadata); fmt.Sprint(got) != "[1]" {
				t.Errorf("%s %q: got %v want [1]", form, name, got)
			}
		}
		other, _ := json.Marshal([]map[string]string{{"src": legacy + "QmA/different.mp3"}})
		if got := assetFileIndex(other, metadata); fmt.Sprint(got) != "[-1]" {
			t.Errorf("%q: different file mapped: %v", name, got)
		}
	}
}

func TestAssetFileHTMLHeadersAndSigning(t *testing.T) {
	h := filesHarness([]int16{-1, 3, 7}, fileUpstream("text/html; charset=utf-8", "<html></html>"))
	for _, tail := range []string{"1/", "2/inner/page.html"} {
		w := h.get(filesBase+tail, nil)
		if w.Code != 200 || w.Body.String() != "<html></html>" {
			t.Fatalf("%s: %d %q", tail, w.Code, w.Body.String())
		}
		csp := w.Header().Get("Content-Security-Policy")
		if !strings.HasPrefix(csp, "sandbox allow-scripts;") || strings.Contains(csp, "'self'") || strings.Contains(csp, "unsafe-eval") {
			t.Errorf("CSP is not the ipfs sandbox policy: %q", csp)
		}
		for key, want := range map[string]string{
			"Referrer-Policy": "strict-origin", "Access-Control-Allow-Origin": "null", "X-Content-Type-Options": "nosniff",
			"Cache-Control": "public, max-age=86400", "CDN-Cache-Control": "public, max-age=86400", "Content-Type": "text/html",
		} {
			if got := w.Header().Get(key); got != want {
				t.Errorf("%s = %q want %q", key, got, want)
			}
		}
		if w.Header().Get("Vary") != "" || w.Header().Get("Set-Cookie") != "" {
			t.Errorf("unexpected Vary or cookie: %v", w.Header())
		}
	}
	// The whole sub-path is signed and mapped to nftcdn's index, never ours.
	up := h.last.Load()
	if up.URL.Host != assetTestFP+".preprod.nftcdn.io" || up.URL.Path != "/files/7/inner/page.html" || !strings.HasPrefix(up.URL.RawQuery, "tk=") || len(up.URL.RawQuery) < 40 {
		t.Errorf("upstream %s %s?%s", up.URL.Host, up.URL.Path, up.URL.RawQuery)
	}
	for _, header := range []string{"Origin", "Referer", "Cookie"} {
		if up.Header.Get(header) != "" {
			t.Errorf("upstream got %s", header)
		}
	}
}

func TestAssetFileNonHTMLKeepsNoReferrerAndNoSniff(t *testing.T) {
	h := filesHarness([]int16{0}, fileUpstream("application/javascript", "1+1"))
	w := h.get(filesBase+"0/app.js", nil)
	if w.Code != 200 || w.Header().Get("Referrer-Policy") != "no-referrer" || w.Header().Get("Access-Control-Allow-Origin") != "null" {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
	for _, bad := range []string{"application/x-msdownload", "application/zip", "text/x-evil"} {
		h := filesHarness([]int16{0}, fileUpstream(bad, "x"))
		if w := h.get(filesBase+"0", nil); w.Code != 502 || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s served: %d", bad, w.Code)
		}
	}
}

func TestAssetFileCORSOnlyOnFilesPaths(t *testing.T) {
	h := filesHarness([]int16{0}, fileUpstream("audio/mpeg", "mp3"))
	h.server.AssetGate = func(context.Context, string) (store.AssetImage, error) { return store.AssetImage{Listed: true}, nil }
	h.server.AssetMedia.Transport = assetTransport(func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, "/files/") {
			return fileUpstream("audio/mpeg", "mp3")(r)
		}
		return assetPNG(200, "pixels"), nil
	})
	image := "/ipfs/asset/" + assetTestUnit + "/thumb256"
	for _, test := range []struct {
		name, path, origin string
		status             int
		acao               string
	}{
		{"file without origin", filesBase + "0", "", 200, "null"},
		{"file with null origin", filesBase + "0/x.js", "null", 200, "null"},
		{"file with storefront origin", filesBase + "0", "https://aggro.pro", 200, "null"},
		{"file with other origin", filesBase + "0", "https://evil.example", 403, ""},
		{"image without origin", image, "", 200, "https://aggro.pro"},
		{"image with storefront origin", image, "https://aggro.pro", 200, "https://aggro.pro"},
		{"image with null origin", image, "null", 403, ""},
		{"encoded asset segment", "/ipfs/%61sset/" + assetTestUnit + "/files/0", "null", 200, "null"},
	} {
		headers := map[string]string{}
		if test.origin != "" {
			headers["Origin"] = test.origin
		}
		w := h.get(test.path, headers)
		if w.Code != test.status || w.Header().Get("Access-Control-Allow-Origin") != test.acao {
			t.Errorf("%s: %d acao=%q want %d %q", test.name, w.Code, w.Header().Get("Access-Control-Allow-Origin"), test.status, test.acao)
		}
	}
	// A null-origin read is not extended to any other route.
	if w := h.get("/health/live", map[string]string{"Origin": "null"}); w.Code != 403 {
		t.Errorf("null origin on a JSON route: %d", w.Code)
	}
}

func TestAssetFileRangeIsPassedThrough(t *testing.T) {
	var seen string
	h := filesHarness([]int16{0}, func(r *http.Request) (*http.Response, error) {
		seen = r.Header.Get("Range")
		return &http.Response{StatusCode: 206, ContentLength: 4, Body: io.NopCloser(strings.NewReader("data")), Header: http.Header{
			"Content-Type": {"video/mp4"}, "Content-Range": {"bytes 10-13/100"}, "Accept-Ranges": {"bytes"},
		}}, nil
	})
	w := h.get(filesBase+"0", map[string]string{"Range": "bytes=10-13"})
	if w.Code != 206 || seen != "bytes=10-13" || w.Header().Get("Content-Range") != "bytes 10-13/100" || w.Header().Get("Accept-Ranges") != "bytes" || w.Body.String() != "data" {
		t.Fatalf("%d range=%q %v %q", w.Code, seen, w.Header(), w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "public, max-age=86400" {
		t.Errorf("partial content cache: %v", w.Header())
	}
	for _, bad := range []string{"bytes=0-1,5-6", "items=1-2", "bytes=-"} {
		if w := h.get(filesBase+"0", map[string]string{"Range": bad}); w.Code != 416 {
			t.Errorf("range %q: %d", bad, w.Code)
		}
	}
}

func TestAssetFileHotlinkGuardIsNotStrict(t *testing.T) {
	h := filesHarness([]int16{0}, fileUpstream("text/html", "<html></html>"))
	h.server.AssetMedia.Transport = assetTransport(func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, "/files/") {
			return fileUpstream("text/html", "<html></html>")(r)
		}
		return assetPNG(200, "pixels"), nil
	})
	cross := func(extra map[string]string) map[string]string {
		m := map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Dest": "iframe", "Sec-Fetch-Mode": "navigate"}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	image := "/ipfs/asset/" + assetTestUnit + "/thumb256"
	for _, test := range []struct {
		name, path string
		headers    map[string]string
		status     int
	}{
		// Sandboxed documents: opaque origin, no Referer, no Origin.
		{"iframe document without referer", filesBase + "0/", cross(nil), 200},
		{"sub-resource without referer", filesBase + "0/app.js", cross(map[string]string{"Sec-Fetch-Dest": "script", "Sec-Fetch-Mode": "no-cors"}), 200},
		{"sub-resource with null origin", filesBase + "0/data.json", cross(map[string]string{"Origin": "null", "Sec-Fetch-Mode": "cors"}), 200},
		{"storefront referer", filesBase + "0/", cross(map[string]string{"Referer": "https://aggro.pro/asset/x"}), 200},
		{"own origin referer (strict-origin documents)", filesBase + "0/app.js", cross(map[string]string{"Referer": "https://api.aggro.pro/"}), 200},
		{"third party referer", filesBase + "0/", cross(map[string]string{"Referer": "https://evil.example/page"}), 403},
		{"unparseable referer", filesBase + "0/", cross(map[string]string{"Referer": "not a url"}), 403},
		// The image variants stay strict.
		{"image without referer", image, cross(map[string]string{"Sec-Fetch-Dest": "image", "Sec-Fetch-Mode": "no-cors"}), 403},
		{"image with storefront referer", image, cross(map[string]string{"Sec-Fetch-Dest": "image", "Referer": "https://aggro.pro/"}), 200},
	} {
		before := h.calls.Load()
		w := h.get(test.path, test.headers)
		if w.Code != test.status {
			t.Errorf("%s: %d want %d", test.name, w.Code, test.status)
		}
		if test.status == 403 && (h.calls.Load() != before || w.Header().Get("Cache-Control") != "no-store") {
			t.Errorf("%s: blocked request reached upstream or is cacheable", test.name)
		}
	}
}

func TestAssetFileRejectsBeforeUpstream(t *testing.T) {
	h := filesHarness([]int16{0, -1}, fileUpstream("text/html", "x"))
	long := strings.Repeat("a", 1100)
	for name, path := range map[string]string{
		"encoded dot dot":       filesBase + "0/%2e%2e/secret",
		"upper encoded dot dot": filesBase + "0/a/%2E%2E",
		"double encoded":        filesBase + "0/%252e%252e/x",
		"encoded slash":         filesBase + "0/a%2fb",
		"upper encoded slash":   filesBase + "0/a%2Fb",
		"encoded backslash":     filesBase + "0/a%5cb",
		"encoded control":       filesBase + "0/a%00b",
		"encoded newline":       filesBase + "0/a%0ab",
		"empty segment":         filesBase + "0/a//b",
		"too long":              filesBase + "0/" + long,
		"literal backslash":     filesBase + "0/a%5Cb",
		"leading zero index":    filesBase + "00",
		"hex index":             filesBase + "0x1",
		"signed index":          filesBase + "%2b1",
		"huge index":            filesBase + "256",
		"overlong index":        filesBase + "1000/",
		"alpha index":           filesBase + "a/",
		"unmapped index":        filesBase + "1/",
		"index beyond files":    filesBase + "2/",
		"reference token":       "/ipfs/asset/" + strings.Replace(assetTestUnit, assetTestPolicy+"5041", assetTestPolicy+"000643b0", 1) + "/files/0",
		"not hex":               "/ipfs/asset/zz/files/0",
	} {
		w := h.get(path, nil)
		if w.Code != 404 && w.Code/100 != 3 {
			t.Errorf("%s: status %d", name, w.Code)
		}
		if w.Code == 404 && w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: 404 is cacheable", name)
		}
		if h.calls.Load() != 0 {
			t.Fatalf("%s reached the upstream", name)
		}
	}
	// A literal dot-dot is cleaned or refused by the mux and never reaches the upstream.
	h.get(filesBase+"0/../x", nil)
	h.get(filesBase+"0/./x", nil)
	if h.calls.Load() != 0 {
		t.Fatal("dot segments reached the upstream")
	}
}

func TestAssetFileAcceptsSafePaths(t *testing.T) {
	h := filesHarness([]int16{4}, fileUpstream("image/png", "png"))
	for path, want := range map[string]string{
		"0":                         "/files/4",
		"0/":                        "/files/4/",
		"0/a.js":                    "/files/4/a.js",
		"0/img/a%20b.png":           "/files/4/img/a%20b.png",
		"0/sub/":                    "/files/4/sub/",
		"0/a-b_c~d!$&'()*+,;=:@.js": "/files/4/a-b_c~d!$&'()*+,;=:@.js",
	} {
		w := h.get(filesBase+path, nil)
		if w.Code != 200 {
			t.Errorf("%s: %d", path, w.Code)
			continue
		}
		if got := h.last.Load().URL.EscapedPath(); got != want {
			t.Errorf("%s: upstream path %q want %q", path, got, want)
		}
	}
}

func TestAssetFileCatalogueAndFeatureGates(t *testing.T) {
	h := filesHarness([]int16{0}, fileUpstream("text/html", "x"))
	h.server.AssetFilesGate = func(context.Context, string) (store.AssetImage, error) {
		h.lookups.Add(1)
		return store.AssetImage{}, nil
	}
	if w := h.get(filesBase+"0/", nil); w.Code != 404 || h.calls.Load() != 0 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("uncatalogued: %d calls=%d", w.Code, h.calls.Load())
	}
	h.get(filesBase+"0/", nil)
	if h.lookups.Load() != 1 {
		t.Errorf("negative verdict not cached: %d lookups", h.lookups.Load())
	}
	// The files verdict has its own cache: an image verdict never answers for it.
	h2 := filesHarness([]int16{0}, fileUpstream("text/html", "x"))
	h2.get("/ipfs/asset/"+assetTestUnit+"/thumb256", nil)
	if w := h2.get(filesBase+"0/", nil); w.Code != 200 {
		t.Errorf("files lookup answered from the image cache: %d", w.Code)
	}
	off := filesHarness([]int16{0}, fileUpstream("text/html", "x"))
	off.server.NFTCDN = nil
	if w := off.get(filesBase+"0/", nil); w.Code != 503 || w.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("feature off: %d", w.Code)
	}
	failing := filesHarness([]int16{0}, fileUpstream("text/html", "x"))
	failing.server.AssetFilesGate = func(context.Context, string) (store.AssetImage, error) {
		return store.AssetImage{}, context.DeadlineExceeded
	}
	if w := failing.get(filesBase+"0/", nil); w.Code != 503 {
		t.Errorf("lookup failure: %d", w.Code)
	}
	for _, method := range []string{"POST", "PUT", "DELETE"} {
		req := httptest.NewRequest(method, "https://api.aggro.pro"+filesBase+"0/", nil)
		w := httptest.NewRecorder()
		h.server.Handler().ServeHTTP(w, req)
		if w.Code == 200 {
			t.Errorf("%s served", method)
		}
	}
	// HEAD works and carries no body.
	h3 := filesHarness([]int16{0}, fileUpstream("text/html", "<html>"))
	req := httptest.NewRequest("HEAD", "https://api.aggro.pro"+filesBase+"0/", nil)
	w := httptest.NewRecorder()
	h3.server.Handler().ServeHTTP(w, req)
	if w.Code != 200 || w.Body.Len() != 0 || w.Header().Get("Referrer-Policy") != "strict-origin" {
		t.Errorf("HEAD: %d %v", w.Code, w.Header())
	}
}

func TestAssetFileNoLeakAndBreakerLabel(t *testing.T) {
	var logs bytes.Buffer
	var mu sync.Mutex
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(writerFunc(func(p []byte) (int, error) { mu.Lock(); defer mu.Unlock(); return logs.Write(p) }), &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	// Successes and failures: no response and no log line names the signed URL.
	ok := filesHarness([]int16{0}, fileUpstream("text/html", "<html></html>"))
	w := ok.get(filesBase+"0/", nil)
	blob := w.Body.String()
	for key, values := range w.Header() {
		blob += "\n" + key + ": " + strings.Join(values, ",")
	}
	assertNoLeak(t, "success response", blob)

	bad := filesHarness([]int16{0}, func(r *http.Request) (*http.Response, error) {
		if !strings.Contains(r.URL.Path, "/files/") {
			return assetPNG(200, "pixels"), nil
		}
		return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader(r.URL.String())), Header: http.Header{"Content-Type": {"text/plain"}}}, nil
	})
	for i := 0; i < 30; i++ {
		w := bad.get(filesBase+"0/", nil)
		if w.Code != 502 && w.Code != 503 {
			t.Fatalf("failure status %d", w.Code)
		}
		assertNoLeak(t, "failure response", w.Body.String())
	}
	// The files route has its own breaker: once open it short-circuits files only,
	// and the image route keeps serving.
	calls := bad.calls.Load()
	if w := bad.get(filesBase+"0/", nil); w.Code != 503 || w.Header().Get("Cache-Control") != "no-store" || bad.calls.Load() != calls {
		t.Fatalf("breaker did not open for files: %d calls %d->%d", w.Code, calls, bad.calls.Load())
	}
	bad.server.AssetGate = func(context.Context, string) (store.AssetImage, error) { return store.AssetImage{Listed: true}, nil }
	if w := bad.get("/ipfs/asset/"+assetTestUnit+"/thumb256", nil); w.Code != 200 || w.Body.String() != "pixels" {
		t.Errorf("file failures blacked out the image route: %d", w.Code)
	}
	mu.Lock()
	captured := logs.String()
	mu.Unlock()
	assertNoLeak(t, "log", captured)
	for _, want := range []string{`msg="media upstream failure"`, "upstream=asset", "route=files", `msg="media upstream breaker opened"`} {
		if !strings.Contains(captured, want) {
			t.Errorf("log missing %s:\n%s", want, captured)
		}
	}
	if strings.Contains(captured, "upstream=ipfs") {
		t.Error("files failures labelled as ipfs")
	}
}

// With a database: the catalogue document the indexer really builds (image
// synthesized into files[0], entries deduplicated) maps back to the on-chain index.
func TestAssetFilesVerdictFromIndexerOutput(t *testing.T) {
	db := integrationDB(t)
	raw := map[string]any{
		"name": "Mixed", "image": "ipfs://QmA/a.png", "mediaType": "image/png",
		"files": []any{
			map[string]any{"src": "ipfs://QmB/index.html", "mediaType": "text/html"},
			map[string]any{"src": "ipfs://QmA/a.png", "mediaType": "image/png"}, // duplicates the image
			"ipfs://QmC/c.mp3",
		},
	}
	doc := indexer.Metadata(store.Document(raw))
	unit := strings.Repeat("e", 56) + "6d6978"
	doc["unit"], doc["policyId"], doc["assetName"], doc["quantity"], doc["createdAtSlot"], doc["fetchedAt"] = unit, strings.Repeat("e", 56), "6d6978", "1", int64(1), int64(1)
	if err := store.UpsertAsset(context.Background(), db.Pool, doc); err != nil {
		t.Fatal(err)
	}
	s := &Server{DB: db}
	got, err := s.assetFilesVerdict(context.Background(), unit)
	// Catalogue files: [image, html, mp3]; on-chain: [html, image, mp3].
	if err != nil || !got.Listed || fmt.Sprint(got.FileIndex) != "[1 0 2]" {
		t.Fatalf("%+v err=%v", got, err)
	}
	if got, err := s.assetFilesVerdict(context.Background(), strings.Repeat("e", 56)+"ff"); err != nil || got.Listed {
		t.Fatalf("uncatalogued: %+v err=%v", got, err)
	}
}

// Sixteen file transfers holding their upstream slots must not starve images.
func TestAssetFileStreamsDoNotStarveImages(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, 16)
	h := filesHarness([]int16{0}, func(r *http.Request) (*http.Response, error) {
		if !strings.Contains(r.URL.Path, "/files/") {
			return assetPNG(200, "pixels"), nil
		}
		started <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
		}
		return nil, r.Context().Err()
	})
	h.server.AssetGate = func(context.Context, string) (store.AssetImage, error) { return store.AssetImage{Listed: true}, nil }
	h.server.AssetMedia.HeaderTimeout = time.Minute // the harness default would free the slots after 50 ms
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); h.get(filesBase+"0", nil) }()
	}
	for i := 0; i < 16; i++ {
		<-started
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	req := httptest.NewRequest("GET", "https://api.aggro.pro/ipfs/asset/"+assetTestUnit+"/thumb256", nil).WithContext(ctx)
	w := httptest.NewRecorder()
	h.server.Handler().ServeHTTP(w, req)
	close(release)
	wg.Wait()
	if w.Code != 200 {
		t.Fatalf("image starved by 16 in-flight file transfers: %d", w.Code)
	}
}

// File sub-paths are client-chosen: 403s there never count, and neither files
// 403s nor 503s can open the image breaker.
func TestAssetFileFailuresNeverOpenTheImageBreaker(t *testing.T) {
	for _, status := range []int{403, 503} {
		h := filesHarness([]int16{0}, func(r *http.Request) (*http.Response, error) {
			if !strings.Contains(r.URL.Path, "/files/") {
				return assetPNG(200, "pixels"), nil
			}
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("x")), Header: http.Header{"Content-Type": {"text/plain"}}}, nil
		})
		h.server.AssetGate = func(context.Context, string) (store.AssetImage, error) { return store.AssetImage{Listed: true}, nil }
		for i := 0; i < 40; i++ {
			h.get(filesBase+"0/", nil)
		}
		if w := h.get("/ipfs/asset/"+assetTestUnit+"/thumb256", nil); w.Code != 200 {
			t.Errorf("status %d: image route not serving after file failures: %d", status, w.Code)
		}
		w := h.get(filesBase+"0/", nil)
		if status == 403 && w.Code != 502 {
			t.Errorf("files 403 counted by the files breaker: %d", w.Code)
		}
		if status == 503 && w.Code != 503 {
			t.Errorf("files 503 did not open the files breaker: %d", w.Code)
		}
	}
}

func TestSameHostRefererDoesNotUnlockStrictImages(t *testing.T) {
	h := filesHarness([]int16{0}, fileUpstream("image/webp", "pixels"))
	h.server.AssetGate = func(context.Context, string) (store.AssetImage, error) { return store.AssetImage{Listed: true}, nil }
	headers := map[string]string{"Sec-Fetch-Site": "cross-site", "Sec-Fetch-Dest": "image", "Sec-Fetch-Mode": "no-cors", "Referer": "https://api.aggro.pro/"}
	if w := h.get("/ipfs/asset/"+assetTestUnit+"/thumb256", headers); w.Code != 403 {
		t.Errorf("image with same-host referer: %d", w.Code)
	}
	if w := h.get(filesBase+"0", headers); w.Code != 200 {
		t.Errorf("files with same-host referer: %d", w.Code)
	}
}
