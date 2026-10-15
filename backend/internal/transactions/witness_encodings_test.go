package transactions

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"slices"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
)

func TestCollateralKeyMissingOutsideRequiredSignersCannotSubmit(t *testing.T) {
	f := newBuyFixture(t)
	other := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x44}, 32))
	otherHash := cardano.KeyHash(other.Public().(ed25519.PublicKey))
	address, err := cardano.FromKeys(otherHash, "", "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	f.provider.rows[3].Address = address
	f.request.Wallet.Addresses = []string{address}
	f.refresh(t)
	validation, err := f.service.Validate(context.Background(), f.request)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(validation.RequiredKeys, otherHash) {
		t.Fatal("collateral key absent from validation")
	}
	f.sign(t, f.key)
	if _, err = f.service.Submit(context.Background(), f.request); err == nil || !strings.Contains(err.Error(), "collateral signature is missing") {
		t.Fatalf("missing collateral signature accepted: %v", err)
	}
	if f.provider.submissions != 0 {
		t.Fatal("incomplete witnesses reached provider")
	}
	rows := []any{}
	for _, key := range []ed25519.PrivateKey{f.key, other} {
		rows = append(rows, []any{key.Public().(ed25519.PublicKey), ed25519.Sign(key, decodeHex(t, validation.BodyHash))})
	}
	f.request.Witnesses = hex.EncodeToString(enc(t, map[uint64]any{0: rows}))
	if _, err = f.service.Submit(context.Background(), f.request); err != nil {
		t.Fatal(err)
	}
	if f.provider.submissions != 1 {
		t.Fatal("complete witnesses were not submitted")
	}
	actual, err := cardano.ParseTransaction(f.provider.submitted)
	if err != nil || actual.Hash != validation.BodyHash {
		t.Fatal("body changed", err)
	}
}
