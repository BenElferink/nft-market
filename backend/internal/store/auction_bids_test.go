package store

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestAuctionBidCursorRejectsMalformedAndNoncanonicalValues(t *testing.T) {
	for _, raw := range []string{"!", strings.Repeat("a", 513), base64.RawURLEncoding.EncodeToString([]byte(`{"amount":"01","id":"cnft-v3-escrow:x"}`)), base64.RawURLEncoding.EncodeToString([]byte(`{"amount":"18446744073709551616","id":"cnft-v3-escrow:x"}`))} {
		if _, e := readAuctionBidCursor(raw); e == nil {
			t.Fatal("bad cursor admitted", raw)
		}
	}
}
func TestAuctionBidsIndexedMembershipCursorAndCanonicalBook(t *testing.T) {
	db, ctx := catalogDB(t), context.Background()
	unit := strings.Repeat("a", 56) + "01"
	other := strings.Repeat("b", 56) + "02"
	for i := range 35 {
		d := marketMembersFixture()
		ref := strings.Repeat("d", 62) + fmt.Sprintf("%02x", i)
		id := "cnft-v3-escrow:" + ref + "#0"
		manifest := d["marketOrder"].(Document)
		manifest["orderId"] = id
		manifest["offered"] = []Document{}
		manifest["obligations"] = []Document{{"payoutIndex": 0, "address": "bidder", "exact": Document{"lovelace": "0", "assets": []Document{{"unit": unit, "quantity": "1"}, {"unit": other, "quantity": "7"}}}}}
		offer := Document{"id": id, "chain": "cardano", "venue": "cnftio", "kind": "asset", "policyId": unit[:56], "assetName": unit[56:], "offeror": "bidder", "amountLovelace": fmt.Sprint(100000000 + i), "marketProfile": "cnft-v3-escrow", "auctionBid": Document{"unlockingValidatorHash": "unlocker", "witnessPolicy": "witness"}, "marketOrder": manifest}
		if e := UpsertOffer(ctx, db.Pool, offer, "auction"); e != nil {
			t.Fatal(e)
		}
	}
	first, cursor, more, e := db.AuctionBidCandidates(ctx, unit, "unlocker", "witness", "")
	if e != nil || len(first) != 32 || !more || cursor == "" {
		t.Fatal(len(first), cursor, more, e)
	}
	second, next, more, e := db.AuctionBidCandidates(ctx, unit, "unlocker", "witness", cursor)
	if e != nil || len(second) != 3 || more || next != "" {
		t.Fatal(len(second), next, more, e)
	}
	seen := map[string]bool{}
	for _, d := range append(first, second...) {
		if seen[String(d, "id")] {
			t.Fatal("cursor duplicated source")
		}
		seen[String(d, "id")] = true
	}
	extra, _, _, e := db.AuctionBidCandidates(ctx, other, "unlocker", "witness", "")
	if e != nil || len(extra) != 32 {
		t.Fatal("secondary wanted membership missing", len(extra), e)
	}
	d := marketMembersFixture()
	d["marketProfile"] = "cnft-v3-auction"
	d["auction"] = Document{"reserveLovelace": "50000000"}
	d["marketOrder"].(Document)["obligations"] = []Document{}
	var round Document
	raw, _ := json.Marshal(d)
	json.Unmarshal(raw, &round)
	if !marketDocumentListed(round) {
		t.Fatal("auction reserve listing hidden by absent buy obligations")
	}
}
