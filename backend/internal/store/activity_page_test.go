package store

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestActivityCursorValidation(t *testing.T) {
	encode := func(c activityCursor) string {
		raw, _ := json.Marshal(c)
		return base64.RawURLEncoding.EncodeToString(raw)
	}
	valid := activityCursor{Version: 1, Chain: "cardano", Venue: "jpg-v2", At: 123, ID: "event"}
	for _, o := range []ActivityPageOptions{{Cursor: "not-a-cursor"}, {Cursor: strings.Repeat("a", 4097)}, {Cursor: encode(valid)}, {Chain: "midnight", Venue: "jpg-v2", Cursor: encode(valid)}, {Venue: "jpg-v2", Cursor: encode(activityCursor{Version: 1, Chain: "cardano", Venue: "jpg-v2", At: -1, ID: "event"})}} {
		if ValidateActivityCursor(o) == nil {
			t.Fatalf("accepted invalid cursor: %+v", o)
		}
	}
	for _, venue := range []string{"jpg-v2", "jpg-v3"} {
		if err := ValidateActivityCursor(ActivityPageOptions{Venue: venue, Cursor: encode(valid)}); err != nil {
			t.Fatal(err)
		}
	}
	for _, raw := range []string{`{"v":1,"chain":"cardano","venue":"","id":"event"}`, `{"v":1,"chain":"cardano","venue":"","at":1,"id":"event","id":"other"}`, `{"v":1,"chain":"cardano","venue":"","at":1,"id":"event","unknown":1}`} {
		if ValidateActivityCursor(ActivityPageOptions{Cursor: base64.RawURLEncoding.EncodeToString([]byte(raw))}) == nil {
			t.Fatalf("accepted malformed cursor %s", raw)
		}
	}
}

func TestActivityPageBeyond200AndConcurrentInsertion(t *testing.T) {
	db, _ := integrationDB(t)
	ctx := context.Background()
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	_, err := db.Pool.Exec(ctx, `INSERT INTO activity(chain,id,policy_id,unit,at_ms,kind,body)
	 SELECT 'cardano',lpad(i::text,4,'0'),repeat('a',56),repeat('a',56)||'00',1000-i/4,'sale',
	 jsonb_build_object('id',lpad(i::text,4,'0'),'kind','sale','atMs',1000-i/4,'name','Asset','venue','aggro','amountLovelace','9007199254740993')
	 FROM generate_series(1,251) i`)
	if err != nil {
		t.Fatal(err)
	}
	o := ActivityPageOptions{Limit: 36}
	seen := map[string]bool{}
	var previous Document
	pages := 0
	for {
		page, err := db.ActivityPage(ctx, o)
		if err != nil {
			t.Fatal(err)
		}
		pages++
		for _, row := range page.Items {
			id := String(row, "id")
			if seen[id] {
				t.Fatalf("duplicate %s", id)
			}
			if previous != nil && (Number(previous, "at") < Number(row, "at") || Number(previous, "at") == Number(row, "at") && String(previous, "id") >= id) {
				t.Fatal("unstable event order")
			}
			if String(row, "amountLovelace") != "9007199254740993" {
				t.Fatal("amount lost precision")
			}
			seen[id], previous = true, row
		}
		if pages == 1 {
			_, err = db.Pool.Exec(ctx, `INSERT INTO activity(chain,id,policy_id,at_ms,kind,body) VALUES('cardano','new',repeat('a',56),2000,'list','{"id":"new","kind":"list","atMs":2000,"venue":"aggro"}')`)
			if err != nil {
				t.Fatal(err)
			}
		}
		if page.NextCursor == nil {
			break
		}
		if len(page.Items) != 36 {
			t.Fatalf("short intermediate page: %d", len(page.Items))
		}
		o.Cursor = *page.NextCursor
		if pages > 10 {
			t.Fatal("pagination did not terminate")
		}
	}
	if len(seen) != 251 || seen["new"] {
		t.Fatalf("history changed while paging: %d", len(seen))
	}
	page, err := db.ActivityPage(ctx, ActivityPageOptions{})
	if err != nil || len(page.Items) != 36 || String(page.Items[0], "id") != "new" {
		t.Fatalf("fresh page=%+v %v", page, err)
	}
	page, err = db.ActivityPage(ctx, ActivityPageOptions{Chain: "midnight"})
	if err != nil || len(page.Items) != 0 || page.NextCursor != nil {
		t.Fatalf("midnight page=%+v %v", page, err)
	}
}

func TestActivityPageGlobalSuppressionFiltersAndCollectionOffers(t *testing.T) {
	db, _ := integrationDB(t)
	ctx := context.Background()
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	p := strings.Repeat("a", 56)
	if err := EnsureCollection(ctx, db.Pool, p); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `UPDATE collections SET title='Collection',logo='ipfs://logo' WHERE policy_id=$1`, p); err != nil {
		t.Fatal(err)
	}
	add := func(id, kind, venue string, at int, extra Document) {
		t.Helper()
		d := Document{"id": id, "kind": kind, "venue": venue, "atMs": at, "policyId": p, "unit": p + "00", "name": "Asset", "amountLovelace": "1000000"}
		for k, v := range extra {
			d[k] = v
		}
		if _, err := db.Pool.Exec(ctx, `INSERT INTO activity(chain,id,policy_id,unit,at_ms,kind,body) VALUES('cardano',$1,$2,$3,$4,$5,$6::jsonb)`, id, p, p+"00", at, kind, JSON(d)); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 205; i++ {
		add(fmt.Sprintf("hidden-%03d", i), "list", "jpg-v2", 1000+i, Document{"listingId": "hidden"})
	}
	add("sale", "sale", "jpg-v3", 500, Document{"txHash": "same"})
	add("accept", "accept", "jpg-v2", 1, Document{"txHash": "same", "suppressListingIds": []string{"hidden"}, "offerKind": "collection"})
	add("other", "unlist", "aggro", 1500, nil)
	add("price", "update-price", "jpg-v3", 499, Document{"previousAmountLovelace": "9007199254740993"})
	for _, venue := range []string{"jpg-v2", "jpg-v3"} {
		page, err := db.ActivityPage(ctx, ActivityPageOptions{Venue: venue, Limit: 1})
		if err != nil || len(page.Items) != 1 || String(page.Items[0], "id") != "price" || page.NextCursor == nil {
			t.Fatalf("suppression/filter: %+v %v", page, err)
		}
		if String(page.Items[0], "previousAmountLovelace") != "9007199254740993" {
			t.Fatal("previous amount altered")
		}
		page, err = db.ActivityPage(ctx, ActivityPageOptions{Venue: venue, Limit: 1, Cursor: *page.NextCursor})
		if err != nil || len(page.Items) != 1 || page.NextCursor != nil {
			t.Fatalf("tail %+v %v", page, err)
		}
		r := page.Items[0]
		if r["id"] != "accept" || r["title"] != "Collection" || r["image"] != "ipfs://logo" || r["href"] != "/collections/cardano/"+p {
			t.Fatalf("collection offer presentation=%+v", r)
		}
	}
	page, err := db.ActivityPage(ctx, ActivityPageOptions{Venue: "aggro"})
	if err != nil || len(page.Items) != 1 || page.Items[0]["id"] != "other" {
		t.Fatalf("venue filtering: %+v %v", page, err)
	}
}

func TestActivityPageAssetMetadataAndEveryKind(t *testing.T) {
	db, _ := integrationDB(t)
	ctx := context.Background()
	if _, err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	p := strings.Repeat("b", 56)
	u := p + "00"
	if err := UpsertAsset(ctx, db.Pool, Document{"unit": u, "quantity": "1", "name": "Catalog asset", "image": "ipfs://asset"}); err != nil {
		t.Fatal(err)
	}
	kinds := []string{"list", "unlist", "update-price", "sale", "bid", "accept", "reject", "cancel"}
	for i, kind := range kinds {
		// Canonical indexed identity must also populate cards when historical
		// JSON bodies are thin or contain stale identity fields.
		d := Document{"id": kind, "kind": kind, "atMs": i + 1, "name": "stale suffix", "venue": "aggro", "txHash": kind, "offerKind": "asset"}
		if kind != "unlist" {
			d["amountLovelace"] = "9007199254740993"
		}
		if _, err := db.Pool.Exec(ctx, `INSERT INTO activity(chain,id,policy_id,unit,at_ms,kind,body) VALUES('cardano',$1,$2,$3,$4,$1,$5::jsonb)`, kind, p, u, i+1, JSON(d)); err != nil {
			t.Fatal(err)
		}
	}
	page, err := db.ActivityPage(ctx, ActivityPageOptions{})
	if err != nil || len(page.Items) != len(kinds) {
		t.Fatalf("kinds %+v %v", page, err)
	}
	for _, row := range page.Items {
		if row["title"] != "Catalog asset" || row["image"] != "ipfs://asset" || row["href"] != "/asset/cardano/"+u || row["unit"] != u || row["policyId"] != p {
			t.Fatalf("missing asset metadata %+v", row)
		}
		if row["kind"] == "unlist" {
			if _, ok := row["amountLovelace"]; ok {
				t.Fatal("unlist emitted a null amount")
			}
		} else if row["amountLovelace"] != "9007199254740993" {
			t.Fatal("amount changed")
		}
	}
}
