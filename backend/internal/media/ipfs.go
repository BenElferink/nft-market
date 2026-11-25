package media

import (
	"context"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/big"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"
)

const publicIPFSUpstream = "https://gateway.pinata.cloud/ipfs/"
const maxIPFSBytes int64 = 64 << 20

// A CID fixes the bytes behind each path. The validated query is part of the
// URL, so each CID/path/query URL maps to one representation; upstream
// Content-Disposition is not forwarded. Errors stay no-store.
const ipfsImmutableCache = "public, max-age=31536000, immutable"
const ipfsSandbox = "sandbox allow-scripts; default-src 'none'; script-src 'unsafe-inline' https:; style-src 'unsafe-inline' https:; img-src https: data: blob:; media-src https: blob:; font-src https: data:; connect-src https:; object-src 'none'; base-uri 'none'; form-action 'none'"

// IPFSProxy streams from the fixed public gateway without provider credentials.
// Client credentials, hosts, cookies and upstream errors never cross this boundary.
type IPFSProxy struct {
	Transport http.RoundTripper
	admission
	breaker breaker
	limits  ipfsLimits
	timeout time.Duration    // whole-fetch budget; zero means 15 seconds
	now     func() time.Time // negative-cache clock; nil means time.Now
}

// admission bounds concurrent upstream streams: 80 admitted, 16 fetching.
type admission struct {
	active    atomic.Int32
	slotsOnce sync.Once
	slots     chan struct{}
}

// admit counts one request against the 80 admitted or writes the 429. The
// returned func must run when the response is finished.
func (a *admission) admit(w http.ResponseWriter, r *http.Request) (leave func(), ok bool) {
	if a.active.Add(1) > 80 {
		a.active.Add(-1)
		w.Header().Set("Retry-After", "1")
		ipfsError(w, r, 429)
		return nil, false
	}
	return func() { a.active.Add(-1) }, true
}

// enter admits one request and takes an upstream slot, or writes the rejection.
// The release func must run when the response is finished.
func (a *admission) enter(w http.ResponseWriter, r *http.Request) (release func(), ok bool) {
	leave, ok := a.admit(w, r)
	if !ok {
		return nil, false
	}
	slot, ok := a.takeSlot(r)
	if !ok {
		leave()
		ipfsError(w, r, 502)
		return nil, false
	}
	return func() { slot(); leave() }, true
}

// takeSlot waits for one of the 16 upstream slots, held until the response is
// finished. It reports false when the client went away first.
func (a *admission) takeSlot(r *http.Request) (release func(), ok bool) {
	a.slotsOnce.Do(func() { a.slots = make(chan struct{}, 16) })
	select {
	case a.slots <- struct{}{}:
	case <-r.Context().Done():
		return nil, false
	}
	if r.Context().Err() != nil {
		<-a.slots
		return nil, false
	}
	return func() { <-a.slots }, true
}

// ValidIPFSReference validates original encoded paths and optional filenames
// without re-encoding either; it matches the browser's bounded CID/path contract.
func ValidIPFSReference(content, query string) bool {
	if len(content)+len(query) > 4096 || content == "" {
		return false
	}
	cid, path, hasPath := strings.Cut(content, "/")
	if !validIPFSCID(cid) {
		return false
	}
	if hasPath {
		if len(path)+1 > 2048 {
			return false
		}
		for _, segment := range strings.Split(path, "/") {
			if segment == "" {
				return false
			}
			for _, c := range segment {
				if c < 33 || c > 126 || strings.ContainsRune("?#\\", c) {
					return false
				}
			}
			decoded, valid := segment, false
			for i := 0; i < 5; i++ {
				if decoded == "." || decoded == ".." || !utf8.ValidString(decoded) {
					return false
				}
				for _, c := range decoded {
					if unicode.IsControl(c) || c == '/' || c == '\\' {
						return false
					}
				}
				if !strings.Contains(decoded, "%") {
					valid = true
					break
				}
				next, err := url.PathUnescape(decoded)
				if err != nil {
					return false
				}
				decoded = next
			}
			if !valid {
				return false
			}
		}
	}
	if query == "" {
		return true
	}
	for _, c := range query {
		if c < 33 || c > 126 || c == '\\' || c == '#' {
			return false
		}
	}
	if strings.Contains(query, ";") {
		return false
	}
	params, err := url.ParseQuery(query)
	if err != nil || len(params) != 1 || len(params["filename"]) != 1 || params.Get("filename") == "" {
		return false
	}
	for _, c := range params.Get("filename") {
		if unicode.IsControl(c) {
			return false
		}
	}
	return utf8.ValidString(params.Get("filename"))
}
func validIPFSCID(cid string) bool {
	if len(cid) > 256 {
		return false
	}
	if len(cid) == 46 && strings.HasPrefix(cid, "Qm") {
		n := new(big.Int)
		for _, c := range cid {
			digit := strings.IndexRune("123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz", c)
			if digit < 0 {
				return false
			}
			n.Mul(n, big.NewInt(58))
			n.Add(n, big.NewInt(int64(digit)))
		}
		b := n.Bytes()
		return len(b) == 34 && b[0] == 18 && b[1] == 32
	}
	if !strings.HasPrefix(cid, "b") || cid != strings.ToLower(cid) {
		return false
	}
	codec := base32.StdEncoding.WithPadding(base32.NoPadding)
	b, err := codec.DecodeString(strings.ToUpper(cid[1:]))
	if err != nil || "b"+strings.ToLower(codec.EncodeToString(b)) != cid {
		return false
	}
	read := func() uint64 {
		value, n := binary.Uvarint(b)
		if n <= 0 || n > 8 || value > 9007199254740991 || (n > 1 && b[n-1] == 0) {
			return 0
		}
		b = b[n:]
		return value
	}
	if read() != 1 || read() == 0 || read() == 0 {
		return false
	}
	size := read()
	return size > 0 && size <= 128 && size == uint64(len(b))
}

type ipfsRange struct {
	start, end int64
	suffix     bool
}

func parseIPFSRange(raw string) (ipfsRange, bool) {
	if raw == "" {
		return ipfsRange{}, true
	}
	if !strings.HasPrefix(raw, "bytes=") || strings.ContainsAny(raw, ", \t\r\n") {
		return ipfsRange{}, false
	}
	a, b, ok := strings.Cut(strings.TrimPrefix(raw, "bytes="), "-")
	if !ok || (a == "" && b == "") {
		return ipfsRange{}, false
	}
	parse := func(s string) (int64, bool) {
		if s == "" {
			return -1, true
		}
		for _, c := range s {
			if c < '0' || c > '9' {
				return 0, false
			}
		}
		n, e := strconv.ParseInt(s, 10, 64)
		return n, e == nil
	}
	start, ok1 := parse(a)
	end, ok2 := parse(b)
	if !ok1 || !ok2 {
		return ipfsRange{}, false
	}
	if a == "" {
		return ipfsRange{start: -1, end: end, suffix: true}, end > 0 && end <= maxIPFSBytes
	}
	return ipfsRange{start: start, end: end}, start < maxIPFSBytes && (end < 0 || (end >= start && end < maxIPFSBytes))
}
func ipfsError(w http.ResponseWriter, r *http.Request, status int) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", ipfsSandbox)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	if r.Method != "HEAD" {
		_, _ = io.WriteString(w, http.StatusText(status)+"\n")
	}
}
func (p *IPFSProxy) fetchTimeout() time.Duration {
	if p.timeout > 0 {
		return p.timeout
	}
	return 15 * time.Second
}
func (p *IPFSProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Security-Policy", ipfsSandbox)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	raw := r.URL.EscapedPath()
	if (r.Method != "GET" && r.Method != "HEAD") || !strings.HasPrefix(raw, "/ipfs/") || !ValidIPFSReference(strings.TrimPrefix(raw, "/ipfs/"), r.URL.RawQuery) {
		ipfsError(w, r, 400)
		return
	}
	requested, ok := parseIPFSRange(r.Header.Get("Range"))
	if !ok || len(r.Header.Values("Range")) > 1 {
		ipfsError(w, r, 416)
		return
	}
	content := strings.TrimPrefix(raw, "/ipfs/")
	if r.URL.RawQuery != "" {
		content += "?" + r.URL.RawQuery
	}
	cid, ident := ipfsContentID(content)
	deadKey := ipfsDeadKey(ident)
	// A CID/path that recently timed out is refused before it takes anything.
	if p.limits.isDead(deadKey, p.clock()) {
		ipfsError(w, r, 502)
		return
	}
	leave, admitted := p.admit(w, r)
	if !admitted {
		return
	}
	defer leave()
	// Wait for the per-CID fetch permit before taking a shared upstream slot,
	// so waiting requests never hold one: a dead CID occupies at most one slot.
	releaseCID, ok := p.limits.acquire(r.Context(), cid, ipfsPerCIDFetches)
	if !ok {
		ipfsError(w, r, 502)
		return
	}
	released := false
	releaseFetch := func() {
		if !released {
			released = true
			releaseCID()
		}
	}
	defer releaseFetch()
	// Re-check: the fetch we waited behind may have just marked it dead.
	if p.limits.isDead(deadKey, p.clock()) {
		ipfsError(w, r, 502)
		return
	}
	releaseSlot, ok := p.takeSlot(r)
	if !ok {
		ipfsError(w, r, 502)
		return
	}
	defer releaseSlot()
	revalidate := ""
	if values := r.Header.Values("If-None-Match"); len(values) == 1 && validIPFSETag(values[0]) {
		revalidate = values[0]
	}
	res, err := fetchUpstream(r, requested, upstreamSpec{url: publicIPFSUpstream + content, name: "ipfs", transport: p.Transport, timeout: p.fetchTimeout(), allowMIME: allowedIPFSMIME, ifNoneMatch: revalidate, breaker: &p.breaker})
	releaseFetch()
	if err != nil {
		if deadFetch(r, res, err) {
			p.limits.markDead(deadKey, p.clock())
		}
		if err == errUpstreamBreakerOpen {
			ipfsError(w, r, 503)
			return
		}
		ipfsError(w, r, 502)
		return
	}
	defer res.cancel()
	defer res.response.Body.Close()
	cache := func(h http.Header) { h.Set("Cache-Control", ipfsImmutableCache) }
	if res.notModified {
		etag := res.response.Header.Get("ETag")
		if !validIPFSETag(etag) {
			etag = revalidate
		}
		w.Header().Set("ETag", etag)
		cache(w.Header())
		w.WriteHeader(http.StatusNotModified)
		return
	}
	streamUpstream(w, r, res.response, res.first, res.mediaType, res.contentRange, cache)
}

// streamUpstream commits the validated headers and streams the body, aborting
// the connection on truncation so clients never cache a short representation.
func streamUpstream(w http.ResponseWriter, r *http.Request, response *http.Response, first []byte, mediaType, contentRange string, cache func(http.Header)) {
	w.Header().Set("Content-Type", mediaType)
	cache(w.Header())
	// Some gateways report zero for HEAD even when GET returns a nonempty
	// representation. Omit that unproven length rather than cache it as empty.
	if response.ContentLength >= 0 && (r.Method != http.MethodHead || response.ContentLength > 0) {
		w.Header().Set("Content-Length", strconv.FormatInt(response.ContentLength, 10))
	}
	if contentRange != "" {
		w.Header().Set("Content-Range", contentRange)
	}
	if response.Header.Get("Accept-Ranges") == "bytes" {
		w.Header().Set("Accept-Ranges", "bytes")
	}
	if etag := response.Header.Get("ETag"); validIPFSETag(etag) {
		w.Header().Set("ETag", etag)
	}
	w.WriteHeader(response.StatusCode)
	if r.Method == "HEAD" {
		return
	}
	if _, err := w.Write(first); err != nil {
		return
	}
	remaining := maxIPFSBytes - int64(len(first))
	if response.ContentLength >= 0 {
		remaining = response.ContentLength - int64(len(first))
		if _, err := io.CopyN(w, response.Body, remaining); err != nil {
			panic(http.ErrAbortHandler)
		}
	} else {
		// One byte lookahead detects oversized chunked bodies without forwarding it.
		if _, err := io.Copy(w, io.LimitReader(response.Body, remaining)); err != nil {
			panic(http.ErrAbortHandler)
		}
		var extra [1]byte
		n, readErr := response.Body.Read(extra[:])
		if n > 0 || readErr != io.EOF {
			panic(http.ErrAbortHandler)
		}
	}
}

// upstreamSpec describes one fixed upstream fetch. The URL may carry a signature
// and therefore never appears in an error, log or response.
type upstreamSpec struct {
	url           string
	transport     http.RoundTripper
	timeout       time.Duration // whole fetch, including the first body chunk
	headerTimeout time.Duration // zero means none
	allowMIME     func(string) bool
	userAgent     string
	ifNoneMatch   string // a validated ETag; enables passing a 304 through

	distinguishNotFound bool
	name                string   // "ipfs" or "asset"; labels breaker log lines only
	breaker             *breaker // nil disables circuit breaking
}

type upstreamResult struct {
	response            *http.Response
	first               []byte
	mediaType           string
	contentRange        string
	cancel              context.CancelFunc
	notModified         bool
	upstreamStatus      int
	upstreamFailureKind string
}

var errUpstreamNotFound = errors.New("upstream asset not found")
var errUpstreamUnavailable = errors.New("upstream delivery unavailable")
var errUpstreamBreakerOpen = errors.New("upstream breaker open")
var errUpstreamTimeout = fmt.Errorf("upstream delivery timed out: %w", context.DeadlineExceeded)

func fetchUpstream(r *http.Request, requested ipfsRange, spec upstreamSpec) (res upstreamResult, err error) {
	if spec.breaker != nil && !spec.breaker.allow(spec.name) {
		res.upstreamFailureKind = "breaker"
		return res, errUpstreamBreakerOpen
	}
	whole, stopWhole := context.WithTimeout(r.Context(), spec.timeout)
	ctx, stopRequest := context.WithCancel(whole)
	res.cancel = func() { stopRequest(); stopWhole() }
	defer func() {
		if spec.breaker != nil && !(err == errUpstreamBreakerOpen) {
			spec.breaker.observe(spec.name, res, err, r.Context().Err() != nil)
		}
		if err != nil {
			if res.response != nil && res.response.Body != nil {
				res.response.Body.Close()
			}
			res.cancel()
		}
	}()
	upstream, e := http.NewRequestWithContext(ctx, r.Method, spec.url, nil)
	if e != nil {
		err = errUpstreamUnavailable
		res.upstreamFailureKind = "request"
		return
	}
	upstream.Header.Set("Accept-Encoding", "identity")
	if spec.userAgent != "" {
		upstream.Header.Set("User-Agent", spec.userAgent)
	}
	if value := r.Header.Get("Range"); value != "" {
		upstream.Header.Set("Range", value)
	}
	if spec.ifNoneMatch != "" {
		upstream.Header.Set("If-None-Match", spec.ifNoneMatch)
	}
	transport := spec.transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	client := http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var headerTimer *time.Timer
	if spec.headerTimeout > 0 {
		headerTimer = time.AfterFunc(spec.headerTimeout, stopRequest)
	}
	res.response, e = client.Do(upstream)
	if headerTimer != nil {
		headerTimer.Stop()
	}
	if e != nil {
		// *url.Error embeds the full request URL, and nested errors can embed
		// the upstream host. Keep only a coarse, constant classification.
		res.response = nil
		err = errUpstreamUnavailable
		res.upstreamFailureKind = "network"
		if ctx.Err() != nil && r.Context().Err() == nil {
			err = errUpstreamTimeout
			res.upstreamFailureKind = "timeout"
		}
		return
	}
	response := res.response
	bad := func(kind string) { err = errUpstreamUnavailable; res.upstreamFailureKind = kind }
	res.upstreamStatus = response.StatusCode
	if response.StatusCode == http.StatusNotModified && spec.ifNoneMatch != "" {
		res.notModified = true
		return
	}
	if response.StatusCode == http.StatusNotFound && spec.distinguishNotFound {
		err = errUpstreamNotFound
		return
	}
	if response.StatusCode != 200 && response.StatusCode != 206 {
		bad("status")
		return
	}
	res.mediaType, _, e = mime.ParseMediaType(response.Header.Get("Content-Type"))
	if e != nil || !spec.allowMIME(res.mediaType) || response.ContentLength > maxIPFSBytes || response.ContentLength < -1 || (response.Header.Get("Content-Encoding") != "" && response.Header.Get("Content-Encoding") != "identity") {
		bad("content")
		return
	}
	if response.StatusCode == 206 {
		res.contentRange = response.Header.Get("Content-Range")
		var start, end, total int64
		if r.Header.Get("Range") == "" || !validContentRange(res.contentRange, &start, &end, &total) || response.ContentLength != end-start+1 {
			bad("range")
			return
		}
		expectedStart, expectedEnd := requested.start, requested.end
		if requested.suffix {
			expectedStart = max(int64(0), total-requested.end)
			expectedEnd = total - 1
		} else if expectedEnd < 0 || expectedEnd >= total {
			expectedEnd = total - 1
		}
		if start != expectedStart || end != expectedEnd {
			bad("range")
			return
		}
	} else if response.Header.Get("Content-Range") != "" {
		bad("range")
		return
	}
	if r.Method != "HEAD" {
		size := int64(32 << 10)
		if response.ContentLength >= 0 {
			size = min(size, response.ContentLength)
		}
		res.first = make([]byte, size)
		var n int
		n, e = io.ReadFull(response.Body, res.first)
		res.first = res.first[:n]
		if response.ContentLength < 0 && (e == io.ErrUnexpectedEOF || e == io.EOF) {
			e = nil
		}
		if e != nil {
			err = errUpstreamUnavailable
			res.upstreamFailureKind = "body"
			if ctx.Err() != nil && r.Context().Err() == nil {
				// Headers arrived but the body stalled until the fetch budget.
				err = errUpstreamTimeout
				res.upstreamFailureKind = "timeout"
			}
		} else if len(res.first) == 0 {
			bad("empty")
		}
	}
	return
}

func validContentRange(raw string, start, end, total *int64) bool {
	if len(raw) > 80 {
		return false
	}
	var trailing string
	n, err := fmt.Sscanf(raw, "bytes %d-%d/%d%s", start, end, total, &trailing)
	return err == io.EOF && n == 3 && *start >= 0 && *end >= *start && *total > *end && *total <= maxIPFSBytes && raw == fmt.Sprintf("bytes %d-%d/%d", *start, *end, *total)
}
func validIPFSETag(raw string) bool {
	if strings.HasPrefix(raw, "W/") {
		raw = raw[2:]
	}
	if len(raw) < 2 || len(raw) > 256 || raw[0] != '"' || raw[len(raw)-1] != '"' {
		return false
	}
	for _, c := range raw[1 : len(raw)-1] {
		if c < 33 || c > 126 || c == '"' {
			return false
		}
	}
	return true
}
func allowedIPFSMIME(value string) bool {
	for _, prefix := range []string{"image/", "audio/", "video/", "model/", "font/"} {
		if strings.HasPrefix(value, prefix) {
			return true
		}
	}
	switch value {
	case "text/html", "text/plain", "text/css", "text/javascript", "application/javascript", "application/json", "application/octet-stream", "application/pdf", "application/wasm", "application/font-woff", "application/font-sfnt", "application/vnd.ms-fontobject":
		return true
	}
	return false
}
