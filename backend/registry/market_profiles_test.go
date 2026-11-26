package registry

import "testing"

func TestMarketProfileIdentityAndDependencies(t *testing.T) {
	profiles := MarketProfilesList()
	if len(profiles) != 28 {
		t.Fatalf("deployment inventory changed: %d", len(profiles))
	}
	for _, p := range profiles {
		got, ok := MarketProfileByHash(p.Network, p.PaymentHash)
		if !ok || got.ID != p.ID {
			t.Fatalf("profile identity lost: %s", p.ID)
		}
		if _, ok := MarketProfileByHash("preview", p.PaymentHash); ok {
			t.Fatal("cross-network identity accepted")
		}
		if p.Allows("list") || p.Allows("offer") || p.Allows("collectionOffer") {
			t.Fatal("foreign creation capability exists")
		}
		if p.Role == "fee" || p.Role == "treasury" || p.Role == "configuration" || p.Role == "mint" {
			for action, enabled := range p.Actions {
				if enabled {
					t.Fatalf("dependency %s enables %s", p.ID, action)
				}
			}
		}
	}
}

func TestProfileResultsCannotMutateCompiledGate(t *testing.T) {
	p, _ := MarketProfileByID("tokhun-v1")
	p.Actions["buy"] = true
	p.Evidence.Vectors = append(p.Evidence.Vectors, "modified")
	q, _ := MarketProfileByID(p.ID)
	if q.Allows("buy") {
		t.Fatal("returned map mutated the compiled approval gate")
	}
	for _, v := range q.Evidence.Vectors {
		if v == "modified" {
			t.Fatal("returned slice mutated provenance")
		}
	}
}

func TestQualifiedGenesisAndFliprActionsKeepCreationAndAtomicMigrationClosed(t *testing.T) {
	for _, id := range []string{"genesis-v1", "genesis-v2", "genesis-v3", "genesis-v4", "flipr-v1", "flipr-v2", "jab-legacy"} {
		p, ok := MarketProfileByID(id)
		if !ok || !p.Allows("buy") || !p.Allows("unlist") || p.Migration != "staged" || p.MaxOrders != 1 {
			t.Fatalf("qualified single-order action unavailable: %s", id)
		}
		for _, action := range []string{"migrate", "acceptOffer", "cancelOffer", "list", "offer", "collectionOffer"} {
			if p.Allows(action) {
				t.Fatalf("unproven action %s became available for %s", action, id)
			}
		}
	}
	for _, id := range []string{"tokhun-v1", "crashr-market"} {
		p, ok := MarketProfileByID(id)
		if !ok || p.Allows("buy") {
			t.Fatalf("unverified purchase became available: %s", id)
		}
	}
	tokenRiot, ok := MarketProfileByID("tokenriot-market")
	if !ok || !tokenRiot.Allows("acceptOffer") || !tokenRiot.Allows("cancelOffer") || tokenRiot.MaxOrders != 1 || tokenRiot.Allows("migrate") {
		t.Fatal("Token Riot qualified paired offer gates or single-operation boundary changed")
	}
}

func TestQualifiedCNFTActionsKeepCounterAndAuctionBoundaries(t *testing.T) {
	qualified := map[string][]string{
		"cnft-v1": {"buy", "unlist"}, "cnft-v2": {"buy", "unlist"},
		"cnft-v3-direct": {"buy", "unlist", "acceptOffer", "cancelOffer"},
		"cnft-v3-escrow": {"cancelOffer"}, "cnft-v3-exchanger": {"cancelOffer"},
	}
	for id, actions := range qualified {
		p, ok := MarketProfileByID(id)
		maxOrders := 1
		if id == "cnft-v3-escrow" {
			maxOrders = 16
		}
		if !ok || p.MaxOrders != maxOrders || p.Allows("migrate") || p.Allows("list") || p.Allows("offer") {
			t.Fatal("CNFT composition or creation boundary changed", id)
		}
		for _, action := range []string{"buy", "unlist", "acceptOffer", "cancelOffer"} {
			want := false
			for _, allowed := range actions {
				want = want || allowed == action
			}
			if p.Allows(action) != want {
				t.Fatal("CNFT capability differs from qualified branch", id, action)
			}
		}
	}
}
