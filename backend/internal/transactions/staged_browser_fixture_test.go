package transactions

// The browser uses this private, bounded file handshake while the disposable
// PostgreSQL advisory lock remains held. The real quote survives the JavaScript
// build and is the exact quote validated and consumed by production submission.
// This file is compiled only into go test; no HTTP or operator endpoint exists.

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/loyalty"
	"github.com/benelferink/nft-market/backend/internal/provider"
)

func TestBrowserStagedListingFixture(t *testing.T) {
	file := os.Getenv("NFT_MARKET_PRIVATE_BROWSER_FIXTURE")
	if file == "" {
		t.Skip("invoked by staged browser integration")
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Release        config.Release    `json:"release"`
		Request        Request           `json:"request"`
		Rows           []cardano.UTxO    `json:"rows"`
		Protocol       provider.Protocol `json:"protocol"`
		Tip            int64             `json:"tip"`
		Seed           []byte            `json:"seed"`
		PreparedPath   string            `json:"preparedPath"`
		SubmissionPath string            `json:"submissionPath"`
	}
	if err = json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	directory := filepath.Dir(fixture.PreparedPath)
	if !filepath.IsAbs(directory) || !strings.HasPrefix(filepath.Base(directory), "aggro-staged-browser-") || filepath.Dir(fixture.SubmissionPath) != directory || filepath.Base(fixture.PreparedPath) != "prepared.json" || filepath.Base(fixture.SubmissionPath) != "submission.json" {
		t.Fatal("invalid private staged handshake paths")
	}
	ctx := context.Background()
	p := &privateProvider{rows: fixture.Rows, protocol: fixture.Protocol, tip: fixture.Tip}
	checked := &candidateCheckedProvider{privateProvider: p}
	s := Service{Activation: config.Activation{MarketIsLive: true}, Provider: checked, Release: &fixture.Release, Network: "mainnet"}
	prepared, err := s.Prepare(ctx, PrepareRequest{Intent: fixture.Request.Intent, Wallet: fixture.Request.Wallet})
	if err != nil {
		t.Fatal(err)
	}
	ls := quotedBrowserDatabase(t, fixture.Tip)
	s.Loyalty = &ls
	fingerprint, count, err := feeOperation(Request{Intent: prepared}, nil)
	if err != nil {
		t.Fatal(err)
	}
	quote, err := ls.Quote(ctx, "mainnet", fixture.Release.ID, loyalty.Wallet{ChangeAddress: fixture.Request.Wallet.ChangeAddress, Addresses: fixture.Request.Wallet.Addresses}, "", "list", fingerprint, count, fixture.Tip)
	if err != nil {
		t.Fatal(err)
	}
	prepared.FeeQuote = quote
	for i := range prepared.Payouts {
		if prepared.Payouts[i].Label == "Aggro service fee" {
			prepared.Payouts[i].Address = fixture.Release.ServiceAddress
			prepared.Payouts[i].Lovelace = quote.ServiceLovelace
		}
	}
	preparedBytes, err := json.Marshal(prepared)
	if err != nil {
		t.Fatal(err)
	}
	output, err := os.OpenFile(fixture.PreparedPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = output.Write(preparedBytes); err != nil {
		output.Close()
		t.Fatal(err)
	}
	if err = output.Close(); err != nil {
		t.Fatal(err)
	}
	var submission struct {
		Request Request `json:"request"`
		Cancel  bool    `json:"cancel"`
	}
	deadline := time.Now().Add(60 * time.Second)
	for {
		raw, err = os.ReadFile(fixture.SubmissionPath)
		if err == nil {
			if len(raw) > 400000 || json.Unmarshal(raw, &submission) != nil {
				t.Fatal("invalid private staged browser submission")
			}
			break
		}
		if !os.IsNotExist(err) || time.Now().After(deadline) {
			t.Fatal("staged browser handshake did not finish within 60 seconds", err)
		}
		time.Sleep(25 * time.Millisecond)
	}
	if submission.Cancel {
		return
	}
	request := submission.Request
	if request.FeeQuoteID != quote.ID {
		t.Fatal("the browser did not use its original stored fee quote")
	}
	item := prepared.Build.Items[0]
	// The unchanged browser body must reject missing/spent/replaced recovered
	// outputs and a changed current registry before any node submission.
	for _, scenario := range []string{"spent", "replaced", "royalty"} {
		changed := append([]cardano.UTxO(nil), fixture.Rows...)
		for i := range changed {
			if changed[i].Ref == *item.SourceUTxO && scenario != "royalty" {
				if scenario == "spent" {
					changed = append(changed[:i:i], changed[i+1:]...)
				} else {
					changed[i].TxHash = strings.Repeat("97", 32)
				}
				break
			}
			if scenario == "royalty" && changed[i].Address == fixture.Release.Scripts["registry"].Address {
				record, decodeErr := cardano.DecodeRegistry(changed[i].Datum)
				if decodeErr != nil {
					t.Fatal(decodeErr)
				}
				changed[i].Datum = registryData(t, record.Policy, record.Owner, uint64(record.RoyaltyBPS+100), record.MetadataHash, record.Stake, "")
				break
			}
		}
		p.rows = changed
		if _, err = s.Validate(ctx, request); err == nil {
			t.Fatalf("staged list accepted %s state", scenario)
		}
	}
	p.rows = fixture.Rows
	validation, err := s.Validate(ctx, request)
	if err != nil || validation.BodyHash != request.BodyHash {
		t.Fatal("independent Go validation rejected the browser listing", err)
	}
	if len(fixture.Seed) != ed25519.SeedSize {
		t.Fatal("private staged fixture signing seed must contain exactly 32 bytes")
	}
	tx, err := cardano.ParseTransaction(request.CBOR)
	if err != nil {
		t.Fatal(err)
	}
	key := ed25519.NewKeyFromSeed(fixture.Seed)
	request.Witnesses = hex.EncodeToString(enc(t, map[uint64]any{0: []any{[]any{key.Public().(ed25519.PublicKey), ed25519.Sign(key, decodeHex(t, tx.Hash))}}}))
	checked.beforeSubmit = func() error {
		var candidates int
		err := ls.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM loyalty_candidates WHERE network='mainnet' AND body_hash=$1 AND quote_id=$2 AND status='pending'`, tx.Hash, quote.ID).Scan(&candidates)
		if err != nil || candidates != 1 {
			return fmt.Errorf("exact quote candidate missing before dispatch: %d %v", candidates, err)
		}
		return nil
	}
	hash, err := s.Submit(ctx, request)
	if err != nil || hash != tx.Hash || p.submissions != 1 {
		t.Fatal("independent staged listing signature/submission failed", err)
	}
	signed, err := cardano.ParseTransaction(p.submitted)
	if err != nil || !bytes.Equal(signed.Body, tx.Body) {
		t.Fatal("staged listing body changed during witness assembly", err)
	}
	fmt.Printf("STAGED_LISTING_VALIDATED:%s\n", hash)
}
