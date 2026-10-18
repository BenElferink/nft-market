package loyalty

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/jackc/pgx/v5"
	"strconv"
)

func TestFeeBoundaries(t *testing.T) {
	for _, row := range []struct {
		count         int64
		tier          int
		single, batch int64
	}{{0, 0, 5000000, 25000000}, {99, 0, 5000000, 25000000}, {100, 1, 4000000, 20000000}, {199, 1, 4000000, 20000000}, {200, 2, 3000000, 15000000}, {299, 2, 3000000, 15000000}, {300, 3, 2000000, 10000000}, {1000000, 3, 2000000, 10000000}} {
		tier, single := Fee(row.count, 1)
		_, batch := Fee(row.count, 10)
		if tier != row.tier || single != row.single || batch != row.batch {
			t.Fatalf("count%d: tier%d single%d batch%d", row.count, tier, single, batch)
		}
	}
}

func TestQuoteExpirySharesTheAuthoritativeClockInstant(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	w, _ := wallet(t, false)
	activate(t, s)
	instant := time.Now().UTC().Truncate(time.Second).Add(999 * time.Millisecond)
	slot, err := provider.CurrentSlot("mainnet", instant)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Pool.Exec(ctx, `UPDATE loyalty_programs SET stable_slot=$1`, slot-2160); err != nil {
		t.Fatal(err)
	}
	fingerprint, _ := Fingerprint(map[string]any{"action": "list"})
	quote, err := s.Quote(ctx, "mainnet", "r1", w, "", "list", fingerprint, 1, slot, instant)
	if err != nil {
		t.Fatal(err)
	}
	expirySlot, err := provider.CurrentSlot("mainnet", quote.ExpiresAt)
	if err != nil || quote.ExpiresAtSlot != strconv.FormatInt(expirySlot, 10) || expirySlot != slot+300 || !quote.ExpiresAt.Equal(instant.Add(5*time.Minute)) {
		t.Fatalf("quote bounds disagree: %+v expirySlot=%d err=%v", quote, expirySlot, err)
	}
	if _, err = s.ValidateQuote(ctx, quote.ID, "mainnet", "r1", w.ChangeAddress, fingerprint, 1, "", expirySlot); err != nil {
		t.Fatal("aligned builder expiry was rejected", err)
	}
	if _, err = s.ValidateQuote(ctx, quote.ID, "mainnet", "r1", w.ChangeAddress, fingerprint, 1, "", expirySlot+1); err == nil {
		t.Fatal("body beyond aligned expiry accepted")
	}
}
func TestFingerprintCanonicalObjectKeys(t *testing.T) {
	a, _ := Fingerprint(struct {
		Action string           `json:"action"`
		Items  []map[string]any `json:"items"`
	}{"list", []map[string]any{{"quantity": "1", "unit": "x"}}})
	b, _ := Fingerprint(map[string]any{"items": []any{map[string]any{"unit": "x", "quantity": "1"}}, "action": "list"})
	if a != b {
		t.Fatal("typed and decoded object diverged")
	}
}
func fixture(t *testing.T, beforeMigrate ...func(*store.DB)) Service {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL absent; loyalty PostgreSQL integration not run")
	}
	u, e := url.Parse(raw)
	if e != nil || !config.Loopback(u.Hostname()) || u.Path != "/aggro_go_ci" || u.RawQuery != "" {
		t.Fatal("requires isolated loopback aggro_go_ci")
	}
	ctx := context.Background()
	db, e := store.Open(ctx, config.Config{DatabaseURL: raw})
	if e != nil {
		t.Fatal(e)
	}
	conn, e := db.Pool.Acquire(ctx)
	if e != nil {
		t.Fatal(e)
	}
	for {
		var locked bool
		if e = conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(714903518)`).Scan(&locked); e != nil {
			t.Fatal(e)
		}
		if locked {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Cleanup(func() { conn.Exec(ctx, `SELECT pg_advisory_unlock(714903518)`); conn.Release(); db.Close() })
	if _, e = db.Pool.Exec(ctx, `DROP SCHEMA IF EXISTS console_auth CASCADE; DROP SCHEMA IF EXISTS console_observe CASCADE; DROP SCHEMA public CASCADE; CREATE SCHEMA public`); e != nil {
		t.Fatal(e)
	}
	for _, setup := range beforeMigrate {
		setup(db)
	}
	if _, e = db.Migrate(ctx); e != nil {
		t.Fatal(e)
	}
	return Service{DB: db}
}
func key(seed byte) ed25519.PrivateKey { return ed25519.NewKeyFromSeed(bytes.Repeat([]byte{seed}, 32)) }
func wallet(t *testing.T, stake bool) (Wallet, ed25519.PrivateKey) {
	t.Helper()
	payment := key(1)
	staking := key(2)
	stakeHash := ""
	signer := payment
	if stake {
		stakeHash = cardano.KeyHash(staking.Public().(ed25519.PublicKey))
		signer = staking
	}
	address, e := cardano.FromKeys(cardano.KeyHash(payment.Public().(ed25519.PublicKey)), stakeHash, "mainnet")
	if e != nil {
		t.Fatal(e)
	}
	return Wallet{ChangeAddress: address}, signer
}
func proof(t *testing.T, message, address string, k ed25519.PrivateKey) (string, string) {
	t.Helper()
	a, e := common.NewAddress(address)
	if e != nil {
		t.Fatal(e)
	}
	raw, e := a.Bytes()
	if e != nil {
		t.Fatal(e)
	}
	enc := func(v any) []byte {
		b, e := cardano.Encode(v)
		if e != nil {
			t.Fatal(e)
		}
		return b
	}
	protected := enc(map[any]any{int64(1): int64(-8), "address": raw})
	payload := []byte(message)
	sig := ed25519.Sign(k, enc([]any{"Signature1", protected, []byte{}, payload}))
	return hex.EncodeToString(enc([]any{protected, map[any]any{}, payload, sig})), hex.EncodeToString(enc(map[int64]any{1: int64(1), 3: int64(-8), -1: int64(6), -2: []byte(k.Public().(ed25519.PublicKey))}))
}
func verifyWallet(t *testing.T, s Service, w Wallet, k ed25519.PrivateKey) string {
	t.Helper()
	c, e := s.Challenge(context.Background(), "mainnet", w)
	if e != nil {
		t.Fatal(e)
	}
	sig, pub := proof(t, c.Message, c.Address, k)
	session, e := s.Verify(context.Background(), "mainnet", c.ChallengeID, sig, pub)
	if e != nil {
		t.Fatal(e)
	}
	return session.SessionToken
}
func activate(t *testing.T, s Service) {
	t.Helper()
	ctx := context.Background()
	_, e := s.DB.Pool.Exec(ctx, `INSERT INTO loyalty_programs(id,network,activation_slot,activation_hash,enabled) VALUES('launch1','mainnet',100,$1,true)`, strings.Repeat("a", 64))
	if e != nil {
		t.Fatal(e)
	}
	if e = s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		return ObserveStable(ctx, tx, "mainnet", 100, strings.Repeat("a", 64), nil, nil)
	}); e != nil {
		t.Fatal(e)
	}
}
func TestIdentityChallengeSingleUseAndBindings(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	w, k := wallet(t, true)
	c, e := s.Challenge(ctx, "mainnet", w)
	if e != nil {
		t.Fatal(e)
	}
	if c.Address != cardano.Stake(w.ChangeAddress) {
		t.Fatal("stake address must be signed")
	}
	wrongSig, wrongPub := proof(t, c.Message, w.ChangeAddress, key(1))
	if _, e = s.Verify(ctx, "mainnet", c.ChallengeID, wrongSig, wrongPub); !errors.Is(e, ErrInvalid) {
		t.Fatal("payment signature bypassed stake proof", e)
	}
	sig, pub := proof(t, c.Message, c.Address, k)
	if _, e = s.Verify(ctx, "preview", c.ChallengeID, sig, pub); !errors.Is(e, ErrInvalid) {
		t.Fatal("cross network proof accepted")
	}
	var successes atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, e := s.Verify(ctx, "mainnet", c.ChallengeID, sig, pub); e == nil {
				successes.Add(1)
			}
		}()
	}
	wg.Wait()
	if successes.Load() != 1 {
		t.Fatalf("nonce consumed%d times", successes.Load())
	}
	enterprise, pk := wallet(t, false)
	token := verifyWallet(t, s, enterprise, pk)
	if _, verified, e := s.actor(ctx, "mainnet", enterprise, token); e != nil || !verified {
		t.Fatal("payment fallback unavailable", e)
	}
	if _, _, e = s.actor(ctx, "mainnet", w, token); !errors.Is(e, ErrInvalid) {
		t.Fatal("session changed payment wallet")
	}
	if _, e = s.DB.Pool.Exec(ctx, `UPDATE loyalty_sessions SET expires_at=clock_timestamp()-interval '1 second'`); e != nil {
		t.Fatal(e)
	}
	if _, _, e = s.actor(ctx, "mainnet", enterprise, token); !errors.Is(e, ErrInvalid) {
		t.Fatal("expired session accepted")
	}
	c, e = s.Challenge(ctx, "mainnet", w)
	if e != nil {
		t.Fatal(e)
	}
	s.DB.Pool.Exec(ctx, `UPDATE loyalty_challenges SET expires_at=clock_timestamp()-interval '1 second' WHERE id=$1`, c.ChallengeID)
	sig, pub = proof(t, c.Message, c.Address, k)
	if _, e = s.Verify(ctx, "mainnet", c.ChallengeID, sig, pub); !errors.Is(e, ErrInvalid) {
		t.Fatal("expired challenge accepted")
	}
}
func TestQuoteBindingStableCreditRestartAndRollback(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	w, k := wallet(t, true)
	session := verifyWallet(t, s, w, k)
	fingerprint, _ := Fingerprint(map[string]any{"action": "list"})
	if _, e := s.Quote(ctx, "mainnet", "r1", w, session, "list", fingerprint, 1, 101); !errors.Is(e, ErrUnavailable) {
		t.Fatal("unconfigured program issued quote", e)
	}
	activate(t, s)
	quote, e := s.Quote(ctx, "mainnet", "r1", w, session, "list", fingerprint, 1, 101)
	if e != nil {
		t.Fatal(e)
	}
	if quote.ServiceLovelace != "5000000" || !quote.IdentityVerified {
		t.Fatal("incorrect quote", quote)
	}
	hash := strings.Repeat("b", 64)
	for _, test := range []struct {
		network, release, address, fp string
		count                         int
		ttl                           int64
	}{{"preview", "r1", w.ChangeAddress, fingerprint, 1, 200}, {"mainnet", "r2", w.ChangeAddress, fingerprint, 1, 200}, {"mainnet", "r1", w.ChangeAddress, strings.Repeat("a", 64), 1, 200}, {"mainnet", "r1", w.ChangeAddress, fingerprint, 2, 200}, {"mainnet", "r1", w.ChangeAddress, fingerprint, 1, 402}} {
		if _, e = s.ValidateQuote(ctx, quote.ID, test.network, test.release, test.address, test.fp, test.count, hash, test.ttl); e == nil {
			t.Fatal("mismatched quote accepted")
		}
	}
	validated, e := s.ValidateQuote(ctx, quote.ID, "mainnet", "r1", w.ChangeAddress, fingerprint, 1, "", 200)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.DB.Pool.QueryRow(ctx, `SELECT body_hash IS NULL FROM loyalty_quotes WHERE id=$1`, quote.ID).Scan(new(bool)); e != nil {
		t.Fatal(e)
	}
	validated, e = s.ValidateQuote(ctx, quote.ID, "mainnet", "r1", w.ChangeAddress, fingerprint, 1, hash, 200)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.ValidateQuote(ctx, quote.ID, "mainnet", "r1", w.ChangeAddress, fingerprint, 1, strings.Repeat("c", 64), 200); !errors.Is(e, ErrInvalid) {
		t.Fatal("quote rebound")
	}
	if e = s.RecordCandidate(ctx, validated, hash); e != nil {
		t.Fatal(e)
	}
	if e = s.RecordCandidate(ctx, validated, hash); e != nil {
		t.Fatal("candidate retry failed", e)
	}
	summary, e := s.Summary(ctx, "mainnet", w, session)
	if e != nil || summary.ConfirmedCount != 0 || summary.PendingCount != 1 {
		t.Fatal("pending counted confirmed", summary, e)
	}
	observe := func(slot int64, block string, success, failed []string) {
		t.Helper()
		if e = s.DB.WithTx(ctx, func(tx pgx.Tx) error { return ObserveStable(ctx, tx, "mainnet", slot, block, success, failed) }); e != nil {
			t.Fatal(e)
		}
	}
	observe(150, strings.Repeat("d", 64), []string{hash}, nil)
	observe(150, strings.Repeat("d", 64), []string{hash}, nil)
	s = Service{DB: s.DB}
	summary, e = s.Summary(ctx, "mainnet", w, session)
	if e != nil || summary.ConfirmedCount != 1 || summary.PendingCount != 0 {
		t.Fatal("stable restart/idempotence", summary, e)
	}
	if e = s.DB.WithTx(ctx, func(tx pgx.Tx) error { return Rollback(ctx, tx, "mainnet", 100, strings.Repeat("a", 64)) }); e != nil {
		t.Fatal(e)
	}
	summary, e = s.Summary(ctx, "mainnet", w, session)
	if e != nil || summary.ConfirmedCount != 0 || summary.Health != "suspended" {
		t.Fatal("rollback did not invalidate", summary, e)
	}
	if _, e = s.Quote(ctx, "mainnet", "r1", w, session, "list", fingerprint, 1, 201); !errors.Is(e, ErrUnavailable) {
		t.Fatal("suspended program quoted")
	}
}
func TestUnverifiedAndFailedTransactionsNeverEarnCredit(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	w, k := wallet(t, true)
	session := verifyWallet(t, s, w, k)
	activate(t, s)
	fingerprint, _ := Fingerprint(map[string]any{"action": "buy"})
	var successful, failed []string
	for i, token := range []string{"", session} {
		q, e := s.Quote(ctx, "mainnet", "r", w, token, "buy", fingerprint, 2, 101)
		if e != nil {
			t.Fatal(e)
		}
		if q.ServiceLovelace != "25000000" {
			t.Fatal("wrong batch quote")
		}
		hash := strings.Repeat(string(rune('b'+i)), 64)
		v, e := s.ValidateQuote(ctx, q.ID, "mainnet", "r", w.ChangeAddress, fingerprint, 2, hash, 200)
		if e != nil {
			t.Fatal(e)
		}
		if e = s.RecordCandidate(ctx, v, hash); e != nil {
			t.Fatal(e)
		}
		if i == 0 {
			successful = append(successful, hash)
		} else {
			failed = append(failed, hash)
		}
	}
	if e := s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		return ObserveStable(ctx, tx, "mainnet", 150, strings.Repeat("d", 64), successful, failed)
	}); e != nil {
		t.Fatal(e)
	}
	summary, e := s.Summary(ctx, "mainnet", w, session)
	if e != nil || summary.ConfirmedCount != 0 || summary.PendingCount != 0 {
		t.Fatal("failed/unverified earned", summary, e)
	}
	if _, e = s.DB.Pool.Exec(ctx, `UPDATE loyalty_programs SET stable_updated_at=clock_timestamp()-interval '6 minutes'`); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Quote(ctx, "mainnet", "r", w, session, "buy", fingerprint, 1, 201); !errors.Is(e, ErrUnavailable) {
		t.Fatal("stale accounting quoted")
	}
}
