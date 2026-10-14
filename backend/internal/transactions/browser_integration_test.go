package transactions

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
)

// A private test runner receives browser-produced CBOR and approved fixture
// scripts. This hook is compiled only into go test; it never enters the API.
func TestBrowserProducedTransactionFixture(t *testing.T) {
	path := os.Getenv("NFT_MARKET_PRIVATE_BROWSER_FIXTURE")
	if path == "" {
		t.Skip("run packages/tx/src/browser-go.integration.test.ts for actual browser construction")
	}
	raw, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	var fixture struct {
		Release         config.Release    `json:"release"`
		Request         Request           `json:"request"`
		Rows            []cardano.UTxO    `json:"rows"`
		Tip             int64             `json:"tip"`
		Protocol        provider.Protocol `json:"protocol"`
		Seed            []byte            `json:"seed"`
		RegistryRequest *RegistryRequest  `json:"registryRequest"`
	}
	if e = json.Unmarshal(raw, &fixture); e != nil {
		t.Fatal(e)
	}
	p := &privateProvider{rows: fixture.Rows, tip: fixture.Tip, protocol: fixture.Protocol}
	s := Service{Provider: p, Release: &fixture.Release, Network: "mainnet"}
	request := fixture.Request
	var v Validation
	if fixture.RegistryRequest != nil {
		request = fixture.RegistryRequest.transaction()
		v, e = s.ValidateRegistry(context.Background(), *fixture.RegistryRequest)
	} else {
		v, e = s.Validate(context.Background(), request)
	}
	if e != nil {
		t.Fatalf("actual browser-built transaction rejected by Go: %v", e)
	}
	if v.BodyHash != request.BodyHash {
		t.Fatal("browser and Go body hashes diverge")
	}
	if len(fixture.Seed) != 32 {
		t.Fatal("private fixture signing seed must be exactly 32 bytes")
	}
	key := ed25519.NewKeyFromSeed(fixture.Seed)
	tx, e := cardano.ParseTransaction(request.CBOR)
	if e != nil {
		t.Fatal(e)
	}
	w := map[uint64]any{0: []any{[]any{key.Public().(ed25519.PublicKey), ed25519.Sign(key, decodeHex(t, tx.Hash))}}}
	request.Witnesses = hex.EncodeToString(enc(t, w))
	var hash string
	if fixture.RegistryRequest != nil {
		fixture.RegistryRequest.Witnesses = request.Witnesses
		hash, e = s.SubmitRegistry(context.Background(), *fixture.RegistryRequest)
	} else {
		hash, e = s.Submit(context.Background(), request)
	}
	if e != nil {
		t.Fatalf("actual browser-built transaction failed private signature submission: %v", e)
	}
	if hash != v.BodyHash || p.submissions != 1 {
		t.Fatal("private provider did not receive original body exactly once")
	}
	signed, e := cardano.ParseTransaction(p.submitted)
	if e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(signed.Body, tx.Body) {
		t.Fatal("Go witness merge changed browser-produced body")
	}
}
