package api

import (
	"github.com/benelferink/nft-market/backend/internal/media"
	"net/http"
	"net/url"
	"strings"
)

// ipfsDelivery shares anonymous admission across every CID and media type.
func (s *Server) ipfsDelivery(proxy *media.IPFSProxy) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
		if s.hotlinkBlocked(w, r, false) || !s.admitMedia(w, r) {
			return
		}
		proxy.ServeHTTP(w, r)
	}
}

// admitMedia applies the per-IP media admission; it writes the rejection.
func (s *Server) admitMedia(w http.ResponseWriter, r *http.Request) bool {
	allowed, err := s.allow(r, 600)
	if err != nil {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(503)
		if r.Method != "HEAD" {
			_, _ = w.Write([]byte("Service unavailable\n"))
		}
		return false
	}
	if !allowed {
		w.Header().Set("Retry-After", "60")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(429)
		if r.Method != "HEAD" {
			_, _ = w.Write([]byte("Too many requests\n"))
		}
		return false
	}
	return true
}

// Sandboxed IPFS HTML has an opaque origin. Only immutable IPFS reads may
// receive its null Origin; credentials and all other API operations stay denied.
func sandboxedIPFSRead(r *http.Request) bool {
	return r.Header.Get("Origin") == "null" && (r.Method == "GET" || r.Method == "HEAD") && strings.HasPrefix(r.URL.EscapedPath(), "/ipfs/") && media.ValidIPFSReference(strings.TrimPrefix(r.URL.EscapedPath(), "/ipfs/"), r.URL.RawQuery)
}

// hotlinkBlocked rejects browser sub-resource loads that another site initiated
// (Sec-Fetch-Site: cross-site) unless the Referer origin is a storefront origin
// (assetMediaOrigin or anything the CORS allowlist accepts). Requests without
// Sec-Fetch-Site (crawlers, curl, OG fetchers) and same-origin, same-site and
// none are allowed. Under cross-site an unparseable Referer is not allowed, and
// a missing one is allowed only when strict is false (/ipfs). Sandboxed IPFS HTML (opaque null Origin) keeps its existing access.
// It writes the 403 and reports true when blocked.
func (s *Server) hotlinkBlocked(w http.ResponseWriter, r *http.Request, strict bool) bool {
	if r.Header.Get("Sec-Fetch-Site") != "cross-site" || sandboxedIPFSRead(r) {
		return false
	}
	// Top-level navigations (a shared link opened in a tab) are not hotlinks.
	// Iframe embeds carry Sec-Fetch-Dest: iframe and stay guarded.
	if r.Header.Get("Sec-Fetch-Mode") == "navigate" && r.Header.Get("Sec-Fetch-Dest") == "document" {
		return false
	}
	// Sandboxed IPFS HTML (opaque origin, no-referrer) loads relative assets
	// cross-site with neither Origin nor Referer, so /ipfs tolerates an absent
	// Referer. A present Referer must still be allowed. Asset routes are strict.
	if _, present := r.Header["Referer"]; !present && !strict {
		return false
	}
	if u, err := url.Parse(r.Header.Get("Referer")); err == nil && u.Scheme != "" && u.Host != "" {
		origin := u.Scheme + "://" + strings.ToLower(u.Host)
		if origin == assetMediaOrigin || s.Config.AllowsOrigin(origin) {
			return false
		}
	}
	mediaStatus(w, r, 403)
	return true
}
