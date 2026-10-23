package registry

import "testing"

func identity(id string) MarketOrderIdentity {
	if id == "aggro" {
		return MarketOrderIdentity{Venue: "aggro"}
	}
	p, ok := MarketProfileByID(id)
	if !ok {
		panic("unknown test profile")
	}
	return MarketOrderIdentity{Venue: p.Venue, Profile: id}
}

func TestMarketCompositionRequiresReviewedActionAndExactIdentity(t *testing.T) {
	for _, action := range []string{"buy", "unlist"} {
		for _, ids := range [][]string{{"aggro", "jpg-v3-ask"}, {"jpg-v3-ask", "aggro"}, {"jpg-v2-swap", "jpg-v2-swap"}} {
			orders := []MarketOrderIdentity{}
			for _, id := range ids {
				orders = append(orders, identity(id))
			}
			if err := MarketComposition(orders, action); err != nil {
				t.Fatal(ids, action, err)
			}
		}
	}
	for _, ids := range [][]string{{"aggro", "jpg-v2-swap"}, {"aggro", "jab-instant-buy"}, {"jpg-v3-ask", "jab-instant-buy"}, {"aggro", "tokenriot-market"}, {"aggro", "jpg-legacy-buysell"}} {
		orders := []MarketOrderIdentity{}
		for _, id := range ids {
			orders = append(orders, identity(id))
		}
		if err := MarketComposition(orders, "buy"); err == nil {
			t.Fatal("unproved mixed composition admitted", ids)
		}
	}
	for _, order := range []MarketOrderIdentity{{Venue: "aggro", Profile: "jpg-v3-ask"}, {Venue: "jpg-v2", Profile: "jpg-v3-ask"}, {Venue: "unknown"}, identity("jpg-fee-collector"), identity("tokhun-v1")} {
		if err := MarketComposition([]MarketOrderIdentity{order}, "buy"); err == nil {
			t.Fatal("unverified action/profile admitted", order)
		}
	}
	if err := MarketComposition([]MarketOrderIdentity{identity("aggro"), identity("jpg-v3-ask")}, "migrate"); err == nil {
		t.Fatal("buy proof granted migration authority")
	}
}

func TestCompositionAggregateAndPerProfileLimits(t *testing.T) {
	orders := []MarketOrderIdentity{identity("aggro")}
	for range 9 {
		orders = append(orders, identity("jpg-v3-ask"))
	}
	if err := MarketComposition(orders, "buy"); err != nil {
		t.Fatal(err)
	}
	orders = append(orders, identity("aggro"))
	if err := MarketComposition(orders, "buy"); err == nil {
		t.Fatal("aggregate cap exceeded")
	}
	if err := MarketComposition([]MarketOrderIdentity{identity("jpg-v2-swap"), identity("jpg-v2-swap"), identity("jpg-v2-swap")}, "buy"); err == nil {
		t.Fatal("V2 per-profile cap exceeded")
	}
	if err := MarketComposition([]MarketOrderIdentity{identity("wayup-ask"), identity("wayup-ask")}, "unlist"); err != nil {
		t.Fatal("qualified multiple Wayup sources rejected", err)
	}
	if err := MarketComposition(nil, "buy"); err == nil {
		t.Fatal("empty selection admitted")
	}
}

func TestListedOfferCompatibilityDoesNotInheritRecoveryAuthority(t *testing.T) {
	for _, offer := range []string{"aggro", "jpg-v2-swap", "jab-offer", "jpg-legacy-offers"} {
		if err := SourceOfferCompatibility(nil, identity(offer)); err != nil {
			t.Fatal("wallet fill rejected", offer, err)
		}
	}
	for _, source := range []string{"aggro", "jpg-v2-swap", "jpg-v3-ask", "wayup-ask", "tokenriot-market", "jpg-legacy-buysell"} {
		for _, offer := range []string{"aggro", "jpg-v2-swap", "jab-offer", "jpg-legacy-offers"} {
			origin := identity(source)
			err := SourceOfferCompatibility(&origin, identity(offer))
			allowed := source == "aggro" && offer == "aggro" || source == "jpg-v2-swap" && offer == "jpg-v2-swap"
			if (err == nil) != allowed {
				t.Fatal(source, offer, err)
			}
		}
	}
	if err := SourceOfferCompatibility(nil, identity("tokenriot-market")); err == nil {
		t.Fatal("bound offer became an unbound wallet fill")
	}
	source := identity("tokenriot-market")
	if err := SourceOfferCompatibility(&source, identity("tokenriot-market")); err != nil {
		t.Fatal("qualified Token Riot exact-source pair is unavailable", err)
	}
}
