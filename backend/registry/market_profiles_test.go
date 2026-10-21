package registry

import "testing"

func TestMarketProfileIdentityAndDependencies(t *testing.T) {
	profiles := MarketProfilesList()
	if len(profiles) != 25 {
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
	for _, id := range []string{"genesis-v2", "flipr-v1", "flipr-v2"} {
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
	for _, id := range []string{"genesis-v1", "genesis-v4", "cnft-v1", "cnft-v3-direct", "tokhun-v1", "crashr-market"} {
		p, ok := MarketProfileByID(id)
		if !ok || p.Allows("buy") {
			t.Fatalf("unverified purchase became available: %s", id)
		}
	}
}
