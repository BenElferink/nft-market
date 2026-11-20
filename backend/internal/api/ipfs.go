package api

import (
	"github.com/benelferink/nft-market/backend/internal/media"
	"net/http"
	"strings"
)

// ipfsDelivery shares anonymous admission across every CID and media type.
func (s *Server) ipfsDelivery(proxy *media.IPFSProxy) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
		if !s.admitMedia(w, r) {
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
