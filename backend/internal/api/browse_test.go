package api

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/benelferink/nft-market/backend/internal/store"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestBrowseOptionsRejectMalformedFilters(t *testing.T) {
	for _, raw := range []string{"sort=price%3BDROP", "dir=sideways", "venue=unknown", "view=secret", "traits={}", "traits=[1]", `traits=[{"trait":"x","value":1}]`, `traits=[{"trait":"x","value":"y","extra":true}]`, "q=" + strings.Repeat("a", 201), "q=%00", "offset=500001", "offset=10001", "offset=-1", "offset=bad", "cursor=", "view=assets&cursor=x&offset=0", "view=offers&cursor=x", "cursor=x", "view=all&cursor=x"} {
		q, err := url.ParseQuery(raw)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = browseOptions(q, false); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	for _, raw := range []string{"sort=price", "policy=maybe", "dir=sideways"} {
		q, _ := url.ParseQuery(raw)
		if _, err := browseOptions(q, true); err == nil {
			t.Errorf("accepted collection %s", raw)
		}
	}
	q := url.Values{"traits": {`[{"trait":"__proto__","value":"Safe"}]`}, "venue": {"jpg-v3"}}
	o, err := browseOptions(q, false)
	if err != nil || len(o.Traits) != 1 || o.Sort != "price" || o.Direction != "asc" {
		t.Fatalf("valid options %+v %v", o, err)
	}
}

func TestBrowseHTTPUsesGlobalQueriesAndProjectsContinuationMetadata(t *testing.T) {
	db := integrationDB(t)
	ctx := context.Background()
	for i := 0; i < 120; i++ {
		p := fmt.Sprintf("%056x", i+1)
		d := store.Document{"chain": "cardano", "policyId": p, "title": fmt.Sprintf("Collection %03d", i), "description": "", "logo": "", "banner": "", "socials": store.Document{}, "ownerAddress": "", "nftCount": 65, "volumeLovelace": fmt.Sprint(i)}
		_, err := db.Pool.Exec(ctx, `INSERT INTO collections(chain,policy_id,title,nft_count,volume_lovelace,body) VALUES('cardano',$1,$2,65,$3,$4::jsonb)`, p, d["title"], d["volumeLovelace"], store.JSON(d))
		if err != nil {
			t.Fatal(err)
		}
	}
	p := fmt.Sprintf("%056x", 1)
	for i := 0; i < 65; i++ {
		if err := store.UpsertAsset(ctx, db.Pool, store.Document{"unit": p + fmt.Sprintf("%04x", i), "quantity": "1", "name": fmt.Sprintf("Asset %03d", i), "traits": []store.Document{{"trait": "Rank", "value": fmt.Sprint(i)}}}); err != nil {
			t.Fatal(err)
		}
	}
	s := Server{DB: db}
	handler := s.Handler()
	for _, path := range []string{"/collections?sort=volume&dir=sideways", "/collections/cardano/" + p + "/desk?dir=sideways"} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 400 {
			t.Fatalf("invalid direction: %d %s", w.Code, w.Body.String())
		}
	}
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "/collections?sort=volume&limit=100&q=Collection+005", nil))
	var collections []store.Document
	if err := json.Unmarshal(w.Body.Bytes(), &collections); err != nil || w.Code != 200 || len(collections) != 1 || store.String(collections[0], "policyId") != fmt.Sprintf("%056x", 6) {
		t.Fatalf("global collection HTTP: %d %s %v", w.Code, w.Body.String(), err)
	}
	for _, query := range []string{"view=all&limit=50", "view=assets&limit=50&q=Asset+064"} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", "/collections/cardano/"+p+"/desk?"+query, nil))
		var page struct {
			Listings      []store.Document
			HasMoreAssets bool
			Facets        []struct {
				Trait  string
				Values []string
			}
		}
		if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || w.Code != 200 {
			t.Fatalf("desk HTTP: %d %s %v", w.Code, w.Body.String(), err)
		}
		if query == "view=all&limit=50" {
			if len(page.Listings) != 50 || !page.HasMoreAssets || len(page.Facets) != 1 || len(page.Facets[0].Values) != 65 {
				t.Fatalf("projected metadata: %s", w.Body.String())
			}
		} else if len(page.Listings) != 1 || page.HasMoreAssets || store.String(page.Listings[0], "name") != "Asset 064" {
			t.Fatalf("global asset HTTP: %s", w.Body.String())
		}
	}
	// Keyset pages (#267): view=assets with the previous page's cursor continues the list.
	get := func(query string) (int, struct {
		Listings        []store.Document
		HasMoreAssets   bool
		NextAssetCursor string
	}) {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest("GET", "/collections/cardano/"+p+"/desk?"+query, nil))
		var page struct {
			Listings        []store.Document
			HasMoreAssets   bool
			NextAssetCursor string
		}
		_ = json.Unmarshal(w.Body.Bytes(), &page)
		return w.Code, page
	}
	code, first := get("view=assets&limit=40")
	if code != 200 || !first.HasMoreAssets || first.NextAssetCursor == "" {
		t.Fatalf("first keyset page: %d %+v", code, first)
	}
	code, second := get("view=assets&limit=40&cursor=" + url.QueryEscape(first.NextAssetCursor))
	if code != 200 || len(second.Listings) != 25 || second.HasMoreAssets || second.NextAssetCursor != "" || store.String(second.Listings[0], "name") != "Asset 040" {
		t.Fatalf("second keyset page: %d %+v", code, second)
	}
	next := url.QueryEscape(first.NextAssetCursor)
	// A cursor alone (view=all) would repeat the first offers page: it is refused, not ignored.
	for _, query := range []string{"view=assets&cursor=bogus", "view=assets&sort=name&cursor=" + next, "view=assets&q=asset&cursor=" + next, "view=assets&offset=40&cursor=" + next, "cursor=" + next, "view=all&cursor=" + next} {
		if code, _ := get(query); code != 400 {
			t.Errorf("%s: %d", query, code)
		}
	}
}
