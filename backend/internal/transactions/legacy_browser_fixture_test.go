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
)

// Public historical owner hashes have no signing keys in this repository.
// This hook validates final unsigned browser CBOR against the same production
// rules; separate synthetic-key cases exercise signatures and private submit.
func TestBrowserLegacyUnsignedValidationFixture(t *testing.T) {
	path := os.Getenv("NFT_MARKET_PRIVATE_BROWSER_FIXTURE")
	if path == "" {
		t.Skip("invoked by legacy browser integration")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Release  config.Release
		Request  Request
		Rows     []cardano.UTxO
		Protocol provider.Protocol
		Tip      int64
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	s := Service{Activation: config.Activation{MarketIsLive: true}, Provider: &privateProvider{rows: fixture.Rows, protocol: fixture.Protocol, tip: fixture.Tip}, Release: &fixture.Release, Network: "mainnet"}
	validated, err := s.Validate(context.Background(), fixture.Request)
	if err != nil {
		t.Fatal(err)
	}
	if validated.BodyHash != fixture.Request.BodyHash {
		t.Fatal("browser and Go body hashes differ")
	}
	fmt.Printf("LEGACY_UNSIGNED_VALIDATED:%s\n", validated.BodyHash)
}
