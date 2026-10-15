package api

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/store"
)

var sitemapKey = regexp.MustCompile(`^(collection:[0-9a-f]{56}|asset:[0-9a-f]{56}([0-9a-f]{2}){0,32})$`)

func (s *Server) sitemapRanges(r *http.Request) (any, error) {
	if !s.sitemaps.CompareAndSwap(0, 1) {
		return nil, unavailable("Sitemap generation is busy; retry shortly.")
	}
	defer s.sitemaps.Store(0)
	rows, err := s.DB.SitemapRanges(r.Context())
	return store.Document{"ranges": rows}, err
}

func (s *Server) sitemapPage(r *http.Request) (any, error) {
	after, through := r.URL.Query().Get("after"), r.URL.Query().Get("through")
	if (after != "" && (!sitemapKey.MatchString(after) || strings.SplitN(after, ":", 2)[0] != strings.SplitN(through, ":", 2)[0])) || !sitemapKey.MatchString(through) || after >= through {
		return nil, invalid("Invalid sitemap key range.")
	}
	rows, err := s.DB.SitemapPage(r.Context(), after, through)
	return store.Document{"entries": rows}, err
}
