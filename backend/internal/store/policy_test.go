package store

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestPolicyExpiryAppliesToDetailsFiltersBatchSearchAndHome(t *testing.T) {
	db, _ := integrationDB(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	d := Document{"policyId": p, "title": "Future expired policy", "policyLocked": false, "policyExpiryUnix": time.Now().Add(-time.Second).Unix(), "policyExpiresAt": time.Now().Add(-time.Second).UTC().Format(time.RFC3339)}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO collections(chain,policy_id,title,nft_count,policy_locked,body) VALUES('cardano',$1,'Future expired policy',1,false,$2::jsonb)`, p, JSON(d)); err != nil {
		t.Fatal(err)
	}
	row, err := db.Collection(ctx, p)
	if err != nil || row["policyLocked"] != true {
		t.Fatal("detail stale", row, err)
	}
	for _, filter := range []string{"open", "locked"} {
		rows, err := db.BrowseCollections(ctx, "", BrowseOptions{Policy: filter, Limit: 10})
		want := 0
		if filter == "locked" {
			want = 1
		}
		if err != nil || len(rows) != want || want == 1 && rows[0]["policyLocked"] != true {
			t.Fatal("filter stale", filter, rows, err)
		}
	}
	for _, read := range []func() ([]Document, error){func() ([]Document, error) { return db.Collections(ctx, 10, "") }, func() ([]Document, error) { return db.CollectionBatch(ctx, []string{p}) }} {
		rows, err := read()
		if err != nil || len(rows) != 1 || rows[0]["policyLocked"] != true {
			t.Fatal("batch stale", rows, err)
		}
	}
	rows, err := db.Search(ctx, "expired")
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO home_rollups(scope,body) VALUES('cardano',$1::jsonb)`, JSON(Document{"collections": []Document{d}, "topCollections": Document{"all": []Document{{"collection": d}}}})); err != nil {
		t.Fatal(err)
	}
	home, err := db.Home(ctx)
	if err != nil || strings.Contains(string(JSON(home)), `"policyLocked":false`) {
		t.Fatal("home stale", home, err)
	}
}
