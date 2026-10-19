package api

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/store"
)

func TestActivityPageRejectsInvalidInputsBeforeDatabaseAccess(t *testing.T) {
	s := Server{}
	for _, query := range []string{"chain=bitcoin", "venue=unknown", "limit=0", "limit=101", "limit=no", "limit=", "cursor=invalid", "limit=1&limit=2", "chain=cardano&chain=midnight"} {
		_, err := s.activityPage(httptest.NewRequest("GET", "https://api.aggro.pro/activity/page?"+query, nil))
		if e, ok := err.(publicError); !ok || e.Status != 400 {
			t.Fatalf("query %q accepted: %v", query, err)
		}
	}
}

func TestActivityPageHTTPEmptyResponseAndValidation(t *testing.T) {
	db := integrationDB(t)
	s := Server{DB: db}
	h := s.Handler()
	for _, test := range []struct {
		query  string
		status int
	}{{"", 200}, {"?chain=midnight", 200}, {"?limit=100", 200}, {"?cursor=invalid", 400}, {"?limit=101", 400}, {"?venue=invalid", 400}} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "https://api.aggro.pro/activity/page"+test.query, nil)
		r.RemoteAddr = "192.0.2.51:1234"
		h.ServeHTTP(w, r)
		if w.Code != test.status {
			t.Fatalf("%q status=%d body=%s", test.query, w.Code, w.Body.String())
		}
		if w.Code == 200 {
			var body store.Document
			if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			items, ok := body["items"].([]any)
			cursor, present := body["nextCursor"]
			if !ok || len(items) != 0 || !present || cursor != nil {
				t.Fatalf("invalid empty page: %s", w.Body.String())
			}
		}
	}
}
