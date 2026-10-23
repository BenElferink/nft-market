package registry

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"sync"
)

// MarketProfiles is public deployment evidence and the reviewed action gate.
// Addresses and successful historical spends alone never enable an action.
//
//go:embed market-profiles.json
var MarketProfiles []byte

type MarketProfile struct {
	ID          string          `json:"id"`
	Venue       string          `json:"venue"`
	Network     string          `json:"network"`
	PaymentHash string          `json:"paymentHash"`
	Language    string          `json:"language"`
	Role        string          `json:"role"`
	ABI         string          `json:"abi"`
	Actions     map[string]bool `json:"actions"`
	Migration   string          `json:"migration"`
	Composition string          `json:"composition"`
	MaxOrders   int             `json:"maxOrders"`
	Evidence    struct {
		Source   string   `json:"source,omitempty"`
		Revision string   `json:"revision,omitempty"`
		Vectors  []string `json:"vectors"`
		Ticket   string   `json:"ticket"`
		Reason   string   `json:"reason"`
	} `json:"evidence"`
}

var loadProfiles = sync.OnceValue(func() []MarketProfile {
	var document struct {
		Version  int             `json:"version"`
		Profiles []MarketProfile `json:"profiles"`
	}
	if err := json.Unmarshal(MarketProfiles, &document); err != nil || document.Version != 1 {
		panic("invalid compiled market profile catalog")
	}
	ids, hashes := map[string]bool{}, map[string]bool{}
	hashPattern := regexp.MustCompile(`^[a-f0-9]{56}$`)
	for _, p := range document.Profiles {
		key := p.Network + ":" + p.PaymentHash
		if p.ID == "" || ids[p.ID] || hashes[key] || p.Network != "mainnet" || !hashPattern.MatchString(p.PaymentHash) || p.Evidence.Ticket == "" || p.Evidence.Reason == "" || p.MaxOrders < 1 || p.MaxOrders > 10 && (p.ID != "cnft-v3-escrow" || p.MaxOrders > 16) {
			panic(fmt.Sprintf("invalid market profile %q", p.ID))
		}
		if p.Language != "PlutusV1" && p.Language != "PlutusV2" && p.Language != "PlutusV3" && p.Language != "Native" {
			panic("invalid market script language")
		}
		expectedActions := 5
		if _, ok := p.Actions["settleAuction"]; ok {
			expectedActions++
		}
		if len(p.Actions) != expectedActions {
			panic("incomplete market action gate")
		}
		for _, a := range []string{"buy", "unlist", "migrate", "acceptOffer", "cancelOffer"} {
			if _, ok := p.Actions[a]; !ok {
				panic("missing market action gate")
			}
		}
		if p.Role == "fee" || p.Role == "treasury" || p.Role == "configuration" || p.Role == "mint" {
			for _, enabled := range p.Actions {
				if enabled {
					panic("dependency cannot authorize market orders")
				}
			}
		}
		ids[p.ID], hashes[key] = true, true
	}
	return document.Profiles
})

func (p MarketProfile) Allows(action string) bool { return p.Actions[action] }

func copyProfile(p MarketProfile) MarketProfile {
	actions := make(map[string]bool, len(p.Actions))
	for action, enabled := range p.Actions {
		actions[action] = enabled
	}
	p.Actions = actions
	p.Evidence.Vectors = append([]string(nil), p.Evidence.Vectors...)
	return p
}

func MarketProfileByID(id string) (MarketProfile, bool) {
	for _, p := range loadProfiles() {
		if p.ID == id {
			return copyProfile(p), true
		}
	}
	return MarketProfile{}, false
}

func MarketProfileByHash(network, hash string) (MarketProfile, bool) {
	for _, p := range loadProfiles() {
		if p.Network == network && p.PaymentHash == hash {
			return copyProfile(p), true
		}
	}
	return MarketProfile{}, false
}

func MarketProfilesList() []MarketProfile {
	out := make([]MarketProfile, 0, len(loadProfiles()))
	for _, p := range loadProfiles() {
		out = append(out, copyProfile(p))
	}
	return out
}
