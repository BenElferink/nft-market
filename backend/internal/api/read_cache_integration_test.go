package api

import (
	"context"
	"fmt"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
)

// A bounded local SQL workload measures origin reuse under popular and unique
// query mixes. It does not establish a production CDN hit rate or capacity.
func TestReadCacheLocalSQLTrafficMix(t *testing.T) {
	db := integrationDB(t)
	p := strings.Repeat("a", 56)
	for i := 0; i < 64; i++ {
		id := fmt.Sprintf("listing-%03d", i)
		body := store.Document{"id": id, "chain": "cardano", "venue": "aggro", "asset": store.Document{"unit": p + "01", "policyId": p, "assetName": "01", "quantity": "1"}, "name": "Asset " + fmt.Sprint(i), "image": "", "priceLovelace": "9007199254740993", "collectionPolicyId": p, "seller": "seller", "utxo": store.Document{"txHash": strings.Repeat("b", 64), "index": i}}
		if _, err := db.Pool.Exec(context.Background(), `INSERT INTO listings(chain,id,collection_policy_id,unit,listed_at_ms,price_num,seller,body) VALUES('cardano',$1,$2,$3,1000,9007199254740993,'seller',$4)`, id, p, p+"01", store.JSON(body)); err != nil {
			t.Fatal(err)
		}
	}
	for _, popular := range []int{80, 20} {
		s := &Server{DB: db}
		h := s.Handler()
		durations := make([]time.Duration, 0, 100)
		started := time.Now()
		for i := 0; i < 100; i++ {
			query := fmt.Sprintf("unique-%d", i)
			if i < popular {
				query = fmt.Sprintf("Asset%%20%d", i%4)
			}
			target := "https://api.example/listings/page?limit=12&asOf=2000&q=" + query
			w := httptest.NewRecorder()
			r := httptest.NewRequest("GET", target, nil)
			before := time.Now()
			h.ServeHTTP(w, r)
			durations = append(durations, time.Since(before))
			if w.Code != 200 {
				t.Fatalf("SQL traffic read: %d %s", w.Code, w.Body.String())
			}
		}
		stats := s.PublicReadCacheStats()
		if stats.Hits != uint64(popular-4) || stats.Misses != uint64(100-popular+4) {
			t.Fatalf("query mix reused wrong identities or expired during bounded run: %+v", stats)
		}
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		t.Logf("local PG16 in-process SQL fixture: requests=100 popular=%d%% unique=%d%% actual_origin_hits=%d misses=%d hit_fraction=%.2f p50=%s p95=%s total=%s (no CDN/production claim)", popular, 100-popular, stats.Hits, stats.Misses, float64(stats.Hits)/100, durations[49], durations[94], time.Since(started))
	}
}
