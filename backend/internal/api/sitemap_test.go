package api

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSitemapRejectsInvalidRangesBeforeDatabase(t *testing.T) {
	s := Server{}
	for _, query := range []string{"", "through=asset:invalid", "through=asset:" + strings.Repeat("a", 57), "after=collection:" + strings.Repeat("a", 56) + "&through=asset:" + strings.Repeat("b", 56), "after=asset:" + strings.Repeat("b", 56) + "&through=asset:" + strings.Repeat("a", 56)} {
		if _, err := s.sitemapPage(httptest.NewRequest("GET", "/sitemap/page?"+query, nil)); err == nil {
			t.Fatalf("accepted %s", query)
		}
	}
	s.sitemaps.Store(1)
	if _, err := s.sitemapRanges(httptest.NewRequest("GET", "/sitemap/ranges", nil)); err == nil {
		t.Fatal("unbounded concurrent generation")
	}
}
