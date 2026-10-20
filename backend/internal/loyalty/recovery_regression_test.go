package loyalty

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestConcurrentQuoteBindingKeepsOneBodyAndOneCandidate(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	activate(t, s)
	w, key := wallet(t, true)
	session := verifyWallet(t, s, w, key)
	fingerprint, _ := Fingerprint(map[string]any{"action": "list"})
	q, err := s.Quote(ctx, "mainnet", "r", w, session, "list", fingerprint, 1, 101)
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	type result struct {
		hash  string
		quote ValidatedQuote
		err   error
	}
	results := make(chan result, 12)
	var workers sync.WaitGroup
	for i := 0; i < cap(results); i++ {
		hash := strings.Repeat("b", 64)
		if i%2 == 0 {
			hash = strings.Repeat("c", 64)
		}
		workers.Add(1)
		go func() {
			defer workers.Done()
			<-start
			quote, err := s.ValidateQuote(ctx, q.ID, "mainnet", "r", w.ChangeAddress, fingerprint, 1, hash, 200)
			results <- result{hash, quote, err}
		}()
	}
	close(start)
	workers.Wait()
	close(results)
	var winner string
	accepted := 0
	for result := range results {
		if result.err != nil {
			if !errors.Is(result.err, ErrInvalid) {
				t.Fatal("unexpected concurrent validation failure", result.err)
			}
			continue
		}
		accepted++
		if winner != "" && winner != result.hash {
			t.Fatal("concurrent requests bound a quote to different bodies")
		}
		winner = result.hash
		if err := s.RecordCandidate(ctx, result.quote, result.hash); err != nil {
			t.Fatal("identical body attribution failed", err)
		}
	}
	if accepted != 6 {
		t.Fatal("same-body requests were not idempotent", accepted)
	}
	var body, actor string
	var candidates int
	if err := s.DB.Pool.QueryRow(ctx, `SELECT body_hash,actor,(SELECT count(*) FROM loyalty_candidates WHERE quote_id=$1) FROM loyalty_quotes WHERE id=$1`, q.ID).Scan(&body, &actor, &candidates); err != nil {
		t.Fatal(err)
	}
	if body != winner || actor != "stake:"+cardano.Stake(w.ChangeAddress) || candidates != 1 {
		t.Fatal("binding lost identity or duplicated attribution", body, actor, candidates)
	}
	var credits int
	if err := s.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM loyalty_credits`).Scan(&credits); err != nil || credits != 0 {
		t.Fatal("pending candidate earned credit", credits, err)
	}
}

func TestRestrictedAPIRoleCanVerifyAccountingWithoutOperatorWrites(t *testing.T) {
	ctx := context.Background()
	created := false
	s := fixture(t, func(db *store.DB) {
		var exists bool
		if err := db.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_api')`).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if !exists {
			if _, err := db.Pool.Exec(ctx, `CREATE ROLE aggro_api NOSUPERUSER NOCREATEDB NOCREATEROLE`); err != nil {
				t.Fatal(err)
			}
			created = true
		}
	})
	if created {
		t.Cleanup(func() {
			if _, err := s.DB.Pool.Exec(ctx, `DROP OWNED BY aggro_api`); err != nil {
				t.Error(err)
				return
			}
			if _, err := s.DB.Pool.Exec(ctx, `DROP ROLE aggro_api`); err != nil {
				t.Error(err)
			}
		})
	}
	activate(t, s)
	if _, err := s.DB.Pool.Exec(ctx, `INSERT INTO chain_history_cursor(chain,height,slot,block_hash,watch_hash,covered_slot,updated_at) VALUES('cardano',1,100,$1,'watch',100,0)`, strings.Repeat("a", 64)); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SET LOCAL ROLE aggro_api`); err != nil {
			return err
		}
		var slot int64
		var hash, watch string
		if err := tx.QueryRow(ctx, `SELECT slot,block_hash,watch_hash FROM chain_history_cursor WHERE chain='cardano'`).Scan(&slot, &hash, &watch); err != nil {
			return err
		}
		if slot != 100 || hash != strings.Repeat("a", 64) || watch != "watch" {
			t.Fatal("restricted role read the wrong history point")
		}
		if _, err := loadProgram(ctx, tx, "mainnet", false); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `SELECT suspend_loyalty_program('mainnet')`); err != nil {
			return err
		}
		var count int64
		return tx.QueryRow(ctx, `SELECT count(*) FROM loyalty_credits`).Scan(&count)
	}); err != nil {
		t.Fatal("API accounting permissions", err)
	}
	for _, statement := range []string{
		`UPDATE loyalty_programs SET health='healthy'`,
		`INSERT INTO loyalty_challenges(id,network,payment_address,signing_address,actor,message,expires_at) VALUES('forged','mainnet','x','x','x','x',now())`,
		`UPDATE loyalty_sessions SET actor='forged'`,
		`DELETE FROM loyalty_quotes`,
		`UPDATE loyalty_candidates SET identity_verified=true`,
		`DELETE FROM loyalty_payment_receipts`,
		`DELETE FROM fee_authorizations`,
		`UPDATE chain_history_cursor SET slot=101`,
		`UPDATE loyalty_programs SET activation_slot=99`,
		`INSERT INTO loyalty_programs(id,network,activation_slot,activation_hash) VALUES('forged','mainnet',1,repeat('b',64))`,
		`DELETE FROM loyalty_credits`,
	} {
		err := s.DB.WithTx(ctx, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `SET LOCAL ROLE aggro_api`); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, statement)
			return err
		})
		var denied *pgconn.PgError
		if !errors.As(err, &denied) || denied.Code != "42501" {
			t.Fatalf("operator write was not denied: %s: %v", statement, err)
		}
	}
}

func TestPointerWalletBasePricingNeverEnrollsOrEarnsCredit(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	activate(t, s)
	raw := append([]byte{byte(common.AddressTypeKeyPointer<<4) | 1}, make([]byte, 28)...)
	raw = append(raw, 1, 0, 0)
	a, err := common.NewAddressFromBytes(raw)
	if err != nil {
		t.Fatal(err)
	}
	w := Wallet{ChangeAddress: a.String()}
	if _, err := cardano.Address(w.ChangeAddress, "mainnet", true); err != nil {
		t.Fatal("fixture is not a valid payment-key wallet", err)
	}
	if _, err := s.Challenge(ctx, "mainnet", w); !errors.Is(err, ErrInvalid) {
		t.Fatal("pointer ownership acquired an unsupported payment fallback", err)
	}
	fingerprint, _ := Fingerprint(map[string]any{"action": "list"})
	q, err := s.Quote(ctx, "mainnet", "r", w, "", "list", fingerprint, 1, 101)
	if err != nil || q.IdentityVerified || q.ServiceLovelace != "5000000" {
		t.Fatal("pointer wallet base quote", q, err)
	}
	if _, err := s.Quote(ctx, "preview", "r", w, "", "list", fingerprint, 1, 101); !errors.Is(err, ErrInvalid) {
		t.Fatal("wrong-network pointer wallet accepted", err)
	}
	hash := strings.Repeat("b", 64)
	v, err := s.ValidateQuote(ctx, q.ID, "mainnet", "r", w.ChangeAddress, fingerprint, 1, hash, 200)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RecordCandidate(ctx, v, hash); err != nil {
		t.Fatal(err)
	}
	if err := s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		return ObserveStable(ctx, tx, "mainnet", 150, strings.Repeat("c", 64), []string{hash}, nil)
	}); err != nil {
		t.Fatal(err)
	}
	var credits int
	var actor, status string
	if err := s.DB.Pool.QueryRow(ctx, `SELECT actor,status,(SELECT count(*) FROM loyalty_credits) FROM loyalty_candidates WHERE body_hash=$1`, hash).Scan(&actor, &status, &credits); err != nil || actor != "" || status != "confirmed" || credits != 0 {
		t.Fatalf("unsupported identity gained credit: actor=%q status=%q credits=%d error=%v", actor, status, credits, err)
	}
}

func TestExpiredOrphanCandidateCanEarnOnceAfterCanonicalReplay(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	activate(t, s)
	w, key := wallet(t, true)
	session := verifyWallet(t, s, w, key)
	fingerprint, _ := Fingerprint(map[string]any{"action": "list"})
	q, err := s.Quote(ctx, "mainnet", "r", w, session, "list", fingerprint, 1, 101)
	if err != nil {
		t.Fatal(err)
	}
	hash := strings.Repeat("b", 64)
	v, err := s.ValidateQuote(ctx, q.ID, "mainnet", "r", w.ChangeAddress, fingerprint, 1, hash, 200)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RecordCandidate(ctx, v, hash); err != nil {
		t.Fatal(err)
	}
	observe := func(slot int64, block string, successful []string) {
		t.Helper()
		if err := s.DB.WithTx(ctx, func(tx pgx.Tx) error {
			return ObserveStable(ctx, tx, "mainnet", slot, block, successful, nil)
		}); err != nil {
			t.Fatal(err)
		}
	}
	observe(450, strings.Repeat("c", 64), nil)
	var status string
	var dispositionSlot int64
	if err := s.DB.Pool.QueryRow(ctx, `SELECT status,stable_slot FROM loyalty_candidates WHERE body_hash=$1`, hash).Scan(&status, &dispositionSlot); err != nil || status != "failed" || dispositionSlot != 450 {
		t.Fatalf("expiry disposition: status=%q slot=%d error=%v", status, dispositionSlot, err)
	}
	if err := s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if err := Rollback(ctx, tx, "mainnet", 100, strings.Repeat("a", 64)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE loyalty_programs SET health='healthy',stable_updated_at=clock_timestamp() WHERE id='launch1'`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	observe(150, strings.Repeat("d", 64), []string{hash})
	observe(150, strings.Repeat("d", 64), []string{hash})
	summary, err := s.Summary(ctx, "mainnet", w, session)
	if err != nil || summary.ConfirmedCount != 1 || summary.PendingCount != 0 {
		t.Fatal("canonical success did not earn exactly once after orphan expiry", summary, err)
	}
}
