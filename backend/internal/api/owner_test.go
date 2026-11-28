package api

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/indexer"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
)

// #373: the owner read never fails with a 5xx. With no provider it answers a
// typed unknown; once an owner was read, that answer stands in for a failed
// lookup for a bounded time.
func TestOwnerAnswersTypedUnknownOrRecentOwnerInsteadOfFailing(t *testing.T) {
	unit := strings.Repeat("a", 56) + "01"
	now := time.Unix(1_800_000_000, 0)
	s := &Server{Provider: provider.New(config.Config{})}
	s.owners.now = func() time.Time { return now }
	get := func() store.Document {
		t.Helper()
		r := httptest.NewRequest("GET", "/assets/cardano/"+unit+"/owner", nil)
		r.SetPathValue("chain", "cardano")
		r.SetPathValue("unit", unit)
		value, err := s.owner(r)
		if err != nil {
			t.Fatalf("owner read failed: %v", err)
		}
		return value.(store.Document)
	}
	if doc := get(); doc["reason"] != "unavailable" || doc["address"] != nil || doc["stakeAddress"] != nil {
		t.Fatalf("unreachable provider answer = %v, want the typed unknown", doc)
	}
	known := store.Document{"address": "addr1known", "stakeAddress": "stake1known"}
	s.owners.put(unit, known)
	now = now.Add(ownerFresh + time.Second)
	if doc := get(); doc["address"] != "addr1known" || doc["reason"] != nil {
		t.Fatalf("failed lookup after a known owner = %v, want the recent owner", doc)
	}
	now = now.Add(ownerStaleIfError)
	if doc := get(); doc["reason"] != "unavailable" {
		t.Fatalf("owner older than the stale window = %v, want the typed unknown", doc)
	}
	r := httptest.NewRequest("GET", "/assets/cardano/zz/owner", nil)
	r.SetPathValue("chain", "cardano")
	r.SetPathValue("unit", "zz")
	if _, err := s.owner(r); err == nil {
		t.Fatal("an invalid unit must stay a 400")
	}
}

// #373: a venue output whose datum hash has no served preimage falls back to
// the seller the indexer recorded for that exact outref.
func TestOwnerVenueSellerFallsBackToIndexedListing(t *testing.T) {
	db := integrationDB(t)
	ctx := context.Background()
	policy := strings.Repeat("c", 56)
	unit := policy + "01"
	txHash := strings.Repeat("d", 64)
	seller := "addr1qseller"
	body := store.Document{"id": txHash + "#2", "chain": "cardano", "venue": "jpg", "utxo": store.Document{"txHash": txHash, "index": 2}, "asset": store.Document{"unit": unit, "policyId": policy, "assetName": "01", "quantity": "1"}, "priceLovelace": "10", "seller": seller, "collectionPolicyId": policy}
	if err := store.UpsertListing(ctx, db.Pool, body, "owner-fallback"); err != nil {
		t.Fatal(err)
	}
	s := &Server{DB: db, Provider: provider.New(config.Config{})}
	venue := indexer.Venue{Venue: "jpg", Address: "addr1venue"}
	row := cardano.UTxO{Ref: cardano.Ref{TxHash: txHash, Index: 2}, Address: venue.Address, DatumHash: strings.Repeat("e", 64)}
	got, err := s.venueSeller(ctx, venue, row, unit)
	if err != nil || got != seller {
		t.Fatalf("indexed fallback = %q, %v; want %q", got, err, seller)
	}
	row.Ref.Index = 3
	if _, err := s.venueSeller(ctx, venue, row, unit); err == nil {
		t.Fatal("an outref with no indexed listing must keep the datum error")
	}
}
