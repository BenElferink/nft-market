package registry

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
)

// The browser and independent body validator consume the same explicit proof
// matrix. An open profile alone never authorizes a new combination.
//
//go:embed market-composition.json
var marketCompositionJSON []byte

type MarketOrderIdentity struct {
	Venue   string
	Profile string
}

type compositionCatalog struct {
	Version   int `json:"version"`
	MaxOrders int `json:"maxOrders"`
	Mixed     []struct {
		Profiles  []string `json:"profiles"`
		Actions   []string `json:"actions"`
		MaxOrders int      `json:"maxOrders"`
	} `json:"mixed"`
	SourceOffers []struct {
		Source string `json:"source"`
		Offer  string `json:"offer"`
	} `json:"sourceOffers"`
}

var loadComposition = sync.OnceValue(func() compositionCatalog {
	var rules compositionCatalog
	if err := json.Unmarshal(marketCompositionJSON, &rules); err != nil || rules.Version != 1 || rules.MaxOrders < 1 || rules.MaxOrders > 10 {
		panic("invalid compiled market composition catalog")
	}
	known := func(id string) bool { _, ok := MarketProfileByID(id); return id == "aggro" || ok }
	seen := map[string]bool{}
	for _, rule := range rules.Mixed {
		ids := slices.Clone(rule.Profiles)
		slices.Sort(ids)
		key := strings.Join(ids, ",")
		if len(ids) < 2 || len(slices.Compact(slices.Clone(ids))) != len(ids) || seen[key] || len(rule.Actions) == 0 || rule.MaxOrders < 2 || rule.MaxOrders > rules.MaxOrders {
			panic("invalid mixed market composition rule")
		}
		for _, id := range ids {
			if !known(id) {
				panic("unknown mixed market profile")
			}
		}
		for _, action := range rule.Actions {
			if action != "buy" && action != "unlist" {
				panic("invalid mixed market action")
			}
		}
		seen[key] = true
	}
	seen = map[string]bool{}
	for _, pair := range rules.SourceOffers {
		key := pair.Source + ":" + pair.Offer
		if !known(pair.Source) || !known(pair.Offer) || seen[key] {
			panic("invalid source offer composition rule")
		}
		seen[key] = true
	}
	return rules
})

func compositionProfile(order MarketOrderIdentity) (*MarketProfile, error) {
	if order.Venue == "aggro" && order.Profile == "" {
		return nil, nil
	}
	p, ok := MarketProfileByID(order.Profile)
	if !ok || p.Venue != order.Venue || order.Venue == "aggro" {
		return nil, errors.New("order has no verified contract profile")
	}
	return &p, nil
}

// MarketComposition is a metadata gate. Its caller must still authenticate all
// live inputs, scripts, actions and final outputs independently.
func MarketComposition(orders []MarketOrderIdentity, action string) error {
	rules := loadComposition()
	if len(orders) < 1 || len(orders) > rules.MaxOrders {
		return fmt.Errorf("choose one to %d orders for one transaction", rules.MaxOrders)
	}
	counts := map[string]int{}
	profiles := make([]*MarketProfile, 0, len(orders))
	ids := []string{}
	for _, order := range orders {
		p, err := compositionProfile(order)
		if err != nil {
			return err
		}
		id := "aggro"
		if p != nil {
			if !p.Allows(action) {
				return fmt.Errorf("%s is disabled for %s; see %s", action, p.ID, p.Evidence.Ticket)
			}
			id = p.ID
		} else if action != "buy" && action != "unlist" && action != "acceptOffer" && action != "cancelOffer" {
			return errors.New("unsupported Aggro composition action")
		}
		profiles = append(profiles, p)
		counts[id]++
		if counts[id] == 1 {
			ids = append(ids, id)
		}
		if p != nil && counts[id] > p.MaxOrders {
			return fmt.Errorf("%s permits at most %d verified orders in one transaction", p.ID, p.MaxOrders)
		}
	}
	legacy, modern := false, false
	for _, p := range profiles {
		if p != nil && p.Composition == "single-order" && len(orders) > 1 {
			return errors.New("this contract requires a separate transaction for each order")
		}
		if p != nil && p.Composition == "same-script" && len(ids) > 1 {
			return errors.New("these contracts cannot be spent together; review separate transactions")
		}
		if p != nil && p.Language == "PlutusV1" {
			legacy = true
		} else {
			modern = true
		}
	}
	if legacy && modern {
		return errors.New("legacy contracts require a separate transaction without inline datums")
	}
	if len(ids) < 2 {
		return nil
	}
	slices.Sort(ids)
	for _, rule := range rules.Mixed {
		expected := slices.Clone(rule.Profiles)
		slices.Sort(expected)
		if slices.Equal(ids, expected) && slices.Contains(rule.Actions, action) && len(orders) <= rule.MaxOrders {
			return nil
		}
	}
	return errors.New("this contract combination is awaiting verification; review separate transactions")
}

func SourceOfferCompatibility(source *MarketOrderIdentity, offer MarketOrderIdentity) error {
	target, err := compositionProfile(offer)
	if err != nil || target != nil && !target.Allows("acceptOffer") {
		return errors.New("this offer has no verified acceptance profile")
	}
	if source == nil {
		if target != nil && target.ID == "tokenriot-market" {
			return errors.New("this offer requires its exact live Token Riot source listing")
		}
		return nil
	}
	origin, err := compositionProfile(*source)
	if err != nil || origin != nil && (!origin.Allows("unlist") || origin.Role != "ask" && origin.Role != "swap") {
		return errors.New("this source has no verified recovery profile")
	}
	sourceID, offerID := "aggro", "aggro"
	if origin != nil {
		sourceID = origin.ID
	}
	if target != nil {
		offerID = target.ID
	}
	for _, pair := range loadComposition().SourceOffers {
		if pair.Source == sourceID && pair.Offer == offerID {
			return nil
		}
	}
	return errors.New("these source and offer contracts cannot be filled together; review recovery and acceptance separately")
}
