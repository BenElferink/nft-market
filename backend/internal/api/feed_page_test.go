package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
)

func TestFeedPagesShareSearchBudgetAndValidateBeforeAdmission(t *testing.T) {
	s := Server{searchWait: 10 * time.Millisecond}
	for range concurrentSearches {
		if _, err := s.searchTurn(context.Background(), ""); err != nil {
			t.Fatal(err)
		}
	}
	for _, kind := range []string{"listings", "sales"} {
		_, err := s.feedPage(kind)(httptest.NewRequest("GET", "/"+kind+"/page?q=absent&limit=1", nil))
		if e, ok := err.(publicError); !ok || e.Status != 503 || s.searchesInUse() != 2 {
			t.Fatalf("%s bypassed shared budget or leaked admission: %v", kind, err)
		}
		_, err = s.feedPage(kind)(httptest.NewRequest("GET", "/"+kind+"/page?limit=0", nil))
		if e, ok := err.(publicError); !ok || e.Status != 400 || s.searchesInUse() != 2 {
			t.Fatalf("%s validated after admission: %v", kind, err)
		}
	}
	if _, err := s.search(httptest.NewRequest("GET", "/search?q=absent", nil)); err == nil || s.searchesInUse() != 2 {
		t.Fatal("search does not share the feed budget", err)
	}
}

func TestFeedPagesBoundDatabaseWaitAndReleaseAdmission(t *testing.T) {
	db := integrationDB(t)
	s := Server{DB: db, searchWait: 10 * time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	lock, err := db.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Rollback(context.Background())
	if _, err = lock.Exec(ctx, `LOCK TABLE sales IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	errorsOut := make(chan error, 2)
	started := time.Now()
	for i := 0; i < 2; i++ {
		go func() {
			_, err := s.feedPage("sales")(httptest.NewRequest("GET", "/sales/page?q=absent&limit=1", nil).WithContext(ctx))
			errorsOut <- err
		}()
	}
	deadline := time.Now().Add(time.Second)
	for s.searchesInUse() != 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if s.searchesInUse() != 2 {
		t.Fatal("fixture did not start both bounded feed reads")
	}
	if _, err = s.feedPage("listings")(httptest.NewRequest("GET", "/listings/page", nil)); err == nil {
		t.Fatal("third feed bypassed admission")
	} else if e, ok := err.(publicError); !ok || e.Status != 503 {
		t.Fatal("unexpected admission error", err)
	}
	pingCtx, pingCancel := context.WithTimeout(ctx, time.Second)
	defer pingCancel()
	if err = db.Pool.Ping(pingCtx); err != nil {
		t.Fatal("feed work exhausted unrelated pool capacity", err)
	}
	for i := 0; i < 2; i++ {
		select {
		case err := <-errorsOut:
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatal("feed did not return its bounded deadline", err)
			}
		case <-ctx.Done():
			t.Fatal("feed retained database wait beyond its deadline")
		}
	}
	if time.Since(started) > 4*time.Second || s.searchesInUse() != 0 {
		t.Fatal("feed deadline or admission cleanup failed", s.searchesInUse())
	}
	if err = lock.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = s.feedPage("sales")(httptest.NewRequest("GET", "/sales/page", nil)); err != nil || s.searchesInUse() != 0 {
		t.Fatal("admission did not recover after timed-out reads", err)
	}
}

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
	s := Server{DB: db, searchWait: 10 * time.Millisecond}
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
		// Shared browse bytes and a forced-private fresh read retain the same
		// exact amounts, ordering and cursor semantics.
		firstWire := append([]byte(nil), w.Body.Bytes()...)
		for _, cookie := range []string{"", "owner-session=private"} {
			repeated := httptest.NewRecorder()
			request := httptest.NewRequest("GET", "https://api.aggro.pro/"+kind+"/page?limit=1&asOf=2000", nil)
			if cookie != "" {
				request.Header.Set("Cookie", cookie)
			}
			h.ServeHTTP(repeated, request)
			if repeated.Code != 200 || !bytes.Equal(firstWire, repeated.Body.Bytes()) {
				t.Fatalf("%s cache changed exact page: %s", kind, repeated.Body.String())
			}
			if cookie != "" && repeated.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("credentialed feed shared")
			}
		}
		nextTarget := "https://api.aggro.pro/" + kind + "/page?cursor=" + *body.NextCursor
		sharedNext := httptest.NewRecorder()
		h.ServeHTTP(sharedNext, httptest.NewRequest("GET", nextTarget, nil))
		privateRequest := httptest.NewRequest("GET", nextTarget, nil)
		privateRequest.Header.Set("Cookie", "owner-session=private")
		privateNext := httptest.NewRecorder()
		h.ServeHTTP(privateNext, privateRequest)
		if sharedNext.Code != 200 || privateNext.Code != 200 || !bytes.Equal(sharedNext.Body.Bytes(), privateNext.Body.Bytes()) || strings.Contains(sharedNext.Body.String(), `"hasMore":true`) {
			t.Fatalf("%s next cursor differed with cache: %s / %s", kind, sharedNext.Body.String(), privateNext.Body.String())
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
