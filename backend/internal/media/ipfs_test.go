package media

import (
	"context"
	"encoding/base32"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const testIPFSCID = "QmSRFNTxHizrcoXuNb2oKbkSgKpt6npXw8PN7WEh6hLSbQ"

type ipfsTransport func(*http.Request) (*http.Response, error)

func (fn ipfsTransport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }
func ipfsResponse(status int, mime, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {mime}}, ContentLength: int64(len(body)), Body: io.NopCloser(strings.NewReader(body))}
}
func ipfsRequest(method, suffix string) *http.Request {
	return httptest.NewRequest(method, "https://api.aggro.pro/ipfs/"+testIPFSCID+suffix, nil)
}
func TestIPFSReferenceValidation(t *testing.T) {
	v1 := "b" + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(append([]byte{1, 112, 18, 32}, make([]byte, 32)...)))
	for _, content := range []string{testIPFSCID, v1, testIPFSCID + "/folder/my%20file.png", testIPFSCID + "/%E2%82%AC.png"} {
		if !ValidIPFSReference(content, "filename=some%2Bfile+name.png") {
			t.Errorf("rejected %q", content)
		}
	}
	for _, content := range []string{"", testIPFSCID + "/", testIPFSCID + "//x", testIPFSCID + "/..", testIPFSCID + "/%2e%2e", testIPFSCID + "/%252e%252e", testIPFSCID + "/%252fetc", testIPFSCID + "/%5csecret", testIPFSCID + "/%00", testIPFSCID + "/%c2%80", testIPFSCID + "/%FF", testIPFSCID + "/%", testIPFSCID + "/x?url=evil", testIPFSCID + "/x#h", "https://evil.test/ipfs/" + testIPFSCID, "Qm" + strings.Repeat("1", 44), strings.ToUpper(v1), v1 + "a", testIPFSCID + "/" + strings.Repeat("a", 2048)} {
		if ValidIPFSReference(content, "") {
			t.Errorf("accepted %q", content)
		}
	}
	for _, query := range []string{"url=https://evil.test", "token=secret", "filename=x&token=y", "filename=x&filename=y", "filename=", "filename=%", "filename=%00", "filename=x;y", "filename=a b", "filename=a\\b", "file%6eame=x&filename=y"} {
		if ValidIPFSReference(testIPFSCID, query) {
			t.Errorf("accepted query %q", query)
		}
	}
}
func TestIPFSPublicOnlySuccessAndHeaderBoundary(t *testing.T) {
	calls := 0
	p := IPFSProxy{Transport: ipfsTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != publicIPFSUpstream+testIPFSCID+"/a%20b.png?filename=A%2Bb+File.png" || r.Header.Get("x-pinata-gateway-token") != "" {
			t.Errorf("wrong public request %s %v", r.URL, r.Header)
		}
		if r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" {
			t.Error("client credential forwarded")
		}
		deadline, ok := r.Context().Deadline()
		if !ok || time.Until(deadline) > 15*time.Second {
			t.Error("public request lacks 15s timeout")
		}
		res := ipfsResponse(200, "image/png; charset=utf-8", "pixels")
		res.Header.Set("Set-Cookie", "secret=private-key")
		res.Header.Set("Location", "https://evil.test/?private-key")
		res.Header.Set("ETag", `"immutable"`)
		res.Header.Set("Cache-Control", "private, max-age=60")
		res.Header.Set("Accept-Ranges", "bytes")
		return res, nil
	})}
	req := ipfsRequest("GET", "/a%20b.png?filename=A%2Bb+File.png")
	req.Header.Set("Cookie", "user=session")
	req.Header.Set("Authorization", "Bearer client")
	req.Header.Set("x-pinata-gateway-token", "client-key")
	w := httptest.NewRecorder()
	p.ServeHTTP(w, req)
	if calls != 1 || w.Code != 200 || w.Body.String() != "pixels" {
		t.Fatalf("wrong response %d %s, calls=%d", w.Code, w.Body, calls)
	}
	if w.Header().Get("Set-Cookie") != "" || w.Header().Get("Location") != "" || strings.Contains(w.Header().Get("Content-Security-Policy"), "allow-same-origin") || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("unsafe response headers")
	}
	// The CID and path fix the bytes and the validated filename query is part of
	// the URL, so the response is immutable regardless of upstream directives.
	if w.Header().Get("Cache-Control") != ipfsImmutableCache || w.Header().Get("ETag") != `"immutable"` {
		t.Fatal("bad caching headers")
	}
}

// The storefront sends spaces and non-ASCII path text percent-encoded once. The
// API validates them and reaches upstream with exactly those bytes, never
// double-encoded.
func TestIPFSEncodedPathsReachUpstreamEncodedOnce(t *testing.T) {
	for _, tail := range []string{"/a%20b.png", "/%C3%A1rtwork.png", "/a%20(1).png", "/a%20b.png?filename=a%20b.png"} {
		path, query, _ := strings.Cut(tail, "?")
		if !ValidIPFSReference(testIPFSCID+path, query) {
			t.Errorf("rejected %q", tail)
		}
		var got string
		p := IPFSProxy{Transport: ipfsTransport(func(r *http.Request) (*http.Response, error) {
			got = r.URL.String()
			return ipfsResponse(200, "image/png", "pixels"), nil
		})}
		w := httptest.NewRecorder()
		p.ServeHTTP(w, ipfsRequest("GET", tail))
		if w.Code != 200 || got != publicIPFSUpstream+testIPFSCID+tail {
			t.Errorf("%q: status %d upstream %q", tail, w.Code, got)
		}
	}
}
func TestIPFSPublicFailureIsSanitizedWithoutRetry(t *testing.T) {
	for _, failure := range []string{"429", "403", "redirect", "network", "timeout", "mime", "oversize", "read", "empty", "empty-chunked", "encoding", "range"} {
		t.Run(failure, func(t *testing.T) {
			calls := 0
			p := IPFSProxy{Transport: ipfsTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.Host != "gateway.pinata.cloud" || r.Header.Get("x-pinata-gateway-token") != "" {
					t.Error("request did not use credential-free public gateway")
				}
				res := ipfsResponse(200, "image/png", "upstream-private-details")
				res.Header.Set("Set-Cookie", "upstream-private-details")
				switch failure {
				case "network":
					return nil, errors.New("upstream-private-details")
				case "timeout":
					return nil, context.DeadlineExceeded
				case "429":
					res.StatusCode = 429
				case "403":
					res.StatusCode = 403
				case "redirect":
					res.StatusCode = 302
					res.Header.Set("Location", "https://evil.test/?upstream-private-details")
				case "mime":
					res.Header.Set("Content-Type", "application/x-unknown")
				case "oversize":
					res.ContentLength = maxIPFSBytes + 1
				case "read":
					res.ContentLength = 50
				case "empty", "empty-chunked":
					res = ipfsResponse(200, "image/png", "")
					if failure == "empty-chunked" {
						res.ContentLength = -1
					}
				case "encoding":
					res.Header.Set("Content-Encoding", "gzip")
				case "range":
					res.StatusCode = 206
					res.Header.Set("Content-Range", "bytes 0-0/1")
				}
				return res, nil
			})}
			for _, method := range []string{"GET", "HEAD"} {
				// HEAD has no body to validate, so only GET exercises early body errors.
				if method == "HEAD" && (failure == "read" || failure == "empty" || failure == "empty-chunked") {
					continue
				}
				calls = 0
				w := httptest.NewRecorder()
				p.ServeHTTP(w, ipfsRequest(method, ""))
				if calls != 1 || w.Code != 502 || strings.Contains(w.Body.String(), "upstream-private-details") || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Set-Cookie") != "" || w.Header().Get("Location") != "" {
					t.Fatalf("unsafe %s failure: %d %s calls=%d", method, w.Code, w.Body, calls)
				}
				if method == "HEAD" && w.Body.Len() != 0 {
					t.Fatal("HEAD error returned body")
				}
			}
		})
	}
}
func TestIPFSRangesAndHEAD(t *testing.T) {
	for _, method := range []string{"GET", "HEAD"} {
		for _, rangeValue := range []string{"bytes=2-4", "bytes=2-", "bytes=-3"} {
			t.Run(method+rangeValue, func(t *testing.T) {
				contentRange, body := "bytes 2-4/5", "234"
				if rangeValue == "bytes=-3" {
					contentRange = "bytes 2-4/5"
				}
				p := IPFSProxy{Transport: ipfsTransport(func(r *http.Request) (*http.Response, error) {
					if r.Method != method || r.Header.Get("Range") != rangeValue {
						t.Error("range/method not forwarded")
					}
					res := ipfsResponse(206, "audio/mpeg", body)
					res.Header.Set("Content-Range", contentRange)
					return res, nil
				})}
				req := ipfsRequest(method, "")
				req.Header.Set("Range", rangeValue)
				w := httptest.NewRecorder()
				p.ServeHTTP(w, req)
				if w.Code != 206 || w.Header().Get("Content-Range") != contentRange || w.Header().Get("Content-Length") != "3" || w.Header().Get("Cache-Control") != ipfsImmutableCache {
					t.Fatalf("invalid range reply: %d %v", w.Code, w.Header())
				}
				if method == "HEAD" && w.Body.Len() != 0 {
					t.Fatal("HEAD wrote body")
				}
			})
		}
	}
	for _, raw := range []string{"bytes=0-1,3-4", "bytes=4-2", "bytes=-0", "bytes=67108864-", "bytes=0-67108864", "bytes=0-+1", "items=0-1"} {
		p := IPFSProxy{}
		req := ipfsRequest("GET", "")
		req.Header.Set("Range", raw)
		w := httptest.NewRecorder()
		p.ServeHTTP(w, req)
		if w.Code != 416 || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("bad range %q status %d", raw, w.Code)
		}
	}
}

// Exercise both HTTP hops: a fabricated RoundTripper response does not reproduce
// net/http's HEAD length handling or the downstream server's header generation.
func TestIPFSHEADLengthOverHTTP(t *testing.T) {
	for _, length := range []string{"", "0", "6"} {
		t.Run("upstream-length-"+length, func(t *testing.T) {
			var calls atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "image/png")
				if r.Method == http.MethodHead {
					if length != "" {
						w.Header().Set("Content-Length", length)
					}
					w.WriteHeader(http.StatusOK)
					w.(http.Flusher).Flush()
					return
				}
				_, _ = io.WriteString(w, "pixels")
			}))
			defer upstream.Close()
			transport := &http.Transport{}
			defer transport.CloseIdleConnections()
			proxy := &IPFSProxy{Transport: ipfsTransport(func(r *http.Request) (*http.Response, error) {
				local := r.Clone(r.Context())
				local.URL.Scheme = "http"
				local.URL.Host = upstream.Listener.Addr().String()
				return transport.RoundTrip(local)
			})}
			server := httptest.NewServer(proxy)
			defer server.Close()
			for _, method := range []string{http.MethodGet, http.MethodHead} {
				req, err := http.NewRequest(method, server.URL+"/ipfs/"+testIPFSCID, nil)
				if err != nil {
					t.Fatal(err)
				}
				response, err := server.Client().Do(req)
				if err != nil {
					t.Fatal(err)
				}
				body, err := io.ReadAll(response.Body)
				response.Body.Close()
				if err != nil || response.StatusCode != http.StatusOK {
					t.Fatalf("%s response: status=%d, read error=%v", method, response.StatusCode, err)
				}
				if method == http.MethodGet {
					if string(body) != "pixels" || response.Header.Get("Content-Length") != "6" {
						t.Fatalf("GET lost the nonempty representation: body=%q, headers=%v", body, response.Header)
					}
					continue
				}
				if len(body) != 0 {
					t.Fatal("HEAD returned a body")
				}
				if got := response.Header.Get("Cache-Control"); got != ipfsImmutableCache {
					t.Fatalf("HEAD Cache-Control=%q", got)
				}
				expectedLength := ""
				if length == "6" {
					expectedLength = "6"
				}
				if got := response.Header.Get("Content-Length"); got != expectedLength {
					t.Fatalf("HEAD length=%q, want %q for upstream length %q", got, expectedLength, length)
				}
			}
			if got := calls.Load(); got != 2 {
				t.Fatalf("GET and HEAD used %d upstream requests; expected one each", got)
			}
		})
	}
}

func TestIPFSRejectsMismatchedUpstreamRangeAndAllowsMedia(t *testing.T) {
	for _, contentRange := range []string{"bytes 0-1/5", "bytes 2-4/67108865", "bytes 2-4/*", "bytes 2-4/5 x"} {
		p := IPFSProxy{Transport: ipfsTransport(func(*http.Request) (*http.Response, error) {
			res := ipfsResponse(206, "video/mp4", "234")
			res.Header.Set("Content-Range", contentRange)
			return res, nil
		})}
		req := ipfsRequest("GET", "")
		req.Header.Set("Range", "bytes=2-4")
		w := httptest.NewRecorder()
		p.ServeHTTP(w, req)
		if w.Code != 502 || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("accepted %q", contentRange)
		}
	}
	for _, mime := range []string{"image/svg+xml", "audio/ogg", "video/webm", "text/html", "text/plain", "model/gltf+json", "application/json", "application/octet-stream", "text/css", "application/javascript", "text/javascript", "font/woff2", "application/font-woff"} {
		p := IPFSProxy{Transport: ipfsTransport(func(*http.Request) (*http.Response, error) { return ipfsResponse(200, mime, "media"), nil })}
		w := httptest.NewRecorder()
		p.ServeHTTP(w, ipfsRequest("GET", ""))
		if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Security-Policy"), "sandbox allow-scripts;") {
			t.Errorf("unsupported safe media %s: %d", mime, w.Code)
		}
	}
}
func TestIPFSConcurrencyQueueAndCancellation(t *testing.T) {
	for _, count := range []int{24, 80} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			entered := make(chan struct{}, 80)
			release := make(chan struct{})
			var calls atomic.Int32
			p := IPFSProxy{Transport: ipfsTransport(func(r *http.Request) (*http.Response, error) {
				calls.Add(1)
				entered <- struct{}{}
				select {
				case <-release:
					return ipfsResponse(200, "image/png", "x"), nil
				case <-r.Context().Done():
					return nil, r.Context().Err()
				}
			})}
			var wg sync.WaitGroup
			statuses := make(chan int, count)
			for i := 0; i < count; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					w := httptest.NewRecorder()
					p.ServeHTTP(w, cidRequest(testCID(i), fmt.Sprint(i)))
					statuses <- w.Code
				}()
			}
			for i := 0; i < 16; i++ {
				<-entered
			}
			deadline := time.Now().Add(5 * time.Second)
			for p.active.Load() != int32(count) && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if p.active.Load() != int32(count) || calls.Load() != 16 {
				t.Fatalf("queue not bounded: admitted=%d calls=%d", p.active.Load(), calls.Load())
			}
			if count == 80 {
				w := httptest.NewRecorder()
				p.ServeHTTP(w, cidRequest(testCID(900), "extra"))
				if w.Code != 429 || w.Header().Get("Retry-After") != "1" || w.Header().Get("Cache-Control") != "no-store" || calls.Load() != 16 {
					t.Fatal("81st request not rejected")
				}
			}
			// A queued cancellation releases admission without reaching the gateway.
			if count == 24 {
				ctx, cancel := context.WithCancel(context.Background())
				done := make(chan int, 1)
				go func() {
					w := httptest.NewRecorder()
					p.ServeHTTP(w, cidRequest(testCID(901), "extra").WithContext(ctx))
					if w.Header().Get("Cache-Control") != "no-store" {
						t.Error("queued cancellation was cacheable")
					}
					done <- w.Code
				}()
				cancel()
				if <-done != 502 || calls.Load() != 16 {
					t.Fatal("queued cancellation reached gateway")
				}
			}
			close(release)
			wg.Wait()
			close(statuses)
			for status := range statuses {
				if status != 200 {
					t.Errorf("normal queued request status %d", status)
				}
			}
			if p.active.Load() != 0 || calls.Load() != int32(count) {
				t.Fatal("admission leaked or request dropped")
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	calls := 0
	p := IPFSProxy{Transport: ipfsTransport(func(r *http.Request) (*http.Response, error) { calls++; return nil, r.Context().Err() })}
	w := httptest.NewRecorder()
	p.ServeHTTP(w, ipfsRequest("GET", "").WithContext(ctx))
	if w.Code != 502 || w.Header().Get("Cache-Control") != "no-store" || p.active.Load() != 0 || calls != 0 {
		t.Fatal("cancelled request did not release admission")
	}
}

type repeatIPFSReader struct{ left int64 }

func (r *repeatIPFSReader) Read(b []byte) (int, error) {
	if r.left == 0 {
		return 0, io.EOF
	}
	n := int(min(int64(len(b)), r.left))
	clear(b[:n])
	r.left -= int64(n)
	return n, nil
}

type countIPFSWriter struct {
	header http.Header
	n      int64
	status int
}

func (w *countIPFSWriter) Header() http.Header         { return w.header }
func (w *countIPFSWriter) WriteHeader(s int)           { w.status = s }
func (w *countIPFSWriter) Write(b []byte) (int, error) { w.n += int64(len(b)); return len(b), nil }
func TestIPFSStreamingCapsAndTruncationAbort(t *testing.T) {
	for _, test := range []struct {
		name           string
		length, actual int64
		abort          bool
	}{{"bounded unknown", -1, 65537, false}, {"oversize unknown", -1, maxIPFSBytes + 1, true}, {"truncated known", 65537, 40000, true}} {
		t.Run(test.name, func(t *testing.T) {
			calls := 0
			p := IPFSProxy{Transport: ipfsTransport(func(*http.Request) (*http.Response, error) {
				calls++
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"video/mp4"}}, ContentLength: test.length, Body: io.NopCloser(&repeatIPFSReader{left: test.actual})}, nil
			})}
			w := &countIPFSWriter{header: make(http.Header)}
			aborted := false
			func() {
				defer func() {
					if recoverValue := recover(); recoverValue != nil {
						if recoverValue != http.ErrAbortHandler {
							panic(recoverValue)
						}
						aborted = true
					}
				}()
				p.ServeHTTP(w, ipfsRequest("GET", ""))
			}()
			if aborted != test.abort || w.n > maxIPFSBytes || calls != 1 {
				t.Fatalf("stream boundary aborted=%v bytes=%d calls=%d", aborted, w.n, calls)
			}
		})
	}
}
func TestIPFSPublicRequestTimeout(t *testing.T) {
	// Exercise the production context boundary with a short deadline; the public
	// request uses fifteen seconds, asserted by the request tests above.
	p := IPFSProxy{Transport: ipfsTransport(func(r *http.Request) (*http.Response, error) { <-r.Context().Done(); return nil, r.Context().Err() })}
	req := ipfsRequest("GET", "")
	_, err := fetchUpstream(req, ipfsRange{}, upstreamSpec{url: publicIPFSUpstream + testIPFSCID, transport: p.Transport, timeout: time.Millisecond, allowMIME: allowedIPFSMIME})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout not enforced: %v", err)
	}
}

func TestIPFSRejectsClientTargetsBeforeNetwork(t *testing.T) {
	calls := 0
	p := IPFSProxy{Transport: ipfsTransport(func(*http.Request) (*http.Response, error) { calls++; return ipfsResponse(200, "image/png", "x"), nil })}
	for _, suffix := range []string{"/%252e%252e", "/%252fsecret", "/%00", "?url=https://evil.test", "?filename=x&token=y", "?filename=x&filename=y"} {
		w := httptest.NewRecorder()
		p.ServeHTTP(w, ipfsRequest("GET", suffix))
		if w.Code != 400 || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("invalid reference %q returned %d", suffix, w.Code)
		}
	}
	if calls != 0 {
		t.Fatal("invalid reference reached upstream")
	}
	w := httptest.NewRecorder()
	p.ServeHTTP(w, ipfsRequest("HEAD", "?token=client"))
	if w.Code != 400 || w.Body.Len() != 0 {
		t.Fatal("HEAD error included a body")
	}
}

func TestIPFSInvalidETagIsDropped(t *testing.T) {
	p := IPFSProxy{Transport: ipfsTransport(func(*http.Request) (*http.Response, error) {
		res := ipfsResponse(200, "image/png", "pixels")
		res.Header.Set("ETag", "invalid-unquoted-etag")
		return res, nil
	})}
	w := httptest.NewRecorder()
	p.ServeHTTP(w, ipfsRequest("GET", ""))
	if w.Code != 200 || w.Header().Get("ETag") != "" {
		t.Fatal("invalid upstream ETag was forwarded")
	}
}
