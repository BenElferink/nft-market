package transactions

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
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
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/fxamacker/cbor/v2"
	"github.com/jackc/pgx/v5"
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

// This deterministic ledger stub deliberately does not exercise Ogmios acquisition.
func (p *candidateCheckedProvider) HolderSnapshot(ctx context.Context, refs []cardano.Ref, history ...provider.Point) ([]cardano.UTxO, provider.Point, error) {
	if len(history) != 1 {
		return nil, provider.Point{}, fmt.Errorf("fixture needs one history checkpoint")
	}
	rows, err := p.Resolve(ctx, refs)
	return rows, history[0], err
}

type browserHolderPublication struct {
	Categories []config.BenefitCategory `json:"categories"`
	Evidence   []loyalty.HolderEvidence `json:"evidence"`
}

// Seed private prerequisites only; COSE proofs and authenticated node acquisition
// have separate boundary tests. Quote creation/revalidation remains production code.
func seedBrowserHolderPublication(t *testing.T, s *Service, publication browserHolderPublication, wallet Wallet, tip int64) (loyalty.Wallet, string) {
	t.Helper()
	ctx := context.Background()
	ls := s.Loyalty
	ls.Benefits = config.Benefits{Network: "mainnet", Categories: publication.Categories}
	ls.Benefits.Version = ls.Benefits.Fingerprint()
	if err := ls.Benefits.Validate(); err != nil {
		t.Fatal(err)
	}
	signer := &boundaryFeeSigner{key: ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x79}, 32))}
	if signer.KeyHash() != s.Release.FeeAuthorizationKeyHash {
		t.Fatal("fixture authorizer differs from release")
	}
	s.Signer = signer
	ls.FeeAuthorizationKeyHash = signer.KeyHash()
	ls.Ledger = s.Provider.(*candidateCheckedProvider)
	session := strings.Repeat("f", 64)
	sessionDigest := sha256.Sum256([]byte(session))
	sessionHash := hex.EncodeToString(sessionDigest[:])
	actor := "stake:" + cardano.Stake(wallet.ChangeAddress)
	if _, err := ls.DB.Pool.Exec(ctx, `INSERT INTO loyalty_sessions(token_hash,network,payment_address,actor,expires_at) VALUES($1,'mainnet',$2,$3,clock_timestamp()+interval '1 hour')`, sessionHash, wallet.ChangeAddress, actor); err != nil {
		t.Fatal(err)
	}
	addresses := map[string]bool{wallet.ChangeAddress: true}
	w := loyalty.Wallet{ChangeAddress: wallet.ChangeAddress, Addresses: wallet.Addresses}
	for _, e := range publication.Evidence {
		addresses[e.HolderAddress] = true
		w.HolderHints = append(w.HolderHints, loyalty.HolderHint{OutRef: e.OutRef, Unit: e.Unit})
		if _, err := ls.DB.Pool.Exec(ctx, `INSERT INTO chain_history_assets(unit,policy_id,quantity,first_slot,updated_slot) VALUES($1,$2,1,100,100)`, e.Unit, e.PolicyID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ls.DB.Pool.Exec(ctx, `INSERT INTO chain_history_cursor(chain,height,slot,block_hash,watch_hash,covered_slot,updated_at) VALUES('cardano',1,$1,$2,'private-holder-publication',$1,1)`, tip, strings.Repeat("e", 64)); err != nil {
		t.Fatal(err)
	}
	for address := range addresses {
		key, err := paymentKey(address, "mainnet")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = ls.DB.Pool.Exec(ctx, `INSERT INTO loyalty_payment_receipts(id,network,session_hash,actor,active_payment_address,holding_address,payment_key_hash,expires_at) VALUES($1,'mainnet',$2,$3,$4,$5,$6,clock_timestamp()+interval '1 hour')`, key, sessionHash, actor, wallet.ChangeAddress, address, key); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := ls.DB.Pool.Exec(ctx, `INSERT INTO loyalty_quotes(id,program_id,network,release_id,payment_address,actor,identity_verified,action,asset_count,operation_fingerprint,confirmed_count,tier,service_lovelace,expires_at,expires_at_slot,body_hash) SELECT repeat(md5('browser-history'||i),2),'browser-program','mainnet',$1,$2,$3,true,'list',1,repeat('f',64),0,0,5000000,clock_timestamp()+interval '1 hour',$4,repeat(md5('browser-history'||i),2) FROM generate_series(1,300)i`, s.Release.ID, wallet.ChangeAddress, actor, tip+300); err != nil {
		t.Fatal(err)
	}
	if _, err := ls.DB.Pool.Exec(ctx, `INSERT INTO loyalty_candidates(network,body_hash,program_id,quote_id,actor,identity_verified,action,expires_at_slot,status,stable_slot,stable_hash) SELECT network,body_hash,program_id,id,actor,true,action,expires_at_slot,'confirmed',100,repeat('e',64) FROM loyalty_quotes; INSERT INTO loyalty_credits(program_id,network,body_hash,actor,slot,block_hash) SELECT program_id,network,body_hash,actor,100,repeat('e',64) FROM loyalty_candidates`); err != nil {
		t.Fatal(err)
	}
	return w, session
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
	if _, err = db.Pool.Exec(ctx, `DROP SCHEMA IF EXISTS console_auth CASCADE; DROP SCHEMA IF EXISTS console_observe CASCADE; DROP SCHEMA public CASCADE; CREATE SCHEMA public`); err != nil {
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
		Release           config.Release            `json:"release"`
		Request           Request                   `json:"request"`
		Rows              []cardano.UTxO            `json:"rows"`
		Tip               int64                     `json:"tip"`
		Protocol          provider.Protocol         `json:"protocol"`
		Loyalty           bool                      `json:"loyalty"`
		Seeds             [][]byte                  `json:"seeds"`
		Seed              []byte                    `json:"seed"`
		RegistryRequest   *RegistryRequest          `json:"registryRequest"`
		HolderPublication *browserHolderPublication `json:"holderPublication"`
		ValidateOnly      bool                      `json:"validateOnly"`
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
		if fixture.Release.ServiceFeeVersion == "holder-v1" {
			signer := &boundaryFeeSigner{key: ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x79}, 32))}
			if signer.KeyHash() != fixture.Release.FeeAuthorizationKeyHash {
				t.Fatal("fixture authorizer differs from release")
			}
			s.Signer = signer
			s.Loyalty.FeeAuthorizationKeyHash = signer.KeyHash()
		}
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
		wallet := loyalty.Wallet{ChangeAddress: request.Wallet.ChangeAddress, Addresses: request.Wallet.Addresses}
		session := ""
		if fixture.HolderPublication != nil {
			wallet, session = seedBrowserHolderPublication(t, &s, *fixture.HolderPublication, request.Wallet, fixture.Tip)
		}
		quote, err := s.Loyalty.Quote(context.Background(), "mainnet", fixture.Release.ID, wallet, session, action, fingerprint, count, fixture.Tip)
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
	// Historical owner keys are deliberately unavailable to these fixtures.
	// Validate the original final body without fabricating a wallet signature.
	if fixture.ValidateOnly {
		fmt.Println("PRIVATE_VALIDATION: exact browser body accepted; signature submission unrun")
		return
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
	legacyReceipt := false
	if fixture.Release.ServiceFeeVersion == "holder-v1" {
		legacyReceipt, e = hasLegacyFeeAuthorization(signed, fixture.Release.FeeAuthorizationKeyHash)
		if e != nil {
			t.Fatal(e)
		}
	}
	if legacyReceipt {
		if len(signed.Ledger.RequiredSigners()) != 1 {
			t.Fatal("legacy authorization changed the one-signer body")
		}
		if err := cardano.VerifyLegacyFeeAuthorization(signed, fixture.Release.FeeAuthorizationKeyHash); err != nil {
			t.Fatal(err)
		}
		// Reuse the identical body and native policy, retaining only valid wallet
		// signatures. Removing private authority must make ledger policy fail.
		var nativeWitnesses map[uint64]cbor.RawMessage
		if err := cardano.Decode(signed.Witness, &nativeWitnesses); err != nil {
			t.Fatal(err)
		}
		nativeWitnesses[0] = enc(t, witnesses)
		// The body and original datum preimages can contain valid indefinite
		// arrays. Preserve those bytes with the general ledger wire encoder.
		strippedWire, err := cbor.Marshal([]any{cbor.RawMessage(signed.Body), nativeWitnesses, true, nil})
		if err != nil {
			t.Fatal(err)
		}
		stripped, err := cardano.ParseTransaction(hex.EncodeToString(strippedWire))
		if err != nil {
			t.Fatal(err)
		}
		if _, invalid := common.FirstInvalidNativeScript(stripped.Ledger, stripped.Ledger.ValidityIntervalStart()); !invalid {
			t.Fatal("wallet-only transaction bypassed native fee authorization")
		}
		fmt.Println("LEGACY_AUTHORIZATION: exact one-signer body; private witness mandatory")
	}
	if fixture.HolderPublication != nil {
		var authorizerPresent bool
		for _, witness := range signed.Ledger.Witnesses().Vkey() {
			if cardano.KeyHash(witness.Vkey) == fixture.Release.FeeAuthorizationKeyHash {
				authorizerPresent = true
			}
		}
		if !authorizerPresent {
			t.Fatal("provider did not receive authorizer witness")
		}
		// Re-observing the same canonical successful body must credit it exactly once.
		for i := 0; i < 2; i++ {
			if err := s.Loyalty.DB.WithTx(context.Background(), func(dbtx pgx.Tx) error {
				return loyalty.ObserveStable(context.Background(), dbtx, "mainnet", fixture.Tip+1, strings.Repeat("d", 64), []string{hash}, nil)
			}); err != nil {
				t.Fatal(err)
			}
		}
		var credits int
		if err := s.Loyalty.DB.Pool.QueryRow(context.Background(), `SELECT count(*) FROM loyalty_credits WHERE network='mainnet' AND body_hash=$1`, hash).Scan(&credits); err != nil || credits != 1 {
			t.Fatal("publication not credited once", credits, err)
		}
		fmt.Println("HOLDER_PUBLICATION: authorized, submitted, credited once")
	}
}
