package loyalty

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/jackc/pgx/v5"
)

type holderLedgerFixture struct {
	outputs []cardano.UTxO
	calls   int
	err     error
}

func (f *holderLedgerFixture) HolderSnapshot(_ context.Context, refs []cardano.Ref, history ...provider.Point) ([]cardano.UTxO, provider.Point, error) {
	f.calls++
	if len(history) != 1 {
		return nil, provider.Point{}, ErrInvalid
	}
	return f.outputs, provider.Point{Slot: config.BadFoxCutoff + 100, Hash: strings.Repeat("a", 64)}, f.err
}
func TestHolderFeeBoundaryMatrix(t *testing.T) {
	for _, count := range []int64{-1, 0, 99, 100, 199, 200, 299, 300, 301, 999999} {
		for _, assets := range []int{1, 2, 10} {
			for cats := 0; cats <= 2; cats++ {
				tier, base := Fee(count, assets)
				actualTier, final, discount := HolderFee(count, assets, cats)
				factor := int64(1)
				if assets > 1 {
					factor = 5
				}
				want := int64(cats) * 1000000 * factor
				if want > base {
					want = base
				}
				if actualTier != tier || discount != want || final != base-want || final < 0 {
					t.Fatalf("count=%d assets=%d cats=%d => %d %d %d", count, assets, cats, actualTier, final, discount)
				}
			}
		}
	}
}
func TestPinnedFoxPolicyAndDuplicateConfiguration(t *testing.T) {
	b := config.HolderBenefits("mainnet")
	if err := b.Validate(); err != nil {
		t.Fatal(err)
	}
	if len(b.Categories) != 1 || b.Categories[0].PolicyID != config.BadFoxPolicy || b.Categories[0].MintCutoffSlot != 144121491 {
		t.Fatal(b)
	}
	if len(config.HolderBenefits("preview").Categories) != 0 {
		t.Fatal("mainnet benefit leaked")
	}
	b.Categories = append(b.Categories, b.Categories[0])
	if b.Validate() == nil {
		t.Fatal("duplicate policy/category accepted")
	}
	b = config.HolderBenefits("mainnet")
	b.Categories[0].NativeScript += "00"
	if b.Validate() == nil {
		t.Fatal("incorrect policy preimage accepted")
	}
}
func seedHolder(t *testing.T, s Service, w Wallet) (Wallet, *holderLedgerFixture) {
	t.Helper()
	ctx := context.Background()
	unit := config.BadFoxPolicy + hex.EncodeToString([]byte("Fox1"))
	ref := cardano.Ref{TxHash: strings.Repeat("c", 64), Index: 0}
	w.HolderHints = []HolderHint{{ref, unit}}
	_, err := s.DB.Pool.Exec(ctx, `INSERT INTO chain_history_cursor(chain,height,slot,block_hash,watch_hash,covered_slot,updated_at) VALUES('cardano',1,$1,$2,'watch',$1,1);`, config.BadFoxCutoff+100, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.DB.Pool.Exec(ctx, `INSERT INTO chain_history_assets(unit,policy_id,quantity,first_slot,updated_slot) VALUES($1,$2,1,100,$3)`, unit, config.BadFoxPolicy, config.BadFoxCutoff)
	if err != nil {
		t.Fatal(err)
	}
	return w, &holderLedgerFixture{outputs: []cardano.UTxO{{Ref: ref, Address: w.ChangeAddress, Lovelace: "2000000", Assets: []cardano.Asset{{Unit: unit, Quantity: "1"}}}}}
}
func controlWallet(t *testing.T, s Service, w Wallet, session string) {
	t.Helper()
	ctx := context.Background()
	c, err := s.PaymentChallenge(ctx, "mainnet", w, session, w.ChangeAddress)
	if err != nil {
		t.Fatal(err)
	}
	sig, pub := proof(t, c.Message, c.Address, key(1))
	if _, err = s.VerifyPayment(ctx, "mainnet", c.ChallengeID, sig, pub); err != nil {
		t.Fatal(err)
	}
}
func TestPaymentProofSingleUseReplayAndForgery(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	w, k := wallet(t, true)
	session := verifyWallet(t, s, w, k)
	c, err := s.PaymentChallenge(ctx, "mainnet", w, session, w.ChangeAddress)
	if err != nil {
		t.Fatal(err)
	}
	sig, pub := proof(t, c.Message, c.Address, key(2))
	if _, err = s.VerifyPayment(ctx, "mainnet", c.ChallengeID, sig, pub); !errors.Is(err, ErrInvalid) {
		t.Fatal("stake-only proof controlled payment key", err)
	}
	sig, pub = proof(t, c.Message, c.Address, key(1))
	if _, err = s.VerifyPayment(ctx, "preview", c.ChallengeID, sig, pub); !errors.Is(err, ErrInvalid) {
		t.Fatal("network replay", err)
	}
	var count atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.VerifyPayment(ctx, "mainnet", c.ChallengeID, sig, pub); err == nil {
				count.Add(1)
			}
		}()
	}
	wg.Wait()
	if count.Load() != 1 {
		t.Fatalf("proof consumed %d times", count.Load())
	}
	otherSession := verifyWallet(t, s, w, k)
	if _, ok, err := s.control(ctx, s.DB.Pool, "mainnet", digest(otherSession), w.ChangeAddress, w.ChangeAddress); err != nil || ok {
		t.Fatal("receipt crossed sessions", err)
	}
}
func TestHolderOwnershipClassificationQuoteAndRevocation(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	w, k := wallet(t, true)
	session := verifyWallet(t, s, w, k)
	activate(t, s)
	w, ledger := seedHolder(t, s, w)
	s.Ledger = ledger
	s.FeeAuthorizationKeyHash = strings.Repeat("d", 56)
	actor, _, _ := s.actor(ctx, "mainnet", w, session)
	h, err := s.evaluateHolders(ctx, "mainnet", w, session, actor, true)
	if err != nil || h.HolderEligibility != "proof-required" || len(h.HolderCategories) != 0 {
		t.Fatal("stake proof acquired payment control", h, err)
	}
	controlWallet(t, s, w, session)
	h, err = s.evaluateHolders(ctx, "mainnet", w, session, actor, true)
	if err != nil || h.HolderEligibility != "eligible" || len(h.HolderCategories) != 1 {
		t.Fatal(h, err)
	}
	fp, _ := Fingerprint(map[string]any{"action": "list"})
	quote, err := s.Quote(ctx, "mainnet", "r1", w, session, "list", fp, 1, 101)
	if err != nil || quote.ServiceLovelace != "4000000" || quote.BaseServiceLovelace != "5000000" {
		t.Fatal(quote, err)
	}
	validated, err := s.ValidateQuote(ctx, quote.ID, "mainnet", "r1", w.ChangeAddress, fp, 1, "", 200)
	if err != nil || !validated.ActiveChangeControl || len(validated.HolderEvidence) != 1 {
		t.Fatal(validated, err)
	}
	ledger.outputs = nil
	if _, err = s.ValidateQuote(ctx, quote.ID, "mainnet", "r1", w.ChangeAddress, fp, 1, "", 200); !errors.Is(err, ErrInvalid) {
		t.Fatal("moved NFT retained discount", err)
	}
	ledger.outputs = []cardano.UTxO{{Ref: w.HolderHints[0].OutRef, Address: w.ChangeAddress, Lovelace: "2000000", Assets: []cardano.Asset{{Unit: w.HolderHints[0].Unit, Quantity: "1"}}}}
	for _, quantity := range []int{0, 2, 100} {
		if _, err = s.DB.Pool.Exec(ctx, `UPDATE chain_history_assets SET quantity=$1`, quantity); err != nil {
			t.Fatal(err)
		}
		h, err = s.evaluateHolders(ctx, "mainnet", w, session, actor, true)
		if err != nil || len(h.HolderCategories) != 0 {
			t.Fatal("fungible/burn eligible", h, err)
		}
	}
	if _, err = s.DB.Pool.Exec(ctx, `UPDATE chain_history_assets SET quantity=1; UPDATE chain_history_cursor SET covered_slot=100`); err != nil {
		t.Fatal(err)
	}
	h, err = s.evaluateHolders(ctx, "mainnet", w, session, actor, true)
	if err != nil || h.HolderEligibility != "unavailable" {
		t.Fatal("incomplete history eligible", h, err)
	}
	if _, err = s.Quote(ctx, "mainnet", "r1", w, session, "list", fp, 1, 101); !errors.Is(err, ErrUnavailable) {
		t.Fatal("unavailable silently priced", err)
	}
	w.HolderOptOut = true
	quote, err = s.Quote(ctx, "mainnet", "r1", w, session, "list", fp, 1, 101)
	if err != nil || quote.ServiceLovelace != "5000000" {
		t.Fatal("explicit optout failed", quote, err)
	}
}

func TestTwoSyntheticCategoriesCanQuoteZeroAndEarnStableCredit(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	w, k := wallet(t, true)
	session := verifyWallet(t, s, w, k)
	activate(t, s)
	w, ledger := seedHolder(t, s, w)
	s.Ledger = ledger
	s.FeeAuthorizationKeyHash = strings.Repeat("d", 56)
	s.Benefits = config.HolderBenefits("mainnet")
	script, _ := cardano.Encode([]any{uint64(5), uint64(config.BadFoxCutoff)})
	policy := cardano.KeyHash(append([]byte{0}, script...))
	s.Benefits.Categories = append(s.Benefits.Categories, config.BenefitCategory{ID: "synthetic-test-only", PolicyID: policy, Title: "Synthetic", NativeScript: hex.EncodeToString(script), MintCutoffSlot: config.BadFoxCutoff, SingleDiscountLovelace: "1000000", BatchDiscountLovelace: "5000000"})
	s.Benefits.Version = s.Benefits.Fingerprint()
	unit := policy + "01"
	if _, err := s.DB.Pool.Exec(ctx, `INSERT INTO chain_history_assets(unit,policy_id,quantity,first_slot,updated_slot) VALUES($1,$2,1,100,100)`, unit, policy); err != nil {
		t.Fatal(err)
	}
	w.HolderHints = append(w.HolderHints, HolderHint{w.HolderHints[0].OutRef, unit})
	ledger.outputs[0].Assets = append(ledger.outputs[0].Assets, cardano.Asset{Unit: unit, Quantity: "1"})
	controlWallet(t, s, w, session)
	actor, _, _ := s.actor(ctx, "mainnet", w, session)
	if _, err := s.DB.Pool.Exec(ctx, `INSERT INTO loyalty_quotes(id,program_id,network,release_id,payment_address,actor,identity_verified,action,asset_count,operation_fingerprint,confirmed_count,tier,service_lovelace,expires_at,expires_at_slot,body_hash) SELECT repeat(md5('history'||i),2),'launch1','mainnet','r1',$1,$2,true,'list',1,repeat('f',64),0,0,5000000,clock_timestamp()+interval '1 hour',500,repeat(md5('history'||i),2) FROM generate_series(1,300)i`, w.ChangeAddress, actor); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Pool.Exec(ctx, `INSERT INTO loyalty_candidates(network,body_hash,program_id,quote_id,actor,identity_verified,action,expires_at_slot,status,stable_slot,stable_hash) SELECT network,body_hash,program_id,id,actor,true,action,500,'confirmed',100,repeat('a',64) FROM loyalty_quotes; INSERT INTO loyalty_credits(program_id,network,body_hash,actor,slot,block_hash) SELECT program_id,network,body_hash,actor,100,repeat('a',64) FROM loyalty_candidates`); err != nil {
		t.Fatal(err)
	}
	fp, _ := Fingerprint(map[string]any{"action": "list"})
	quote, err := s.Quote(ctx, "mainnet", "r1", w, session, "list", fp, 1, 101)
	if err != nil || quote.ServiceLovelace != "0" || quote.HolderDiscountLovelace != "2000000" || len(quote.HolderCategories) != 2 {
		t.Fatal("zero quote", quote, err)
	}
	body := strings.Repeat("b", 64)
	validated, err := s.ValidateQuote(ctx, quote.ID, "mainnet", "r1", w.ChangeAddress, fp, 1, body, 200)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.RecordCandidate(ctx, validated, body); err != nil {
		t.Fatal(err)
	}
	if err = s.DB.WithTx(ctx, func(tx pgx.Tx) error {
		return ObserveStable(ctx, tx, "mainnet", 150, strings.Repeat("c", 64), []string{body}, nil)
	}); err != nil {
		t.Fatal(err)
	}
	summary, err := s.Summary(ctx, "mainnet", w, session)
	if err != nil || summary.ConfirmedCount != 301 || summary.CurrentFeeLovelace != "0" || summary.CurrentBatchFeeLovelace != "0" {
		t.Fatal("zero candidate not credited", summary, err)
	}
	if err = s.DB.WithTx(ctx, func(tx pgx.Tx) error { return Rollback(ctx, tx, "mainnet", 100, strings.Repeat("a", 64)) }); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = s.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM loyalty_credits`).Scan(&count); err != nil || count != 300 {
		t.Fatal("zero rollback", count, err)
	}
}

func TestOutgoingHintExclusionPreservesInputAndBackup(t *testing.T) {
	w := Wallet{HolderHints: []HolderHint{{Unit: "a"}, {Unit: "b"}}}
	filtered := ExcludeOutgoingHolderUnits(w, []string{"a"})
	if len(filtered.HolderHints) != 1 || filtered.HolderHints[0].Unit != "b" || len(w.HolderHints) != 2 {
		t.Fatal(filtered, w)
	}
}

func TestListingPresentationDistinguishesExhaustionFromEmpty(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	w, _ := wallet(t, true)
	w, _ = seedHolder(t, s, w)
	active, err := cardano.Address(w.ChangeAddress, "mainnet", true)
	if err != nil {
		t.Fatal(err)
	}
	variant, err := cardano.FromKeys(active.PaymentKeyHash().String(), strings.Repeat("dd", 28), "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	unit := w.HolderHints[0].Unit
	_, err = s.DB.Pool.Exec(ctx, `INSERT INTO listings(chain,id,collection_policy_id,unit,seller,seller_stake,price_num,body) SELECT 'cardano','self-'||n,$1,$2,$3,NULL,n,jsonb_build_object('id','self-'||n,'seller',$3::text,'venue','aggro','asset',jsonb_build_object('quantity','1')) FROM generate_series(1,100) n`, config.BadFoxPolicy, unit, variant)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.presentBenefits(ctx, "mainnet", w, emptyPricing(config.HolderBenefits("mainnet"), "not-held"))
	if err != nil || len(got) != 1 || got[0].ListingAvailability != "unavailable" || got[0].Listing != nil {
		t.Fatalf("exhaustion incorrectly means soldout %+v %v", got, err)
	}
	if _, err = s.DB.Pool.Exec(ctx, `DELETE FROM listings`); err != nil {
		t.Fatal(err)
	}
	got, err = s.presentBenefits(ctx, "mainnet", w, HolderPricing{})
	if err != nil || got[0].ListingAvailability != "none" {
		t.Fatalf("empty presentation %+v %v", got, err)
	}
	foreign, _ := cardano.FromKeys(strings.Repeat("ab", 28), "", "mainnet")
	_, err = s.DB.Pool.Exec(ctx, `INSERT INTO listings(chain,id,collection_policy_id,unit,seller,seller_stake,price_num,body) VALUES('cardano','foreign',$1,$2,$3,NULL,1,jsonb_build_object('id','foreign','seller',$3::text,'venue','aggro','asset',jsonb_build_object('quantity','1')))`, config.BadFoxPolicy, unit, foreign)
	if err != nil {
		t.Fatal(err)
	}
	got, err = s.presentBenefits(ctx, "mainnet", w, HolderPricing{})
	if err != nil || got[0].ListingAvailability != "available" || got[0].Listing == nil {
		t.Fatalf("enterprise seller with NULL stake excluded %+v %v", got, err)
	}
}

func TestPaymentOnlyIdentityCannotAcquireHolderPricing(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	w, k := wallet(t, false)
	session := verifyWallet(t, s, w, k)
	activate(t, s)
	w, ledger := seedHolder(t, s, w)
	s.Ledger = ledger
	s.FeeAuthorizationKeyHash = strings.Repeat("d", 56)
	controlWallet(t, s, w, session)
	actor, verified, err := s.actor(ctx, "mainnet", w, session)
	if err != nil || !verified || !strings.HasPrefix(actor, "payment:") {
		t.Fatal("payment identity not verified", actor, verified, err)
	}
	// A payment-only identity retains earned loyalty progress independently of holder eligibility.
	for _, statement := range []string{
		`INSERT INTO loyalty_quotes(id,program_id,network,release_id,payment_address,actor,identity_verified,action,asset_count,operation_fingerprint,confirmed_count,tier,service_lovelace,expires_at,expires_at_slot,body_hash) SELECT 'history-'||i,'launch1','mainnet','r1',$1,$2,true,'list',1,'history',0,0,5000000,now()+interval '1 hour',500,repeat(md5('payment-history-'||i),2) FROM generate_series(1,100)i`,
		`INSERT INTO loyalty_candidates(network,body_hash,program_id,quote_id,actor,identity_verified,action,expires_at_slot,status,stable_slot,stable_hash) SELECT network,body_hash,program_id,id,actor,true,action,500,'confirmed',100,repeat('a',64) FROM loyalty_quotes WHERE id LIKE 'history-%'`,
		`INSERT INTO loyalty_credits SELECT program_id,network,body_hash,actor,100,repeat('a',64) FROM loyalty_candidates WHERE quote_id LIKE 'history-%'`,
	} {
		var err error
		if strings.Contains(statement, "$1") {
			_, err = s.DB.Pool.Exec(ctx, statement, w.ChangeAddress, actor)
		} else {
			_, err = s.DB.Pool.Exec(ctx, statement)
		}
		if err != nil {
			t.Fatal(err)
		}
	}

	t.Run("summary", func(t *testing.T) {
		summary, err := s.Summary(ctx, "mainnet", w, session)
		if err != nil || !summary.IdentityVerified || summary.ConfirmedCount != 100 || summary.HolderEligibility != "unverified" || len(summary.HolderCategories) != 0 || len(summary.HolderEvidence) != 0 || summary.HolderDiscountLovelace != "0" || summary.HolderBatchDiscountLovelace != "0" || summary.CurrentFeeLovelace != "4000000" || summary.CurrentBatchFeeLovelace != "20000000" {
			t.Fatal("payment proof acquired holder pricing or lost loyalty progress", summary, err)
		}
	})
	fp, _ := Fingerprint(map[string]any{"action": "list"})
	for _, assets := range []int{1, 2} {
		t.Run(strconv.Itoa(assets), func(t *testing.T) {
			if _, err := s.Quote(ctx, "mainnet", "r1", w, session, "list", fp, assets, 101); !errors.Is(err, ErrUnavailable) {
				t.Fatal("selected unsupported benefit did not require explicit opt-out", err)
			}
			optedOut := w
			optedOut.HolderOptOut = true
			q, err := s.Quote(ctx, "mainnet", "r1", optedOut, session, "list", fp, assets, 101)
			_, expected := Fee(100, assets)
			if err != nil || !q.IdentityVerified || q.ConfirmedCount != 100 || q.HolderEligibility != "opted-out" || len(q.HolderCategories) != 0 || len(q.HolderEvidence) != 0 || q.HolderDiscountLovelace != "0" || q.ServiceLovelace != strconv.FormatInt(expected, 10) {
				t.Fatal("payment-only holder quote", q, err)
			}
			if _, err = s.ValidateQuote(ctx, q.ID, "mainnet", "r1", w.ChangeAddress, fp, assets, "", 200); err != nil {
				t.Fatal("undiscounted payment identity quote rejected", err)
			}
		})
	}
	if ledger.calls != 0 {
		t.Fatal("ineligible payment actor performed holder ledger work", ledger.calls)
	}
}

func TestStakeIdentityCanLinkEnterpriseHoldings(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	w, k := wallet(t, true)
	session := verifyWallet(t, s, w, k)
	activate(t, s)
	w, ledger := seedHolder(t, s, w)
	s.Ledger = ledger
	s.FeeAuthorizationKeyHash = strings.Repeat("d", 56)
	holdingKey := key(3)
	holding, err := cardano.FromKeys(cardano.KeyHash(holdingKey.Public().(ed25519.PublicKey)), "", "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	ledger.outputs[0].Address = holding
	controlWallet(t, s, w, session)
	challenge, err := s.PaymentChallenge(ctx, "mainnet", w, session, holding)
	if err != nil {
		t.Fatal(err)
	}
	sig, pub := proof(t, challenge.Message, challenge.Address, holdingKey)
	if _, err = s.VerifyPayment(ctx, "mainnet", challenge.ChallengeID, sig, pub); err != nil {
		t.Fatal(err)
	}
	summary, err := s.Summary(ctx, "mainnet", w, session)
	if err != nil || summary.HolderEligibility != "eligible" || len(summary.HolderCategories) != 1 || summary.HolderDiscountLovelace != "1000000" || summary.HolderBatchDiscountLovelace != "5000000" {
		t.Fatal("stake-linked enterprise holding did not qualify", summary, err)
	}
	fp, _ := Fingerprint(map[string]any{"action": "list"})
	for _, assets := range []int{1, 2} {
		q, err := s.Quote(ctx, "mainnet", "r1", w, session, "list", fp, assets, 101)
		_, expected, discount := HolderFee(0, assets, 1)
		if err != nil || q.ServiceLovelace != strconv.FormatInt(expected, 10) || q.HolderDiscountLovelace != strconv.FormatInt(discount, 10) || len(q.HolderEvidence) != 1 || q.HolderEvidence[0].HolderAddress != holding {
			t.Fatal("stake-linked enterprise quote", q, err)
		}
		if _, err = s.ValidateQuote(ctx, q.ID, "mainnet", "r1", w.ChangeAddress, fp, assets, strings.Repeat(strconv.Itoa(assets), 64), 200); err != nil {
			t.Fatal("stake-linked enterprise quote rejected", err)
		}
	}
}

func TestExistingPaymentOnlyHolderQuoteCannotRevalidate(t *testing.T) {
	s := fixture(t)
	ctx := context.Background()
	w, k := wallet(t, false)
	session := verifyWallet(t, s, w, k)
	activate(t, s)
	w, ledger := seedHolder(t, s, w)
	s.Ledger = ledger
	s.FeeAuthorizationKeyHash = strings.Repeat("d", 56)
	controlWallet(t, s, w, session)
	fp, _ := Fingerprint(map[string]any{"action": "list"})
	w.HolderOptOut = true
	q, err := s.Quote(ctx, "mainnet", "r1", w, session, "list", fp, 1, 101)
	if err != nil {
		t.Fatal(err)
	}
	// Preserve a snapshot equivalent to one issued by the vulnerable evaluator,
	// including genuine payment receipts and eligible, currently owned NFT evidence.
	q.HolderPricing = HolderPricing{HolderDiscountLovelace: "1000000", HolderCategories: []string{"bad-fox-3d"}, HolderEvidence: []HolderEvidence{{CategoryID: "bad-fox-3d", PolicyID: config.BadFoxPolicy, Unit: w.HolderHints[0].Unit, OutRef: w.HolderHints[0].OutRef, HolderPaymentKey: cardano.KeyHash(key(1).Public().(ed25519.PublicKey)), HolderAddress: w.ChangeAddress}}, BenefitsConfigVersion: s.benefitConfig("mainnet").Version, HolderEligibility: "eligible", ActiveChangeControl: true, SessionHash: digest(session)}
	q.ServiceLovelace = "4000000"
	if _, err = s.DB.Pool.Exec(ctx, `UPDATE loyalty_quotes SET service_lovelace=4000000,holder_snapshot=$2::jsonb WHERE id=$1`, q.ID, snapshotJSON(q)); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{"", strings.Repeat("b", 64)} {
		if _, err = s.ValidateQuote(ctx, q.ID, "mainnet", "r1", w.ChangeAddress, fp, 1, body, 200); !errors.Is(err, ErrInvalid) {
			t.Fatal("stored payment-only discounted quote revalidated", body, err)
		}
	}
	if ledger.calls != 0 {
		t.Fatal("ineligible stored actor performed holder ledger work", ledger.calls)
	}
	var unbound bool
	if err = s.DB.Pool.QueryRow(ctx, `SELECT body_hash IS NULL FROM loyalty_quotes WHERE id=$1`, q.ID).Scan(&unbound); err != nil || !unbound {
		t.Fatal("rejected discounted quote bound a body", unbound, err)
	}
}
