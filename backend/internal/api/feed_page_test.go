package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/store"
)

func TestFeedPagesRejectInvalidQueryBeforeDatabase(t *testing.T) {
	s := Server{}
	for _, kind := range []string{"listings", "sales"} {
		for _, q := range []string{"from=%zz", "q=%zz", "q=%ff", "chain=bitcoin", "venue=unknown", "limit=0", "limit=101", "limit=", "cursor=invalid", "limit=1&limit=2", "chain=cardano&chain=midnight", "from=", "from=-1", "from=0&from=1", "to=1&from=2", "asOf=1&to=2", "asOf=9007199254740992", "q=" + strings.Repeat("x", 201)} {
			_, err := s.feedPage(kind)(httptest.NewRequest("GET", "https://api.aggro.pro/"+kind+"/page?"+q, nil))
			if e, ok := err.(publicError); !ok || e.Status != 400 {
				t.Fatalf("%s %q accepted: %v", kind, q, err)
			}
		}
	}
}
func TestFeedPagesHTTPContractAndScopeBinding(t *testing.T) {
	db := integrationDB(t)
	s := Server{DB: db}
	h := s.Handler()
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	asset := store.Document{"unit": p + "01", "policyId": p, "assetName": "01", "quantity": "1"}
	for _, kind := range []string{"listings", "sales"} {
		for i := 0; i < 2; i++ {
			id := string(rune('a' + i))
			body := store.Document{"id": id, "chain": "cardano", "venue": "aggro", "asset": asset, "name": "Pending metadata", "image": "", "priceLovelace": "9007199254740993", "collectionPolicyId": p, "seller": "", "utxo": store.Document{"txHash": strings.Repeat("b", 64), "index": 0}, "soldAt": "stale", "listedAt": "stale"}
			table, at := "listings", "listed_at_ms"
			if kind == "sales" {
				table = "sales"
				at = "sold_at_ms"
			}
			if _, err := db.Pool.Exec(ctx, "INSERT INTO "+table+"(chain,id,collection_policy_id,unit,"+at+",body) VALUES('cardano',$1,$2,$3,1000,$4)", id, p, p+"01", store.JSON(body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE listings SET seller='seller',price_num=9007199254740993; UPDATE sales SET price_lovelace='9007199254740993'`); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"listings", "sales"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "https://api.aggro.pro/"+kind+"/page?limit=1&asOf=2000", nil)
		r.RemoteAddr = "192.0.2.99:1234"
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", kind, w.Code, w.Body.String())
		}
		var body struct {
			Items      []store.Document `json:"items"`
			NextCursor *string          `json:"nextCursor"`
			HasMore    bool             `json:"hasMore"`
			AsOf       int64            `json:"asOf"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if len(body.Items) != 1 || body.NextCursor == nil || !body.HasMore || body.AsOf != 2000 {
			t.Fatalf("invalid wire page %s", w.Body.String())
		}
		stamp := "listedAt"
		if kind == "sales" {
			stamp = "soldAt"
		}
		if store.String(body.Items[0], stamp) != "1970-01-01T00:00:01Z" || store.String(body.Items[0], "priceLovelace") != "9007199254740993" {
			t.Fatalf("authoritative timestamp/price lost: %s", w.Body.String())
		}
		if _, err := projectResponse("GET /"+kind+"/page", body); err != nil {
			t.Fatalf("response projection: %v", err)
		}
		for _, suffix := range []string{"&venue=jpg-v2", "&from=1", "&asOf=2001"} {
			w = httptest.NewRecorder()
			r = httptest.NewRequest("GET", "https://api.aggro.pro/"+kind+"/page?cursor="+*body.NextCursor+suffix, nil)
			r.RemoteAddr = "192.0.2.99:1234"
			h.ServeHTTP(w, r)
			if w.Code != 400 {
				t.Fatalf("scope mismatch accepted %s %d", suffix, w.Code)
			}
		}
		w = httptest.NewRecorder()
		r = httptest.NewRequest("GET", "https://api.aggro.pro/"+kind+"/page?chain=midnight", nil)
		r.RemoteAddr = "192.0.2.99:1234"
		h.ServeHTTP(w, r)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"items":[]`) || !strings.Contains(w.Body.String(), `"nextCursor":null`) {
			t.Fatalf("empty contract %d %s", w.Code, w.Body.String())
		}
	}
}
