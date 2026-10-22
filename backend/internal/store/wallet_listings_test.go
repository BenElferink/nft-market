package store

import (
	"context"
	"strings"
	"testing"
)

func TestWalletListingsPaymentDiscoveryPreservesSourceAndOriginalFilters(t *testing.T) {
	db := catalogDB(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	rows := []struct{ id, seller, stake, owner string }{
		{"base", "full-base-seller", "stake-page", ""},
		{"enterprise", "enterprise-projection", "", ""},
		{"pointer", "original-pointer-owner", "", strings.Repeat("1", 56)},
		{"wrong-key", "other-enterprise", "", strings.Repeat("2", 56)},
	}
	for _, row := range rows {
		body := Document{"id": row.id, "seller": row.seller, "recoveryOnly": true, "priceLovelace": "0", "marketProfile": "jab-instant-buy", "marketAddress": "authenticated-source", "marketOwnerKey": row.owner, "asset": Document{"unit": p + "01", "quantity": "500"}}
		if _, err := db.Pool.Exec(ctx, `INSERT INTO listings(chain,id,collection_policy_id,unit,seller,seller_stake,body) VALUES('cardano',$1,$2,$2||'01',$3,$4,$5::jsonb)`, row.id, p, row.seller, row.stake, JSON(body)); err != nil {
			t.Fatal(err)
		}
	}
	got, err := db.WalletListings(ctx, "stake-page", "stake-page", []string{"enterprise-projection"}, []string{strings.Repeat("1", 56)})
	if err != nil || len(got) != 3 {
		t.Fatal("missing owner discovery", got, err)
	}
	for _, row := range got {
		if String(row, "id") == "wrong-key" {
			t.Fatal("unrelated key returned", row)
		}
		if String(row, "id") == "pointer" && String(row, "seller") != "original-pointer-owner" {
			t.Fatal("source seller replaced by lookup projection", row)
		}
		if row["recoveryOnly"] != true || String(row, "marketAddress") != "authenticated-source" {
			t.Fatal("recovery metadata lost", row)
		}
	}
	legacy, err := db.WalletListings(ctx, "stake-page", "stake-page", nil, nil)
	if err != nil || len(legacy) != 1 || String(legacy[0], "id") != "base" {
		t.Fatal("original public stake filter changed", legacy, err)
	}
	var valid bool
	if err = db.Pool.QueryRow(ctx, `SELECT indisvalid FROM pg_index WHERE indexrelid='listings_market_owner_key'::regclass`).Scan(&valid); err != nil || !valid {
		t.Fatal("owner-key concurrent index unavailable", valid, err)
	}
	if _, err = db.WalletListings(ctx, "", "", make([]string, 401), nil); err == nil {
		t.Fatal("unbounded address query accepted")
	}
}
