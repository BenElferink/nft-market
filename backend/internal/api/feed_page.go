package api

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
)

func feedOptions(r *http.Request) (store.FeedPageOptions, error) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return store.FeedPageOptions{}, invalid("Malformed feed query.")
	}
	for _, key := range []string{"chain", "venue", "q", "from", "to", "asOf", "cursor", "limit"} {
		if len(q[key]) > 1 {
			return store.FeedPageOptions{}, invalid("Feed filters must have one value.")
		}
	}
	o := store.FeedPageOptions{Chain: q.Get("chain"), Venue: q.Get("venue"), Query: q.Get("q"), Cursor: q.Get("cursor"), Limit: 36}
	if q.Has("limit") {
		v, err := strconv.Atoi(q.Get("limit"))
		if err != nil || v < 1 || v > 100 {
			return o, invalid("Feed limit must be between 1 and 100.")
		}
		o.Limit = v
	}
	for _, field := range []struct {
		key    string
		target **int64
	}{{"from", &o.From}, {"to", &o.To}, {"asOf", &o.AsOf}} {
		if q.Has(field.key) {
			v, err := strconv.ParseInt(q.Get(field.key), 10, 64)
			if err != nil || v < 0 || v > 9007199254740991 {
				return o, invalid("Feed times must be nonnegative epoch milliseconds.")
			}
			*field.target = &v
		}
	}
	return o, nil
}
func (s *Server) feedPage(kind string) func(*http.Request) (any, error) {
	return func(r *http.Request) (any, error) {
		o, err := feedOptions(r)
		if err != nil {
			return nil, err
		}
		if store.ValidateFeedPage(kind, o) != nil {
			return nil, invalid("Invalid feed filters or cursor.")
		}
		// Sparse filters may inspect history before LIMIT. Share search's
		// bulkhead so feed work cannot occupy the entire API database pool.
		if s.searches.Add(1) > 2 {
			s.searches.Add(-1)
			return nil, publicError{429, "Feed busy. Try again shortly."}
		}
		defer s.searches.Add(-1)
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		return s.DB.MarketFeedPage(ctx, kind, o)
	}
}
