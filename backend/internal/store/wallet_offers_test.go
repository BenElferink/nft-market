package store

import (
	"context"
	"strings"
	"testing"
)

func TestWalletOffersOwnerDiscoveryAndIndexBounds(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	key := strings.Repeat("1", 56)
	policy := strings.Repeat("a", 56)
	rows := []struct{ id, offeror, owner string }{{"address", "original-full-address", ""}, {"projection", "enterprise-hint", ""}, {"key", "original-pointer-offeror", key}, {"other", "other-owner", strings.Repeat("2", 56)}}
	for _, row := range rows {
		body := Document{"id": row.id, "offeror": row.offeror, "marketAddress": "original-source"}
		if row.owner != "" {
			body["marketOrder"] = Document{"makerAuthority": row.owner}
		}
		if _, err := db.Pool.Exec(ctx, `INSERT INTO offers(chain,id,policy_id,unit,kind,body) VALUES('cardano',$1,$2,$2,'asset',$3::jsonb)`, row.id, policy, JSON(body)); err != nil {
			t.Fatal(err)
		}
	}
	found, err := db.WalletOffers(ctx, "original-full-address", []string{"enterprise-hint"}, []string{key})
	if err != nil || len(found) != 3 {
		t.Fatal("missing owner-filtered existing offers", found, err)
	}
	for _, row := range found {
		if String(row, "id") == "other" {
			t.Fatal("unrelated owner returned")
		}
		if String(row, "id") == "key" && String(row, "offeror") != "original-pointer-offeror" {
			t.Fatal("original offeror replaced by lookup hint")
		}
		if String(row, "marketAddress") != "original-source" {
			t.Fatal("source identity lost")
		}
	}
	for _, name := range []string{"offers_wallet_owner_address", "offers_wallet_owner_key"} {
		var valid bool
		if err = db.Pool.QueryRow(ctx, `SELECT indisvalid FROM pg_index WHERE indexrelid=$1::regclass`, name).Scan(&valid); err != nil || !valid {
			t.Fatal("bounded owner index missing", name, err)
		}
	}
	if _, err = db.WalletOffers(ctx, "", make([]string, 401), nil); err == nil {
		t.Fatal("unbounded address hints accepted")
	}
	if _, err = db.WalletOffers(ctx, "", nil, make([]string, 201)); err == nil {
		t.Fatal("unbounded owner keys accepted")
	}
	if _, err = db.Pool.Exec(ctx, `INSERT INTO offers(chain,id,policy_id,unit,kind,body) SELECT 'cardano','bounded-'||n,$1,$1,'asset',jsonb_build_object('id','bounded-'||n,'offeror','bounded-owner') FROM generate_series(1,501) n`, policy); err != nil {
		t.Fatal(err)
	}
	if found, err = db.WalletOffers(ctx, "bounded-owner", []string{"bounded-owner", "enterprise-hint"}, []string{key}); err != nil || len(found) != 500 {
		t.Fatal("total owner response bound changed", len(found), err)
	}
}
