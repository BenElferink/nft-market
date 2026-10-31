package transactions

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/registry"
)

// Candidate catalog data exists only in this go-test process. Production still
// requires the independent deployment catalog gate before Prepare or Validate.
func cnftAuctionCandidateCatalog(t *testing.T, disabled bool) {
	t.Helper()
	var catalog struct {
		Version  int               `json:"version"`
		Profiles []json.RawMessage `json:"profiles"`
	}
	if e := json.Unmarshal(registry.MarketProfiles, &catalog); e != nil {
		t.Fatal(e)
	}
	found := false
	for i, raw := range catalog.Profiles {
		var p map[string]any
		if e := json.Unmarshal(raw, &p); e != nil {
			t.Fatal(e)
		}
		if p["id"] == "cnft-v3-auction" {
			found = true
			if disabled {
				actions, ok := p["actions"].(map[string]any)
				if !ok {
					t.Fatal("auction test catalog has no action map")
				}
				actions["settleAuction"] = false
				catalog.Profiles[i], _ = json.Marshal(p)
			}
		}
	}
	if !found {
		profile := map[string]any{"id": "cnft-v3-auction", "venue": "cnftio", "network": "mainnet", "paymentHash": cardano.CNFTAuctionHash, "language": "PlutusV1", "role": "market", "abi": "cnft-v3-auction", "actions": map[string]bool{"buy": false, "unlist": false, "migrate": false, "acceptOffer": false, "cancelOffer": false, "settleAuction": !disabled}, "migration": "two-step", "composition": "coupled-auction", "maxOrders": 1, "evidence": map[string]any{"source": "https://github.com/Canonical-LLC/cnft-io-marketplace/tree/b3be3865cfb5fa4175c06bbae74575896de9023f", "revision": "b3be3865cfb5fa4175c06bbae74575896de9023f", "vectors": []string{}, "ticket": "NFT-164", "reason": "Explicit test-only candidate for original published auction bytecode"}}
		raw, e := json.Marshal(profile)
		if e != nil {
			t.Fatal(e)
		}
		catalog.Profiles = append(catalog.Profiles, raw)
	}
	var e error
	registry.MarketProfiles, e = json.Marshal(catalog)
	if e != nil {
		t.Fatal(e)
	}
}
func TestBrowserCNFTAuctionFixture(t *testing.T) {
	file := os.Getenv("NFT_MARKET_PRIVATE_BROWSER_FIXTURE")
	if file == "" {
		t.Skip("invoked by exact CNFT auction browser proof")
	}
	raw, e := os.ReadFile(file)
	if e != nil {
		t.Fatal(e)
	}
	var f struct {
		Release       config.Release    `json:"release"`
		Request       Request           `json:"request"`
		Rows          []cardano.UTxO    `json:"rows"`
		Tip           int64             `json:"tip"`
		Protocol      provider.Protocol `json:"protocol"`
		Prepare       bool              `json:"prepare"`
		NoAdmission   bool              `json:"noAdmission"`
		ActualCatalog bool              `json:"actualCatalog"`
	}
	if e = json.Unmarshal(raw, &f); e != nil {
		t.Fatal(e)
	}
	if !f.ActualCatalog || f.NoAdmission {
		cnftAuctionCandidateCatalog(t, f.NoAdmission)
	}
	p := &privateProvider{rows: f.Rows, tip: f.Tip, protocol: f.Protocol}
	s := Service{Activation: config.Activation{MarketIsLive: true}, Provider: p, Release: &f.Release, Network: "mainnet"}
	if f.Prepare {
		intent, e := s.Prepare(context.Background(), PrepareRequest{Intent: f.Request.Intent, Wallet: f.Request.Wallet})
		if e != nil {
			t.Fatal(e)
		}
		out, e := json.Marshal(intent)
		if e != nil {
			t.Fatal(e)
		}
		fmt.Println("CNFT_AUCTION_PREPARED:" + string(out))
		return
	}
	result, e := s.Validate(context.Background(), f.Request)
	if e != nil {
		t.Fatal(e)
	}
	if result.BodyHash != f.Request.BodyHash || p.submissions != 0 {
		t.Fatal("private validation changed body or submitted it")
	}
	fmt.Println("CNFT_AUCTION_VALIDATION: exact independently prepared final body accepted; service-free; no signing or submission")
}
