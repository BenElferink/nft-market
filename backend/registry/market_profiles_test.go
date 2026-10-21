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
