package media

import (
	"context"
	"encoding/base32"
	"encoding/binary"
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

const ipfsUpstream = "https://moccasin-impressive-constrictor-229.mypinata.cloud/ipfs/"
const publicIPFSUpstream = "https://gateway.pinata.cloud/ipfs/"
const maxIPFSBytes int64 = 64 << 20
const ipfsSandbox = "sandbox allow-scripts; default-src 'none'; script-src 'unsafe-inline' https:; style-src 'unsafe-inline' https:; img-src https: data: blob:; media-src https: blob:; font-src https: data:; connect-src https:; object-src 'none'; base-uri 'none'; form-action 'none'"

// IPFSProxy tries the fixed private gateway, then the fixed public gateway.
// Client credentials, hosts, cookies and upstream errors never cross this boundary.
type IPFSProxy struct {
	Token     string
	Transport http.RoundTripper
	active    atomic.Int32
	slotsOnce sync.Once
	slots     chan struct{}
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
	if p.active.Add(1) > 80 {
		p.active.Add(-1)
		w.Header().Set("Retry-After", "1")
		ipfsError(w, r, 429)
		return
	}
	defer p.active.Add(-1)
	p.slotsOnce.Do(func() { p.slots = make(chan struct{}, 16) })
	select {
	case p.slots <- struct{}{}:
		defer func() { <-p.slots }()
	case <-r.Context().Done():
		ipfsError(w, r, 502)
		return
	}
	if r.Context().Err() != nil {
		ipfsError(w, r, 502)
		return
	}
	content := strings.TrimPrefix(raw, "/ipfs/")
	if r.URL.RawQuery != "" {
		content += "?" + r.URL.RawQuery
	}
	var response *http.Response
	var first []byte
	var mediaType, contentRange string
	var cancel context.CancelFunc
	var err error
	type attempt struct {
		base, token string
		timeout     time.Duration
	}
	attempts := []attempt{}
	if p.Token != "" {
		attempts = append(attempts, attempt{ipfsUpstream, p.Token, 8 * time.Second})
	}
	attempts = append(attempts, attempt{publicIPFSUpstream, "", 15 * time.Second})
	for _, attempt := range attempts {
		response, first, mediaType, contentRange, cancel, err = p.prepare(r, requested, attempt.base+content, attempt.token, attempt.timeout)
		if err == nil {
			break
		}
		if r.Context().Err() != nil {
			break
		}
	}
	if err != nil {
		ipfsError(w, r, 502)
		return
	}
	defer cancel()
	defer response.Body.Close()
	w.Header().Set("Content-Type", mediaType)
	w.Header().Set("Cache-Control", "public, max-age=300")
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
	if etag := response.Header.Get("ETag"); validIPFSETag(etag) && (p.Token == "" || !strings.Contains(etag, p.Token)) {
		w.Header().Set("ETag", etag)
	}
	w.WriteHeader(response.StatusCode)
	if r.Method == "HEAD" {
		return
	}
	if _, err = w.Write(first); err != nil {
		return
	}
	remaining := maxIPFSBytes - int64(len(first))
	if response.ContentLength >= 0 {
		remaining = response.ContentLength - int64(len(first))
		if _, err = io.CopyN(w, response.Body, remaining); err != nil {
			panic(http.ErrAbortHandler)
		}
	} else {
		// One byte lookahead detects oversized chunked bodies without forwarding it.
		if _, err = io.Copy(w, io.LimitReader(response.Body, remaining)); err != nil {
			panic(http.ErrAbortHandler)
		}
		var extra [1]byte
		n, readErr := response.Body.Read(extra[:])
		if n > 0 || readErr != io.EOF {
			panic(http.ErrAbortHandler)
		}
	}
}

// prepare never commits client headers. Failed attempts close their body and
// context before sequential fallback; only the dedicated request gets a key.
func (p *IPFSProxy) prepare(r *http.Request, requested ipfsRange, target, token string, timeout time.Duration) (response *http.Response, first []byte, mediaType, contentRange string, cancel context.CancelFunc, err error) {
	ctx, stop := context.WithTimeout(r.Context(), timeout)
	cancel = stop
	defer func() {
		if err != nil {
			if response != nil && response.Body != nil {
				response.Body.Close()
			}
			stop()
		}
	}()
	upstream, e := http.NewRequestWithContext(ctx, r.Method, target, nil)
	if e != nil {
		err = e
		return
	}
	if token != "" {
		upstream.Header.Set("x-pinata-gateway-token", token)
	}
	upstream.Header.Set("Accept-Encoding", "identity")
	if value := r.Header.Get("Range"); value != "" {
		upstream.Header.Set("Range", value)
	}
	transport := p.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	client := http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err = client.Do(upstream)
	if err != nil {
		return
	}
	bad := func() { err = fmt.Errorf("IPFS delivery unavailable") }
	if response.StatusCode != 200 && response.StatusCode != 206 {
		bad()
		return
	}
	mediaType, _, err = mime.ParseMediaType(response.Header.Get("Content-Type"))
	if err != nil || !allowedIPFSMIME(mediaType) || response.ContentLength > maxIPFSBytes || response.ContentLength < -1 || (response.Header.Get("Content-Encoding") != "" && response.Header.Get("Content-Encoding") != "identity") {
		bad()
		return
	}
	if response.StatusCode == 206 {
		contentRange = response.Header.Get("Content-Range")
		var start, end, total int64
		if r.Header.Get("Range") == "" || !validContentRange(contentRange, &start, &end, &total) || response.ContentLength != end-start+1 {
			bad()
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
			bad()
			return
		}
	} else if response.Header.Get("Content-Range") != "" {
		bad()
		return
	}
	if r.Method != "HEAD" {
		size := int64(32 << 10)
		if response.ContentLength >= 0 {
			size = min(size, response.ContentLength)
		}
		first = make([]byte, size)
		var n int
		n, err = io.ReadFull(response.Body, first)
		first = first[:n]
		if response.ContentLength < 0 && (err == io.ErrUnexpectedEOF || err == io.EOF) {
			err = nil
		}
		if err == nil && len(first) == 0 {
			bad()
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
