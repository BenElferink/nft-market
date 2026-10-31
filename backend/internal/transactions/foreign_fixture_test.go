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

// Only go test reads this unsigned browser fixture. Production capability
// decisions always come from the compiled profile catalog; integration tests
// may compile an isolated backend copy with a reviewed fixture catalog.
func TestBrowserForeignPreparedFixture(t *testing.T) {
	path := os.Getenv("NFT_MARKET_PRIVATE_BROWSER_FIXTURE")
	if path == "" {
		t.Skip("invoked by foreign browser integration")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Release  config.Release    `json:"release"`
		Request  Request           `json:"request"`
		Rows     []cardano.UTxO    `json:"rows"`
		Protocol provider.Protocol `json:"protocol"`
		Tip      int64             `json:"tip"`
	}
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	p := &privateProvider{rows: fixture.Rows, protocol: fixture.Protocol, tip: fixture.Tip}
	s := Service{Activation: config.Activation{MarketIsLive: true}, Provider: p, Release: &fixture.Release, Network: "mainnet"}
	prepared, err := s.Prepare(context.Background(), PrepareRequest{Intent: fixture.Request.Intent, Wallet: fixture.Request.Wallet})
	if err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(prepared)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Printf("PREPARED_INTENT:%s\n", out)
}
