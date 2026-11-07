package transactions

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/loyalty"
	"github.com/benelferink/nft-market/backend/internal/provider"
)

// Uses the normal production graph. No catalog or private-code override exists.
func TestBrowserJPGGeneralBatchAuthorizationFixture(t *testing.T) {
	file := os.Getenv("NFT_MARKET_PRIVATE_BROWSER_FIXTURE")
	if file == "" {
		t.Skip("invoked by exact native JPG browser integration")
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Release  config.Release    `json:"release"`
		Request  Request           `json:"request"`
		Rows     []cardano.UTxO    `json:"rows"`
		Tip      int64             `json:"tip"`
		Protocol provider.Protocol `json:"protocol"`
		Seed     []byte            `json:"seed"`
	}
	if err = json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	p := &privateProvider{rows: f.Rows, tip: f.Tip, protocol: f.Protocol}
	db := quotedBrowserDatabase(t, f.Tip)
	authority := &boundaryFeeSigner{key: ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x79}, 32))}
	if authority.KeyHash() != f.Release.FeeAuthorizationKeyHash {
		t.Fatal("fixture authority differs from immutable release")
	}
	s := Service{Activation: config.Activation{MarketIsLive: true}, Provider: p, Release: &f.Release, Network: "mainnet", Loyalty: &db, Signer: authority}
	db.FeeAuthorizationKeyHash = authority.KeyHash()
	fingerprint, count, err := feeOperation(f.Request, nil)
	if err != nil || count != 2 {
		t.Fatal("JPG batch fee operation must count exactly two sources", count, err)
	}
	quote, err := db.Quote(ctx, "mainnet", f.Release.ID, loyalty.Wallet{ChangeAddress: f.Request.Wallet.ChangeAddress, Addresses: f.Request.Wallet.Addresses}, "", "buy", fingerprint, count, f.Tip)
	if err != nil {
		t.Fatal(err)
	}
	f.Request.FeeQuoteID = quote.ID
	validated, err := s.Validate(ctx, f.Request)
	if err != nil {
		t.Fatal("actual private native JPG validation", err)
	}
	tx, err := cardano.ParseTransaction(f.Request.CBOR)
	if err != nil {
		t.Fatal(err)
	}
	if tx.Ledger.AssetMint() != nil || len(tx.Ledger.RequiredSigners()) != 2 {
		t.Fatal("V2 native ask unexpectedly used mint or V1 authority strategy")
	}
	if len(f.Seed) != 32 {
		t.Fatal("missing deterministic local wallet seed")
	}
	wallet := ed25519.NewKeyFromSeed(f.Seed)
	f.Request.Witnesses = hex.EncodeToString(enc(t, map[uint64]any{0: []any{[]any{wallet.Public().(ed25519.PublicKey), ed25519.Sign(wallet, decodeHex(t, tx.Hash))}}}))
	without := s
	without.Signer = nil
	if _, err = without.Submit(ctx, f.Request); err == nil || p.submissions != 0 {
		t.Fatal("native JPG reached provider without private authorizer", err)
	}
	hash, err := s.Submit(ctx, f.Request)
	if err != nil || hash != validated.BodyHash || p.submissions != 1 {
		t.Fatal("native JPG actual authorizer submission", err)
	}
	signed, err := cardano.ParseTransaction(p.submitted)
	if err != nil || !bytes.Equal(signed.Body, tx.Body) {
		t.Fatal("authorizer changed exact browser body", err)
	}
	found := false
	for _, w := range signed.Ledger.Witnesses().Vkey() {
		if cardano.KeyHash(w.Vkey) == authority.KeyHash() {
			found = ed25519.Verify(ed25519.PublicKey(w.Vkey), decodeHex(t, signed.Hash), w.Signature)
		}
	}
	if !found {
		t.Fatal("real private authorizer signature missing or invalid")
	}
	var candidates int
	if err = db.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM loyalty_candidates WHERE network='mainnet' AND body_hash=$1 AND quote_id=$2 AND status='pending'`, signed.Hash, quote.ID).Scan(&candidates); err != nil || candidates != 1 {
		t.Fatal("source-bound candidate was not persisted once", candidates, err)
	}
	fmt.Println("JPG_BATCH_AUTHORIZATION: two source orders; exact two-signer V2 body; private key mandatory; one SQL candidate")
}
