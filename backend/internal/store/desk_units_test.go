package store

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// legacyDeskUnitsSQL is the unbounded query deskUnitsSQL replaced (#373). It
// is kept as the oracle: the bounded arms must page identically.
const legacyDeskUnitsSQL = `SELECT jsonb_build_object('unit',unit) FROM(SELECT unit FROM assets WHERE chain='cardano' AND policy_id=$1 AND ` + nftSQL + ` UNION SELECT l.unit FROM listings l WHERE l.chain='cardano' AND l.collection_policy_id=$1 AND NOT(l.body ? 'marketOrder') AND l.body->'asset'->>'quantity'='1' AND substring(lower(l.unit) from 57 for 8) NOT IN ('000643b0','0014df10','001bc280') AND NOT EXISTS(SELECT 1 FROM assets a WHERE a.chain=l.chain AND a.unit=l.unit)) u ORDER BY unit LIMIT $2 OFFSET $3`

func deskUnits(t *testing.T, db *DB, query, policy string, limit, offset int) []string {
	t.Helper()
	docs, err := db.Documents(context.Background(), query, policy, limit+1, offset, offset+limit+1)
	if query == legacyDeskUnitsSQL {
		docs, err = db.Documents(context.Background(), query, policy, limit+1, offset)
	}
	if err != nil {
		t.Fatal(err)
	}
	units := make([]string, len(docs))
	for i, d := range docs {
		units[i] = String(d, "unit")
	}
	return units
}

func TestDeskUnitsPageLikeTheUnboundedQuery(t *testing.T) {
	db, ctx := catalogDB(t), context.Background()
	p := "aa" + strings.Repeat("0", 54)
	below, above := "a9"+strings.Repeat("f", 54), "aa"+strings.Repeat("0", 53)+"1"
	for i := range 40 {
		catalogAsset(t, db, p, fmt.Sprintf("%02x", i*6), "1", fmt.Sprintf("Bud %d", i), "", 1)
	}
	catalogAsset(t, db, p, "", "1", "Empty name", "", 1)          // unit equals the policy
	catalogAsset(t, db, p, "ff", "2", "Fungible", "", 1)          // not an NFT
	catalogAsset(t, db, p, "000643b001", "1", "Reference", "", 1) // CIP-68 reference token
	catalogAsset(t, db, below, "01", "1", "Neighbour below", "", 1)
	catalogAsset(t, db, above, "01", "1", "Neighbour above", "", 1)
	listing := func(unit, policy string, extra Document) {
		body := Document{"id": unit + "#listing", "chain": "cardano", "venue": "aggro", "utxo": Document{"txHash": zeroHash, "index": len(unit)}, "asset": Document{"unit": unit, "policyId": policy, "assetName": unit[56:], "quantity": "1"}, "name": "Listed", "priceLovelace": "10", "seller": "seller", "collectionPolicyId": policy}
		for k, v := range extra {
			body[k] = v
		}
		if err := UpsertListing(ctx, db.Pool, body, "desk-units"); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"03", "05", "61", "fe"} {
		listing(p+name, p, nil) // listed units without an asset row interleave with assets
	}
	dup := Document{"id": p + "03#relist", "utxo": Document{"txHash": zeroHash, "index": 99}}
	listing(p+"03", p, dup)                                 // a second listing row for the same unit must not use up the arm's limit
	listing(p+"06", p, nil)                                 // listed unit that has an asset row: one entry
	listing(p+"0014df1001", p, nil)                         // CIP-68 user-token label: excluded
	listing(p+"77", p, Document{"marketOrder": Document{}}) // market order: excluded
	listing(above+"02", above, nil)                         // another policy's listing
	all := deskUnits(t, db, legacyDeskUnitsSQL, p, 1000, 0)
	if len(all) != 45 || !slices.IsSorted(all) || all[0] != p {
		t.Fatalf("fixture produced %d units (sorted=%v): %v", len(all), slices.IsSorted(all), all)
	}
	for _, limit := range []int{1, 3, 7, 50} {
		for offset := 0; offset <= 47; offset++ {
			want := deskUnits(t, db, legacyDeskUnitsSQL, p, limit, offset)
			if got := deskUnits(t, db, deskUnitsSQL, p, limit, offset); !slices.Equal(got, want) {
				t.Fatalf("limit=%d offset=%d: got %v, want %v", limit, offset, got, want)
			}
		}
	}
	refresh(t, db, p)
	// A policy known only through listings, one unit listed twice.
	q := "bb" + strings.Repeat("0", 54)
	for _, name := range []string{"01", "02", "03"} {
		listing(q+name, q, nil)
	}
	listing(q+"01", q, Document{"id": q + "01#relist", "utxo": Document{"txHash": zeroHash, "index": 98}})
	for _, limit := range []int{1, 2, 3} {
		for offset := 0; offset <= 3; offset++ {
			want := deskUnits(t, db, legacyDeskUnitsSQL, q, limit, offset)
			if got := deskUnits(t, db, deskUnitsSQL, q, limit, offset); !slices.Equal(got, want) {
				t.Fatalf("listings-only policy limit=%d offset=%d: got %v, want %v", limit, offset, got, want)
			}
		}
	}
	desk, err := db.Desk(ctx, p, 3, 0)
	if err != nil {
		t.Fatal(err)
	}
	if rows, _ := desk["listings"].([]Document); desk["hasMore"] != true || len(rows) == 0 {
		t.Fatalf("first desk page = %d rows, hasMore %v", len(rows), desk["hasMore"])
	}
}
