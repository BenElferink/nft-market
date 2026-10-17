package transactions

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"math/big"
	"os"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/loyalty"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/fxamacker/cbor/v2"
)

// These deterministic fixture scripts exercise Go boundaries, not script
// evaluation. Contract evaluation is covered separately by Aiken/SDK fixtures.
type boundaryFeeSigner struct {
	key     ed25519.PrivateKey
	calls   int
	before  func() error
	failure error
}

func (s *boundaryFeeSigner) KeyHash() string {
	return cardano.KeyHash(s.key.Public().(ed25519.PublicKey))
}
func (s *boundaryFeeSigner) Sign(_ context.Context, body []byte) ([]byte, []byte, error) {
	s.calls++
	if s.before != nil {
		if err := s.before(); err != nil {
			return nil, nil, err
		}
	}
	if s.failure != nil {
		return nil, nil, s.failure
	}
	return s.key.Public().(ed25519.PublicKey), ed25519.Sign(s.key, body), nil
}
func boundaryWitnesses(t *testing.T, f *fixture, keys ...ed25519.PrivateKey) {
	t.Helper()
	tx, err := cardano.ParseTransaction(f.request.CBOR)
	if err != nil {
		t.Fatal(err)
	}
	f.request.BodyHash = tx.Hash
	rows := []any{}
	for _, k := range keys {
		rows = append(rows, []any{k.Public().(ed25519.PublicKey), ed25519.Sign(k, decodeHex(t, tx.Hash))})
	}
	f.request.Witnesses = hex.EncodeToString(enc(t, map[uint64]any{0: cbor.Tag{Number: 258, Content: rows}}))
}
func boundaryAuthorizedFixture(t *testing.T) (*fixture, *boundaryFeeSigner) {
	t.Helper()
	if os.Getenv("TEST_DATABASE_URL") == "" {
		t.Skip("TEST_DATABASE_URL absent; real PostgreSQL authorization not run")
	}
	f := newFixture(t)
	return boundaryInstallAuthorization(t, f)
}
func boundaryInstallAuthorization(t *testing.T, f *fixture) (*fixture, *boundaryFeeSigner) {
	t.Helper()
	if os.Getenv("TEST_DATABASE_URL") == "" {
		t.Skip("TEST_DATABASE_URL absent; PostgreSQL authorization not run")
	}
	f.provider.tip = 3000
	f.body[3] = uint64(3300)
	f.body[8] = uint64(3000)
	signer := &boundaryFeeSigner{key: ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x79}, 32))}
	f.service.Release.ServiceFeeVersion = "holder-v1"
	f.service.Release.FeeAuthorizationKeyHash = signer.KeyHash()
	f.service.Signer = signer
	ls := quotedBrowserDatabase(t, 3000)
	ls.FeeAuthorizationKeyHash = signer.KeyHash()
	f.service.Loyalty = &ls
	fp, count, err := feeOperation(f.request, nil)
	if err != nil {
		t.Fatal(err)
	}
	quote, err := ls.Quote(context.Background(), "mainnet", f.service.Release.ID, loyalty.Wallet{ChangeAddress: f.wallet}, "", f.request.Intent.Build.Action, fp, count, 3000)
	if err != nil {
		t.Fatal(err)
	}
	f.request.FeeQuoteID = quote.ID
	f.body[14] = cbor.Tag{Number: 258, Content: [][]byte{decodeHex(t, cardano.KeyHash(f.key.Public().(ed25519.PublicKey))), decodeHex(t, signer.KeyHash())}}
	f.refresh(t)
	boundaryWitnesses(t, f, f.key)
	return f, signer
}

func boundaryHolderCheck(t *testing.T, reference bool) (*check, loyalty.ValidatedQuote, *fixture) {
	t.Helper()
	f := newFixture(t)
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x39}, 32))
	hash := cardano.KeyHash(key.Public().(ed25519.PublicKey))
	address, err := cardano.FromKeys(hash, "", "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	unit := strings.Repeat("a7", 28) + "42"
	u := cardano.UTxO{Ref: cardano.Ref{TxHash: strings.Repeat("39", 32)}, Address: address, Lovelace: "2000000", Assets: []cardano.Asset{{Unit: unit, Quantity: "1"}}}
	f.body[14] = cbor.Tag{Number: 258, Content: [][]byte{decodeHex(t, cardano.KeyHash(f.key.Public().(ed25519.PublicKey))), decodeHex(t, hash)}}
	if !reference {
		f.outputs[2] = output(t, f.wallet, 12800000, unit, 1, nil)
	}
	if reference {
		f.body[18] = cbor.Tag{Number: 258, Content: []any{txInput(t, u.Ref)}}
	} else {
		f.body[0] = cbor.Tag{Number: 258, Content: []any{txInput(t, f.provider.rows[0].Ref), txInput(t, u.Ref)}}
	}
	f.refresh(t)
	tx, err := cardano.ParseTransaction(f.request.CBOR)
	if err != nil {
		t.Fatal(err)
	}
	c := &check{s: f.service, r: f.request, tx: tx, inputs: map[string]cardano.UTxO{}, reference: map[string]cardano.UTxO{}, usedReferences: map[string]bool{}, walletKeys: map[string]bool{}, required: map[string]bool{}, usedOutputs: map[int]bool{}, summary: newAmounts()}
	if reference {
		c.reference[u.Ref.String()] = u
	} else {
		c.inputs[u.Ref.String()] = u
	}
	q := loyalty.ValidatedQuote{HolderEvidence: []loyalty.HolderEvidence{{CategoryID: "synthetic", PolicyID: unit[:56], Unit: unit, OutRef: u.Ref, HolderAddress: address, HolderPaymentKey: hash}}, ActiveChangeControl: true, ActiveChangePaymentKey: cardano.KeyHash(f.key.Public().(ed25519.PublicKey))}
	return c, q, f
}
func boundaryReparse(t *testing.T, c *check, f *fixture) {
	t.Helper()
	f.refresh(t)
	tx, err := cardano.ParseTransaction(f.request.CBOR)
	if err != nil {
		t.Fatal(err)
	}
	c.tx = tx
	c.r = f.request
}

func TestHolderBoundaryReferencesAndOrdinarySpendReturn(t *testing.T) {
	for _, reference := range []bool{true, false} {
		t.Run(fmt.Sprint("reference=", reference), func(t *testing.T) {
			c, q, _ := boundaryHolderCheck(t, reference)
			if err := c.bindHolderInputs(q); err != nil {
				t.Fatal(err)
			}
			if err := c.checkHolderRetention(q); err != nil {
				t.Fatal(err)
			}
			if !c.required[q.HolderEvidence[0].HolderPaymentKey] {
				t.Fatal("holder key omitted from required wallet witnesses")
			}
			if reference && !c.usedReferences[q.HolderEvidence[0].OutRef.String()] {
				t.Fatal("verified reference not claimed")
			}
		})
	}
}
func TestHolderBoundaryRejectsUntrustedEvidenceAndUnsafeReturns(t *testing.T) {
	cases := []string{"script-holder", "datum-holder", "reference-script-holder", "wrong-quantity", "collateral", "mint", "burn", "missing-holder-required-signer", "no-active-control", "wrong-active-key", "last-fox-outgoing", "return-to-other-wallet", "datum-return", "reference-script-return", "settlement-reuse", "duplicate-return", "duplicate-category"}
	for _, name := range cases {
		t.Run(name, func(t *testing.T) {
			c, q, f := boundaryHolderCheck(t, false)
			e := q.HolderEvidence[0]
			u := c.inputs[e.OutRef.String()]
			bindFailure := true
			switch name {
			case "script-holder":
				u.Address = f.service.Release.Scripts["ask"].Address
			case "datum-holder":
				u.Datum = "d87980"
			case "reference-script-holder":
				u.ReferenceScript = &cardano.Script{CBOR: "4100", Language: "PlutusV3"}
			case "wrong-quantity":
				u.Assets[0].Quantity = "2"
			case "collateral":
				f.body[13] = cbor.Tag{Number: 258, Content: []any{txInput(t, e.OutRef)}}
				boundaryReparse(t, c, f)
			case "mint", "burn":
				quantity := int64(1)
				if name == "burn" {
					quantity = -1
				}
				f.body[9] = map[cbor.ByteString]any{cbor.ByteString(string(decodeHex(t, e.PolicyID))): map[cbor.ByteString]any{cbor.ByteString(string(decodeHex(t, e.Unit[56:]))): quantity}}
				boundaryReparse(t, c, f)
			case "missing-holder-required-signer":
				f.body[14] = cbor.Tag{Number: 258, Content: [][]byte{decodeHex(t, q.ActiveChangePaymentKey)}}
				boundaryReparse(t, c, f)
			case "no-active-control":
				q.ActiveChangeControl = false
			case "duplicate-category":
				q.HolderEvidence = append(q.HolderEvidence, e)
			default:
				bindFailure = false
				switch name {
				case "wrong-active-key":
					q.ActiveChangePaymentKey = strings.Repeat("5a", 28)
				case "last-fox-outgoing":
					f.outputs[2] = output(t, f.wallet, 12800000, "", 0, nil)
				case "return-to-other-wallet":
					f.outputs[2] = output(t, e.HolderAddress, 12800000, e.Unit, 1, nil)
				case "datum-return":
					f.outputs[2] = output(t, f.wallet, 12800000, e.Unit, 1, constr(0))
				case "reference-script-return":
					f.outputs[2].(map[uint64]any)[3] = cbor.Tag{Number: 24, Content: enc(t, []any{uint64(2), []byte{0x41, 0}})}
				case "settlement-reuse":
					c.usedOutputs[2] = true
				case "duplicate-return":
					f.outputs = append(f.outputs, output(t, f.wallet, 2000000, e.Unit, 1, nil))
				}
				boundaryReparse(t, c, f)
			}
			c.inputs[e.OutRef.String()] = u
			err := c.bindHolderInputs(q)
			if bindFailure {
				if err == nil {
					t.Fatal("unsafe holder binding accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if err = c.checkHolderRetention(q); err == nil {
				t.Fatal("unsafe holder return accepted")
			}
		})
	}
}

func TestHolderBoundaryServiceOutputCardinality(t *testing.T) {
	for _, fee := range []int64{0, 1000000, 5000000} {
		for _, count := range []int{0, 1, 2} {
			t.Run(fmt.Sprintf("fee=%d/count=%d", fee, count), func(t *testing.T) {
				f := newFixture(t)
				f.outputs = []any{output(t, f.wallet, 2000000, "", 0, nil)}
				for i := 0; i < count; i++ {
					f.outputs = append(f.outputs, output(t, f.service.Release.ServiceAddress, uint64(fee), "", 0, constr(2)))
				}
				f.refresh(t)
				tx, err := cardano.ParseTransaction(f.request.CBOR)
				if err != nil {
					t.Fatal(err)
				}
				c := &check{s: f.service, tx: tx, serviceAmount: big.NewInt(fee), summary: newAmounts(), usedOutputs: map[int]bool{}}
				err = c.transactionService(big.NewInt(5000000))
				valid := (fee == 0 && count == 0) || (fee > 0 && count == 1)
				if (err == nil) != valid {
					t.Fatalf("service count validation=%v wantvalid=%v", err, valid)
				}
			})
		}
	}
}

func TestHolderBoundaryFinalFeeIncludesReservedWitnessAndExecution(t *testing.T) {
	f := newFixture(t)
	auth := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x79}, 32))
	hash := cardano.KeyHash(auth.Public().(ed25519.PublicKey))
	f.body[14] = cbor.Tag{Number: 258, Content: [][]byte{decodeHex(t, cardano.KeyHash(f.key.Public().(ed25519.PublicKey))), decodeHex(t, hash)}}
	f.refresh(t)
	boundaryWitnesses(t, f, f.key)
	wallet, tx, err := cardano.MergeWitnessesBeforeAuthorization(f.request.CBOR, f.request.Witnesses, hash)
	if err != nil {
		t.Fatal(err)
	}
	reserved, err := cardano.WithReservedAuthorization(wallet, hash)
	if err != nil {
		t.Fatal(err)
	}
	p := f.provider.protocol
	p.MinFeeA = 44
	p.MinFeeB = 155381
	before, err := minimumSignedFee(tx, wallet, p, 0)
	if err != nil {
		t.Fatal(err)
	}
	after, err := minimumSignedFee(tx, reserved, p, 0)
	if err != nil {
		t.Fatal(err)
	}
	if after.Cmp(before) <= 0 {
		t.Fatal("authorization witness was not priced")
	}
	want := new(big.Int).Add(big.NewInt(p.MinFeeB), big.NewInt(int64(len(reserved)/2)*p.MinFeeA))
	if after.Cmp(want) != 0 {
		t.Fatal(after, want)
	}
	withRef, err := minimumSignedFee(tx, reserved, provider.Protocol{MinFeeA: 44, MinFeeB: 155381, MaxTxSize: 16384, MinFeeRefScriptCostPerByte: 15}, 100)
	if err != nil || withRef.Cmp(after) <= 0 {
		t.Fatal("reference script bytes unpriced", withRef, err)
	}
	p.MaxTxSize = int64(len(reserved)/2 - 1)
	if _, err = minimumSignedFee(tx, reserved, p, 0); err == nil {
		t.Fatal("final witness size ignored")
	}
	p.MaxTxSize = 16384
	p.PriceMem = math.NaN()
	if _, err = minimumSignedFee(tx, reserved, p, 0); err == nil {
		t.Fatal("nonfinite execution price accepted")
	}
}

func TestHolderAuthorizationPersistsCandidateBeforeSignerAndFinalBytesBeforeProvider(t *testing.T) {
	f, signer := boundaryAuthorizedFixture(t)
	ctx := context.Background()
	signer.before = func() error {
		var candidates, claims int
		if err := f.service.Loyalty.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM loyalty_candidates WHERE body_hash=$1 AND quote_id=$2),(SELECT count(*) FROM fee_authorizations WHERE body_hash=$1 AND quote_id=$2 AND state='pending' AND lease_token IS NOT NULL AND wallet_cbor<>'')`, f.request.BodyHash, f.request.FeeQuoteID).Scan(&candidates, &claims); err != nil {
			return err
		}
		if candidates != 1 || claims != 1 {
			return fmt.Errorf("signer reached before durable candidate/claim: %d/%d", candidates, claims)
		}
		return nil
	}
	checked := &candidateCheckedProvider{privateProvider: f.provider}
	checked.beforeSubmit = func() error {
		var wire, witness, state string
		if err := f.service.Loyalty.DB.Pool.QueryRow(ctx, `SELECT state,signed_cbor,authorization_witness FROM fee_authorizations WHERE body_hash=$1`, f.request.BodyHash).Scan(&state, &wire, &witness); err != nil {
			return err
		}
		if (state != "authorized" && state != "submitted") || wire == "" || witness == "" {
			return errors.New("provider dispatch preceded durable authorization")
		}
		tx, err := cardano.ParseTransaction(wire)
		if err != nil || tx.Hash != f.request.BodyHash || len(tx.Ledger.Witnesses().Vkey()) != 2 {
			return errors.New("durable artifact missing body or wallet/authorization signature")
		}
		return nil
	}
	f.service.Provider = checked
	hash, err := f.service.Submit(ctx, f.request)
	if err != nil || hash != f.request.BodyHash || signer.calls != 1 || f.provider.submissions != 1 {
		t.Fatal(hash, err, signer.calls, f.provider.submissions)
	}
	original := f.provider.submitted
	hash, err = f.service.Submit(ctx, f.request)
	if err != nil || hash != f.request.BodyHash || signer.calls != 1 || f.provider.submitted != original {
		t.Fatal("identical retry mutated or resigned body", hash, err, signer.calls)
	}
}

func TestHolderAuthorizationRequiresAllWalletWitnessesBeforeSigner(t *testing.T) {
	for _, name := range []string{"missing-payer", "bad-wallet-signature", "missing-auth-body", "wrong-quote"} {
		t.Run(name, func(t *testing.T) {
			f, signer := boundaryAuthorizedFixture(t)
			switch name {
			case "missing-payer":
				other := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x40}, 32))
				boundaryWitnesses(t, f, other)
			case "bad-wallet-signature":
				raw := decodeHex(t, f.request.Witnesses)
				raw[len(raw)-1] ^= 1
				f.request.Witnesses = hex.EncodeToString(raw)
			case "missing-auth-body":
				f.body[14] = cbor.Tag{Number: 258, Content: [][]byte{decodeHex(t, cardano.KeyHash(f.key.Public().(ed25519.PublicKey)))}}
				f.refresh(t)
				boundaryWitnesses(t, f, f.key)
			case "wrong-quote":
				f.request.FeeQuoteID = strings.Repeat("0", 64)
			}
			if _, err := f.service.Submit(context.Background(), f.request); err == nil {
				t.Fatal("invalid wallet authorization accepted")
			}
			if signer.calls != 0 || f.provider.submissions != 0 {
				t.Fatal("invalid request reached signer/provider", signer.calls, f.provider.submissions)
			}
		})
	}
}

func TestHolderAuthorizationCrashLeaseAndRetry(t *testing.T) {
	f, signer := boundaryAuthorizedFixture(t)
	ctx := context.Background()
	signer.failure = errors.New("simulated KMS interruption")
	if _, err := f.service.Submit(ctx, f.request); err == nil {
		t.Fatal("signer interruption accepted")
	}
	var state string
	var leaseCleared bool
	if err := f.service.Loyalty.DB.Pool.QueryRow(ctx, `SELECT state,lease_token IS NULL AND lease_until IS NULL FROM fee_authorizations WHERE body_hash=$1`, f.request.BodyHash).Scan(&state, &leaseCleared); err != nil || state != "pending" || !leaseCleared {
		t.Fatal("failed signing lost recoverable claim", state, leaseCleared, err)
	}
	if f.provider.submissions != 0 {
		t.Fatal("failed signer dispatched")
	}
	if _, err := f.service.Loyalty.DB.Pool.Exec(ctx, `UPDATE fee_authorizations SET lease_token='busy',lease_until=clock_timestamp()+interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	signer.failure = nil
	calls := signer.calls
	if _, err := f.service.Submit(ctx, f.request); err == nil || signer.calls != calls {
		t.Fatal("active lease signed concurrently", err, signer.calls)
	}
	if _, err := f.service.Loyalty.DB.Pool.Exec(ctx, `UPDATE fee_authorizations SET lease_until=clock_timestamp()-interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	hash, err := f.service.Submit(ctx, f.request)
	if err != nil || hash != f.request.BodyHash || signer.calls != calls+1 {
		t.Fatal("expired crash lease unrecoverable", hash, err, signer.calls)
	}
}

func TestHolderAuthorizationTimeoutRetainsPendingIdentityAfterInputsConsumed(t *testing.T) {
	f, signer := boundaryAuthorizedFixture(t)
	ctx := context.Background()
	f.provider.submitError = errors.New("provider accepted but response timed out")
	_, err := f.service.Submit(ctx, f.request)
	var pending *PendingSubmissionError
	if !errors.As(err, &pending) || pending.Hash != f.request.BodyHash {
		t.Fatal("unknown submission lost identity", err)
	}
	f.provider.rows = nil
	_, err = f.service.Submit(ctx, f.request)
	if !errors.As(err, &pending) || pending.Hash != f.request.BodyHash {
		t.Fatal("identical valid recovery lost pending identity after spent inputs", err)
	}
	if signer.calls != 1 {
		t.Fatal("pending retry resigned body", signer.calls)
	}
	bad := f.request
	bad.BodyHash = strings.Repeat("1", 64)
	if _, err = f.service.Submit(ctx, bad); err == nil || errors.As(err, &pending) {
		t.Fatal("changed claimed body inherited pending identity", err)
	}
	bad = f.request
	bad.FeeQuoteID = strings.Repeat("2", 64)
	if _, err = f.service.Submit(ctx, bad); err == nil || errors.As(err, &pending) {
		t.Fatal("different quote inherited pending identity", err)
	}
	bad = f.request
	raw := decodeHex(t, bad.Witnesses)
	raw[len(raw)-1] ^= 1
	bad.Witnesses = hex.EncodeToString(raw)
	if _, err = f.service.Submit(ctx, bad); err == nil || errors.As(err, &pending) {
		t.Fatal("forged wallet signature inherited pending identity", err)
	}
}

func TestHolderBoundaryPreauthorizationAllowsOnlyMissingPinnedSigner(t *testing.T) {
	f := newFixture(t)
	keys := []ed25519.PrivateKey{f.key, ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x39}, 32)), ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x44}, 32)), ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x79}, 32))}
	required := [][]byte{}
	for _, key := range keys {
		required = append(required, decodeHex(t, cardano.KeyHash(key.Public().(ed25519.PublicKey))))
	}
	f.body[14] = cbor.Tag{Number: 258, Content: required}
	f.refresh(t)
	auth := cardano.KeyHash(keys[3].Public().(ed25519.PublicKey))
	for omitted := 0; omitted < 4; omitted++ {
		t.Run(fmt.Sprint("omitted=", omitted), func(t *testing.T) {
			signatures := []ed25519.PrivateKey{}
			for i, k := range keys {
				if i != omitted {
					signatures = append(signatures, k)
				}
			}
			boundaryWitnesses(t, f, signatures...)
			_, _, err := cardano.MergeWitnessesBeforeAuthorization(f.request.CBOR, f.request.Witnesses, auth)
			if (err == nil) != (omitted == 3) {
				t.Fatalf("only pinned auth may be absent; omitted=%d err=%v", omitted, err)
			}
		})
	}
}

func TestHolderAuthorizationCollateralSignatureMandatoryBeforePrivateSigner(t *testing.T) {
	f := newBuyFixture(t)
	other := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x44}, 32))
	address, err := cardano.FromKeys(cardano.KeyHash(other.Public().(ed25519.PublicKey)), "", "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	f.provider.rows[3].Address = address
	f.request.Wallet.Addresses = []string{address}
	f, signer := boundaryInstallAuthorization(t, f)
	_, err = f.service.Submit(context.Background(), f.request)
	if err == nil || !strings.Contains(err.Error(), "collateral signature is missing") {
		t.Fatal("missing collateral key was not rejected", err)
	}
	if signer.calls != 0 || f.provider.submissions != 0 {
		t.Fatal("missing collateral key reached signer/provider")
	}
	boundaryWitnesses(t, f, f.key, other)
	hash, err := f.service.Submit(context.Background(), f.request)
	if err != nil || hash != f.request.BodyHash || signer.calls != 1 {
		t.Fatal("complete collateral/payer signatures failed", hash, err, signer.calls)
	}
}

func TestHolderBoundaryExecutionBudgetFeeRoundsUp(t *testing.T) {
	f := newFixture(t)
	wire := hex.EncodeToString(enc(t, []any{f.body, map[uint64]any{5: []any{[]any{uint64(0), uint64(0), constr(0), []any{uint64(101), uint64(103)}}}}, true, nil}))
	tx, err := cardano.ParseTransaction(wire)
	if err != nil {
		t.Fatal(err)
	}
	fee, err := minimumSignedFee(tx, wire, provider.Protocol{MaxTxSize: 16384, PriceMem: 0.1, PriceStep: 0.01}, 0)
	if err != nil || fee.String() != "12" {
		t.Fatal("execution price 10.1+1.03 must ceil to12", fee, err)
	}
}

func TestHolderBoundaryCopiedStakeCredentialCannotMoveVerifiedSession(t *testing.T) {
	if os.Getenv("TEST_DATABASE_URL") == "" {
		t.Skip("TEST_DATABASE_URL absent")
	}
	ctx := context.Background()
	ls := quotedBrowserDatabase(t, 3000)
	payment := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x11}, 32))
	stake := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x22}, 32))
	stakeHash := cardano.KeyHash(stake.Public().(ed25519.PublicKey))
	original, err := cardano.FromKeys(cardano.KeyHash(payment.Public().(ed25519.PublicKey)), stakeHash, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	enroll := func(address string) string {
		t.Helper()
		challenge, err := ls.Challenge(ctx, "mainnet", loyalty.Wallet{ChangeAddress: address})
		if err != nil {
			t.Fatal(err)
		}
		protected := enc(t, map[any]any{int64(1): int64(-8), "address": addressBytes(t, challenge.Address)})
		payload := []byte(challenge.Message)
		signature := ed25519.Sign(stake, enc(t, []any{"Signature1", protected, []byte{}, payload}))
		cose := hex.EncodeToString(enc(t, []any{protected, map[any]any{}, payload, signature}))
		key := hex.EncodeToString(enc(t, map[int64]any{1: int64(1), 3: int64(-8), -1: int64(6), -2: []byte(stake.Public().(ed25519.PublicKey))}))
		session, err := ls.Verify(ctx, "mainnet", challenge.ChallengeID, cose, key)
		if err != nil {
			t.Fatal(err)
		}
		return session.SessionToken
	}
	session := enroll(original)
	attacker := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x44}, 32))
	forged, err := cardano.FromKeys(cardano.KeyHash(attacker.Public().(ed25519.PublicKey)), stakeHash, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	w := loyalty.Wallet{ChangeAddress: forged}
	if _, err = ls.PaymentChallenge(ctx, "mainnet", w, session, forged); !errors.Is(err, loyalty.ErrInvalid) {
		t.Fatal("copied public stake credential moved session payment context", err)
	}
	if _, err = ls.Summary(ctx, "mainnet", w, session); !errors.Is(err, loyalty.ErrInvalid) {
		t.Fatal("copied stake inherited original counters", err)
	}
	fresh := enroll(forged)
	summary, err := ls.Summary(ctx, "mainnet", w, fresh)
	if err != nil || !summary.IdentityVerified {
		t.Fatal("fresh stake proof bound to new active payment was rejected", summary, err)
	}
}

func TestHolderAuthorizationInsufficientFinalNetworkFeeNeverCallsSigner(t *testing.T) {
	f, signer := boundaryAuthorizedFixture(t)
	f.provider.protocol.MinFeeA = 1000
	f.provider.protocol.MinFeeB = 155381
	if _, err := f.service.Submit(context.Background(), f.request); err == nil || !strings.Contains(err.Error(), "network fee") {
		t.Fatal("underfunded final signature bytes accepted", err)
	}
	if signer.calls != 0 || f.provider.submissions != 0 {
		t.Fatal("underfunded signed body reached signer/provider", signer.calls, f.provider.submissions)
	}
}

func TestHolderAuthorizationKeyCannotEnterWalletContext(t *testing.T) {
	for _, role := range []string{"active-payer", "wallet-address"} {
		t.Run(role, func(t *testing.T) {
			f, signer := boundaryAuthorizedFixture(t)
			address, err := cardano.FromKeys(signer.KeyHash(), "", "mainnet")
			if err != nil {
				t.Fatal(err)
			}
			if role == "active-payer" {
				f.request.Wallet.ChangeAddress = address
			} else {
				f.request.Wallet.Addresses = []string{address}
			}
			_, err = f.service.Submit(context.Background(), f.request)
			if err == nil || !strings.Contains(err.Error(), "fee authorization key cannot control") {
				t.Fatal("dedicated key admitted as wallet role", err)
			}
			if signer.calls != 0 || f.provider.submissions != 0 {
				t.Fatal("wallet role collision reached signer/provider")
			}
		})
	}
}

func TestHolderAuthorizationKeyCannotBeOperationOrHolderSigner(t *testing.T) {
	c, q, _ := boundaryHolderCheck(t, true)
	key := q.HolderEvidence[0].HolderPaymentKey
	c.s.Release.ServiceFeeVersion = "holder-v1"
	c.s.Release.FeeAuthorizationKeyHash = key
	c.walletKeys[key] = true
	if err := c.requireSigner(key); err == nil || !strings.Contains(err.Error(), "fee authorization key cannot control") {
		t.Fatal("operation role accepted", err)
	}
	if err := c.bindHolderInputs(q); err == nil || !strings.Contains(err.Error(), "fee authorization key cannot control") {
		t.Fatal("holder role accepted", err)
	}
}

func TestHolderAuthorizationKeyCannotBeCollateralSigner(t *testing.T) {
	f := newBuyFixture(t)
	key, err := paymentKey(f.provider.rows[3].Address, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	f.service.Release.ServiceFeeVersion = "holder-v1"
	f.service.Release.FeeAuthorizationKeyHash = key
	tx, err := cardano.ParseTransaction(f.request.CBOR)
	if err != nil {
		t.Fatal(err)
	}
	c := &check{s: f.service, tx: tx, protocol: f.provider.protocol, walletKeys: map[string]bool{key: true}, required: map[string]bool{}, scriptInputs: map[string]bool{f.provider.rows[1].Ref.String(): true}}
	all := map[string]cardano.UTxO{f.provider.rows[3].Ref.String(): f.provider.rows[3]}
	if err = c.collateral(all); err == nil || !strings.Contains(err.Error(), "fee authorization key cannot control") {
		t.Fatal("collateral role accepted", err)
	}
}

func TestHolderAuthorizationKeyCannotReceiveRegistryOwnership(t *testing.T) {
	for _, action := range []string{"transfer", "claim"} {
		t.Run(action, func(t *testing.T) {
			r := newRegistryFixture(t, action)
			key, err := paymentKey(r.op.NewOwner, "mainnet")
			if err != nil {
				t.Fatal(err)
			}
			r.f.service.Release.ServiceFeeVersion = "holder-v1"
			r.f.service.Release.FeeAuthorizationKeyHash = key
			_, err = r.f.service.ValidateRegistry(context.Background(), r.request())
			if err == nil || !strings.Contains(err.Error(), "fee authorization key cannot control") {
				t.Fatal("dedicated key received registry ownership", err)
			}
		})
	}
}
