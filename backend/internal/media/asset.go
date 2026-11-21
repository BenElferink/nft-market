package media

import (
	"io"
	"net/http"
	"strings"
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
}

// Serve answers one GET or HEAD request from upstreamURL.
func (p *AssetProxy) Serve(w http.ResponseWriter, r *http.Request, upstreamURL string) {
	w.Header().Set("Content-Security-Policy", assetCSP)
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
	release, admitted := p.enter(w, r)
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
		allowMIME:           allowedAssetMIME,
		userAgent:           assetUpstreamUserAgent,
		ifNoneMatch:         revalidate,
		distinguishNotFound: true,
		name:                "asset",
		breaker:             &p.breaker,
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
	streamUpstream(w, r, res.response, res.first, res.mediaType, res.contentRange, cache)
}

func allowedAssetMIME(value string) bool { return strings.HasPrefix(value, "image/") }
