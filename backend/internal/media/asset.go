package media

import (
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	assetCacheControl  = "public, max-age=86400"
	assetHeaderTimeout = 8 * time.Second
	// Below the 25 s middleware deadline so a slow upstream body is classified
	// as an upstream timeout rather than a client cancellation.
	assetRequestDeadline   = 20 * time.Second
	assetUpstreamUserAgent = "aggro-api"
)

// assetCSP is script-free: an SVG served here can never execute anything.
const assetCSP = "sandbox; default-src 'none'; img-src data:; style-src 'unsafe-inline'"

// assetError writes an uncacheable plain-text status under the asset CSP.
func assetError(w http.ResponseWriter, r *http.Request, status int) {
	w.Header().Set("X-Robots-Tag", "noindex")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("CDN-Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", assetCSP)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = io.WriteString(w, http.StatusText(status)+"\n")
	}
}

// AssetProxy streams one image variant from a signed upstream URL. The URL is
// a credential: it is accepted only as an argument and never leaves this
// boundary in a response, header, error or log line. It shares the stream
// admission, range, MIME, size and truncation rules of the IPFS proxy but
// keeps its own admission pool so an IPFS outage cannot starve image delivery.
type AssetProxy struct {
	Transport http.RoundTripper
	// HeaderTimeout bounds the wait for upstream response headers; zero means 8 seconds.
	HeaderTimeout time.Duration
	admission
	breaker breaker
	// filesBreaker guards ServeFile apart from the image breaker: file
	// sub-paths are client-chosen, so their failures must never black out images.
	filesBreaker breaker
	// filesAdmission is a separate pool: a video or audio stream holds its slot
	// for the whole transfer and must never starve image requests.
	filesAdmission admission
	filesOnce      sync.Once
}

// Serve answers one GET or HEAD image request from upstreamURL.
func (p *AssetProxy) Serve(w http.ResponseWriter, r *http.Request, upstreamURL string) {
	p.serve(w, r, upstreamURL, false)
}

// ServeFile answers one GET or HEAD request for a token's file (HTML document,
// sub-resource, audio or video) from upstreamURL. It shares the image route's
// breaker, admission pool, range, size and truncation rules, but allows the same
// MIME types as /ipfs and serves every response under the /ipfs sandbox CSP.
// nftcdn's own CSP and CORS headers are never forwarded. HTML documents get
// Referrer-Policy strict-origin so the page can embed third-party players;
// everything else stays no-referrer.
func (p *AssetProxy) ServeFile(w http.ResponseWriter, r *http.Request, upstreamURL string) {
	p.serve(w, r, upstreamURL, true)
}

func (p *AssetProxy) serve(w http.ResponseWriter, r *http.Request, upstreamURL string, file bool) {
	csp, allow, brk, pool := assetCSP, allowedAssetMIME, &p.breaker, &p.admission
	if file {
		csp, allow, brk, pool = ipfsSandbox, allowedIPFSMIME, &p.filesBreaker, &p.filesAdmission
		p.filesOnce.Do(func() { p.filesBreaker.route = "files" })
	}
	w.Header().Set("Content-Security-Policy", csp)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		assetError(w, r, 405)
		return
	}
	requested, ok := parseIPFSRange(r.Header.Get("Range"))
	if !ok || len(r.Header.Values("Range")) > 1 {
		assetError(w, r, 416)
		return
	}
	release, admitted := pool.enter(w, r)
	if !admitted {
		return
	}
	defer release()
	revalidate := ""
	if values := r.Header.Values("If-None-Match"); len(values) == 1 && validIPFSETag(values[0]) {
		revalidate = values[0]
	}
	headerTimeout := p.HeaderTimeout
	if headerTimeout <= 0 {
		headerTimeout = assetHeaderTimeout
	}
	res, err := fetchUpstream(r, requested, upstreamSpec{
		url:                 upstreamURL,
		transport:           p.Transport,
		timeout:             assetRequestDeadline,
		headerTimeout:       headerTimeout,
		allowMIME:           allow,
		userAgent:           assetUpstreamUserAgent,
		ifNoneMatch:         revalidate,
		distinguishNotFound: true,
		name:                "asset",
		breaker:             brk,
	})
	if err != nil {
		if err == errUpstreamNotFound {
			assetError(w, r, 404)
			return
		}
		if err == errUpstreamBreakerOpen {
			assetError(w, r, 503)
			return
		}
		assetError(w, r, 502)
		return
	}
	defer res.cancel()
	defer res.response.Body.Close()
	cache := func(h http.Header) {
		h.Set("Cache-Control", assetCacheControl)
		h.Set("CDN-Cache-Control", assetCacheControl)
	}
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
	if file && res.mediaType == "text/html" {
		w.Header().Set("Referrer-Policy", "strict-origin")
	}
	streamUpstream(w, r, res.response, res.first, res.mediaType, res.contentRange, cache)
}

func allowedAssetMIME(value string) bool { return strings.HasPrefix(value, "image/") }
