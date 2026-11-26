package api

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/store"
)

func TestSearchPartialHeaderKeepsBodyShape(t *testing.T) {
	s := &Server{}
	hits := []store.Document{{"kind": "collection", "title": "A", "hint": "aaaaaaaa", "href": "/collections/cardano/a"}}
	for _, tc := range []struct {
		name   string
		result any
		header string
	}{{"complete", hits, ""}, {"partial", headed{value: hits, header: http.Header{"X-Search-Partial": {"assets"}}}, "assets"}} {
		r := httptest.NewRequest("GET", "/search?q=bud&kind=asset", nil)
		r.Pattern = "GET /search"
		w := httptest.NewRecorder()
		writeOperationResponse(w, s.operationResponse(r, func(*http.Request) (any, error) { return tc.result, nil }))
		if w.Code != 200 || w.Header().Get("X-Search-Partial") != tc.header {
			t.Fatalf("%s: status %d header %q", tc.name, w.Code, w.Header().Get("X-Search-Partial"))
		}
		if body := w.Body.String(); body != `[{"hint":"aaaaaaaa","href":"/collections/cardano/a","kind":"collection","title":"A"}]`+"\n" {
			t.Fatalf("%s: body shape changed: %s", tc.name, body)
		}
	}
}
