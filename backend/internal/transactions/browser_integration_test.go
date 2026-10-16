package transactions

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/loyalty"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
)

// The production submit path must persist its candidate before node dispatch.
type candidateCheckedProvider struct {
	*privateProvider
	beforeSubmit func() error
}

func (p *candidateCheckedProvider) Submit(ctx context.Context, wire string) (string, error) {
	if p.beforeSubmit != nil {
		if err := p.beforeSubmit(); err != nil {
			return "", err
		}
	}
	return p.privateProvider.Submit(ctx, wire)
}

func quotedBrowserDatabase(t *testing.T, tip int64) loyalty.Service {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Fatal("quoted browser fixture requires TEST_DATABASE_URL")
	}
	u, err := url.Parse(raw)
	if err != nil || !config.Loopback(u.Hostname()) || u.Path != "/aggro_go_ci" || u.RawQuery != "" {
		t.Fatal("quoted browser fixture requires isolated loopback aggro_go_ci")
	}
	ctx := context.Background()
	db, err := store.Open(ctx, config.Config{DatabaseURL: raw})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.Pool.Acquire(ctx)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	for {
		var locked bool
		if err = conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(714903518)`).Scan(&locked); err != nil {
			t.Fatal(err)
		}
		if locked {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Cleanup(func() { conn.Exec(ctx, `SELECT pg_advisory_unlock(714903518)`); conn.Release(); db.Close() })
	if _, err = db.Pool.Exec(ctx, `DROP SCHEMA public CASCADE; CREATE SCHEMA public`); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Pool.Exec(ctx, `INSERT INTO loyalty_programs(id,network,activation_slot,activation_hash,enabled,health,stable_slot,stable_hash,stable_updated_at) VALUES('browser-program','mainnet',$1,$2,true,'healthy',$1,$2,clock_timestamp())`, tip-2160, strings.Repeat("e", 64)); err != nil {
		t.Fatal(err)
	}
	return loyalty.Service{DB: db}
}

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
		Loyalty         bool              `json:"loyalty"`
		Seeds           [][]byte          `json:"seeds"`
		Seed            []byte            `json:"seed"`
		RegistryRequest *RegistryRequest  `json:"registryRequest"`
	}
	if e = json.Unmarshal(raw, &fixture); e != nil {
		t.Fatal(e)
	}
	p := &privateProvider{rows: fixture.Rows, tip: fixture.Tip, protocol: fixture.Protocol}
	checkedProvider := &candidateCheckedProvider{privateProvider: p}
	s := Service{Provider: checkedProvider, Release: &fixture.Release, Network: "mainnet"}
	request := fixture.Request
	if fixture.RegistryRequest != nil {
		request = fixture.RegistryRequest.transaction()
	}
	if fixture.Loyalty {
		loyaltyStore := quotedBrowserDatabase(t, fixture.Tip)
		s.Loyalty = &loyaltyStore
		var operation *RegistryOperation
		action := ""
		if fixture.RegistryRequest != nil {
			operation = &fixture.RegistryRequest.Operation
			action = operation.Action
		} else {
			action = request.Intent.Build.Action
		}
		fingerprint, count, err := feeOperation(request, operation)
		if err != nil {
			t.Fatal(err)
		}
		quote, err := loyaltyStore.Quote(context.Background(), "mainnet", fixture.Release.ID, loyalty.Wallet{ChangeAddress: request.Wallet.ChangeAddress, Addresses: request.Wallet.Addresses}, "", action, fingerprint, count, fixture.Tip)
		if err != nil {
			t.Fatal(err)
		}
		request.FeeQuoteID = quote.ID
		if fixture.RegistryRequest != nil {
			fixture.RegistryRequest.FeeQuoteID = quote.ID
		}
		checkedProvider.beforeSubmit = func() error {
			var count int
			err := loyaltyStore.DB.Pool.QueryRow(context.Background(), `SELECT count(*) FROM loyalty_candidates WHERE network='mainnet' AND body_hash=$1 AND quote_id=$2 AND status='pending'`, request.BodyHash, quote.ID).Scan(&count)
			if err != nil {
				return err
			}
			if count != 1 {
				return fmt.Errorf("candidate missing before provider dispatch: %d", count)
			}
			return nil
		}
	}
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
	if len(fixture.Seeds) == 0 {
		fixture.Seeds = [][]byte{fixture.Seed}
	}
	tx, e := cardano.ParseTransaction(request.CBOR)
	if e != nil {
		t.Fatal(e)
	}
	witnesses := []any{}
	for _, seed := range fixture.Seeds {
		if len(seed) != 32 {
			t.Fatal("private fixture signing seed must be exactly 32 bytes")
		}
		key := ed25519.NewKeyFromSeed(seed)
		witnesses = append(witnesses, []any{key.Public().(ed25519.PublicKey), ed25519.Sign(key, decodeHex(t, tx.Hash))})
	}
	w := map[uint64]any{0: witnesses}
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
