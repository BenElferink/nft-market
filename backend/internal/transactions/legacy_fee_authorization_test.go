package transactions

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
)

type feeWitnessFixture struct {
	payer, authorizer, holder, extra ed25519.PrivateKey
	receipt                          *cardano.LegacyFeeReceipt
}

func newFeeWitnessFixture(t *testing.T) feeWitnessFixture {
	t.Helper()
	f := feeWitnessFixture{
		payer:      ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x11}, 32)),
		authorizer: ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x29}, 32)),
		holder:     ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x39}, 32)),
		extra:      ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x49}, 32)),
	}
	var err error
	f.receipt, err = cardano.NewLegacyFeeReceipt(f.key(f.authorizer), cardano.Ref{TxHash: strings.Repeat("cd", 32), Index: 7})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func (f feeWitnessFixture) key(key ed25519.PrivateKey) string {
	return cardano.KeyHash(key.Public().(ed25519.PublicKey))
}

func (f feeWitnessFixture) transaction(t *testing.T, legacy bool, change func(map[uint64]any, map[uint64]any), keys ...ed25519.PrivateKey) *cardano.Transaction {
	t.Helper()
	body := map[uint64]any{0: []any{}, 1: []any{}, 2: uint64(1_000_000), 3: uint64(500), 8: uint64(100), 14: cbor.Tag{Number: 258, Content: [][]byte{decodeHex(t, f.key(f.payer))}}}
	witnesses := map[uint64]any{}
	if legacy {
		body[9] = map[cbor.ByteString]map[cbor.ByteString]int64{cbor.ByteString(string(decodeHex(t, f.receipt.Policy))): {cbor.ByteString(string(decodeHex(t, f.receipt.Unit[56:]))): 1}}
		witnesses[1] = cbor.Tag{Number: 258, Content: []any{cbor.RawMessage(decodeHex(t, f.receipt.CBOR))}}
	} else {
		body[14] = cbor.Tag{Number: 258, Content: [][]byte{decodeHex(t, f.key(f.payer)), decodeHex(t, f.key(f.authorizer))}}
	}
	if change != nil {
		change(body, witnesses)
	}
	rawBody := enc(t, body)
	digest := blake2b.Sum256(rawBody)
	if len(keys) > 0 {
		rows := []any{}
		for _, key := range keys {
			rows = append(rows, []any{key.Public().(ed25519.PublicKey), ed25519.Sign(key, digest[:])})
		}
		witnesses[0] = cbor.Tag{Number: 258, Content: rows}
	}
	tx, err := cardano.ParseTransaction(hex.EncodeToString(enc(t, []any{cbor.RawMessage(rawBody), witnesses, true, nil})))
	if err != nil {
		t.Fatal(err)
	}
	return tx
}

func TestLegacyFeeFinalWitnessRolesAndModernCompatibility(t *testing.T) {
	f := newFeeWitnessFixture(t)
	key := f.key(f.authorizer)
	required := []string{f.key(f.payer), key}
	for _, tc := range []struct {
		name     string
		keys     []ed25519.PrivateKey
		required []string
		ok       bool
	}{
		{"payer and pinned authorizer", []ed25519.PrivateKey{f.payer, f.authorizer}, required, true},
		{"missing authorizer", []ed25519.PrivateKey{f.payer}, required, false},
		{"wrong authorizer", []ed25519.PrivateKey{f.payer, f.extra}, required, false},
		{"missing payer", []ed25519.PrivateKey{f.authorizer}, required, false},
		{"extra valid key", []ed25519.PrivateKey{f.payer, f.authorizer, f.extra}, required, false},
		{"missing implicit holder", []ed25519.PrivateKey{f.payer, f.authorizer}, append(append([]string{}, required...), f.key(f.holder)), false},
		{"implicit holder signed", []ed25519.PrivateKey{f.payer, f.authorizer, f.holder}, append(append([]string{}, required...), f.key(f.holder)), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tx := f.transaction(t, true, nil, tc.keys...)
			if err := verifyFinalFeeAuthorization(tx, key, tc.required); (err == nil) != tc.ok {
				t.Fatal("unexpected final witness decision", err)
			}
			if len(tx.Ledger.RequiredSigners()) != 1 {
				t.Fatal("implicit authorization changed the one-payer body context")
			}
		})
	}
	modern := f.transaction(t, false, nil, f.payer, f.authorizer, f.extra)
	if err := verifyFinalFeeAuthorization(modern, key, required); err != nil {
		t.Fatal("modern surplus-wallet behavior changed", err)
	}
	missing := f.transaction(t, false, nil, f.payer)
	if err := verifyFinalFeeAuthorization(missing, key, required); err == nil {
		t.Fatal("modern body declaration substituted for an actual fee signature")
	}
}

func TestLegacyFeeWalletRolesAreCompleteBeforeSigning(t *testing.T) {
	f := newFeeWitnessFixture(t)
	key := f.key(f.authorizer)
	required := []string{f.key(f.payer), f.key(f.holder), key}
	for _, tc := range []struct {
		name string
		keys []ed25519.PrivateKey
		ok   bool
	}{
		{"all wallet roles", []ed25519.PrivateKey{f.payer, f.holder}, true},
		{"missing holder", []ed25519.PrivateKey{f.payer}, false},
		{"fee key supplied as wallet", []ed25519.PrivateKey{f.payer, f.holder, f.authorizer}, false},
		{"extra unrelated wallet key", []ed25519.PrivateKey{f.payer, f.holder, f.extra}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := exactFeeWitnessKeys(f.transaction(t, true, nil, tc.keys...), required, key); (err == nil) != tc.ok {
				t.Fatal("unexpected pre-KMS witness decision", err)
			}
		})
	}
	if err := exactFeeWitnessKeys(f.transaction(t, true, nil, f.payer), []string{f.key(f.payer)}, key); err == nil {
		t.Fatal("missing validated authorization role accepted")
	}
	// A bad wallet set must fail before touching a database or invoking KMS.
	signer := &boundaryFeeSigner{key: f.authorizer}
	service := Service{Release: newFixture(t).service.Release, Signer: signer}
	service.Release.FeeAuthorizationKeyHash = key
	tx := f.transaction(t, true, nil, f.payer, f.extra)
	if _, err := service.authorizeBody(context.Background(), Request{}, nil, transactionCBOR(t, tx), tx, newFixture(t).provider.protocol, required); err == nil || signer.calls != 0 {
		t.Fatal("unsafe wallet witnesses reached KMS", err, signer.calls)
	}
}

func transactionCBOR(t *testing.T, tx *cardano.Transaction) string {
	t.Helper()
	return hex.EncodeToString(enc(t, []any{cbor.RawMessage(tx.Body), cbor.RawMessage(tx.Witness), true, cbor.RawMessage(tx.Auxiliary)}))
}

func TestLegacyFeeDurableChecksCannotBeBypassedByWitnessMutation(t *testing.T) {
	f := newFeeWitnessFixture(t)
	key := f.key(f.authorizer)
	required := []string{f.key(f.payer), key}
	for name, change := range map[string]func(map[uint64]any, map[uint64]any){
		"native witness stripped": func(_, witnesses map[uint64]any) { delete(witnesses, 1) },
		"extra native witness": func(_, witnesses map[uint64]any) {
			witnesses[1] = []any{cbor.RawMessage(decodeHex(t, f.receipt.CBOR)), []any{uint64(1), []any{}}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			tx := f.transaction(t, true, change, f.payer, f.authorizer)
			legacy, err := hasLegacyFeeAuthorization(tx, key)
			if err != nil || !legacy {
				t.Fatal("witness mutation hid the body authorization policy", err)
			}
			if err := verifyFinalFeeAuthorization(tx, key, required); err == nil {
				t.Fatal("mutated durable native witness accepted")
			}
		})
	}
	tx := f.transaction(t, true, nil, f.payer, f.authorizer)
	var witnesses map[uint64]any
	if err := cardano.Decode(tx.Witness, &witnesses); err != nil {
		t.Fatal(err)
	}
	witnesses[0] = []any{[]any{f.payer.Public().(ed25519.PublicKey), ed25519.Sign(f.payer, decodeHex(t, tx.Hash))}, []any{f.authorizer.Public().(ed25519.PublicKey), ed25519.Sign(f.authorizer, bytes.Repeat([]byte{0}, 32))}}
	forged, err := cardano.ParseTransaction(hex.EncodeToString(enc(t, []any{cbor.RawMessage(tx.Body), witnesses, true, nil})))
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyFinalFeeAuthorization(forged, key, required); err == nil {
		t.Fatal("durable storage or key presence substituted for a valid fee signature")
	}
}

// This isolates the authorization persistence boundary with deterministic keys.
// It does not approve the fixture as a legacy purchase; live source/settlement
// validation and deployed-script execution have separate integration coverage.
func TestLegacyFeeAuthorizationDurableRecovery(t *testing.T) {
	f, signer := boundaryAuthorizedFixture(t)
	ctx := context.Background()
	receipt, err := cardano.NewLegacyFeeReceipt(signer.KeyHash(), f.provider.rows[0].Ref)
	if err != nil {
		t.Fatal(err)
	}
	f.body[14] = cbor.Tag{Number: 258, Content: [][]byte{decodeHex(t, cardano.KeyHash(f.key.Public().(ed25519.PublicKey)))}}
	f.body[9] = map[cbor.ByteString]map[cbor.ByteString]int64{cbor.ByteString(string(decodeHex(t, receipt.Policy))): {cbor.ByteString(string(decodeHex(t, receipt.Unit[56:]))): 1}}
	f.request.CBOR = hex.EncodeToString(enc(t, []any{f.body, map[uint64]any{1: []any{cbor.RawMessage(decodeHex(t, receipt.CBOR))}}, true, nil}))
	boundaryWitnesses(t, f, f.key)
	walletCBOR, wallet, err := cardano.MergeWitnessesBeforeAuthorization(f.request.CBOR, f.request.Witnesses, signer.KeyHash())
	if err != nil {
		t.Fatal(err)
	}
	keys := []string{cardano.KeyHash(f.key.Public().(ed25519.PublicKey)), signer.KeyHash()}
	signed, err := f.service.authorizeBody(ctx, f.request, nil, walletCBOR, wallet, f.provider.protocol, keys)
	if err != nil {
		t.Fatal(err)
	}
	if signer.calls != 1 {
		t.Fatal("expected exactly one synthetic fee signature", signer.calls)
	}
	retried, err := f.service.authorizeBody(ctx, f.request, nil, walletCBOR, wallet, f.provider.protocol, keys)
	if err != nil || retried != signed || signer.calls != 1 {
		t.Fatal("same-body retry did not retain its durable signature", err, signer.calls)
	}
	// Recovery deliberately operates after the source/funding inputs disappear.
	f.provider.rows = nil
	if recovered, err := f.service.recoverAuthorized(ctx, f.request); err != nil || !recovered || signer.calls != 1 {
		t.Fatal("consumed-input recovery lost its original authorization", recovered, err, signer.calls)
	}
	extra := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x49}, 32))
	for name, mutate := range map[string]func(map[uint64]cbor.RawMessage){
		"missing fee signature": func(witnesses map[uint64]cbor.RawMessage) {
			var walletWitnesses map[uint64]cbor.RawMessage
			if err := cardano.Decode(wallet.Witness, &walletWitnesses); err != nil {
				t.Fatal(err)
			}
			witnesses[0] = walletWitnesses[0]
		},
		"missing native policy": func(witnesses map[uint64]cbor.RawMessage) { delete(witnesses, 1) },
		"extra valid key": func(witnesses map[uint64]cbor.RawMessage) {
			witnesses[0] = enc(t, []any{
				[]any{f.key.Public().(ed25519.PublicKey), ed25519.Sign(f.key, decodeHex(t, wallet.Hash))},
				[]any{signer.key.Public().(ed25519.PublicKey), ed25519.Sign(signer.key, decodeHex(t, wallet.Hash))},
				[]any{extra.Public().(ed25519.PublicKey), ed25519.Sign(extra, decodeHex(t, wallet.Hash))},
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			final, err := cardano.ParseTransaction(signed)
			if err != nil {
				t.Fatal(err)
			}
			var witnesses map[uint64]cbor.RawMessage
			if err := cardano.Decode(final.Witness, &witnesses); err != nil {
				t.Fatal(err)
			}
			mutate(witnesses)
			changed := hex.EncodeToString(enc(t, []any{cbor.RawMessage(final.Body), witnesses, true, cbor.RawMessage(final.Auxiliary)}))
			if _, err := f.service.Loyalty.DB.Pool.Exec(ctx, `UPDATE fee_authorizations SET signed_cbor=$2 WHERE body_hash=$1`, wallet.Hash, changed); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if _, err := f.service.Loyalty.DB.Pool.Exec(ctx, `UPDATE fee_authorizations SET signed_cbor=$2 WHERE body_hash=$1`, wallet.Hash, signed); err != nil {
					t.Error(err)
				}
			}()
			if recovered, err := f.service.recoverAuthorized(ctx, f.request); err == nil || recovered {
				t.Fatal("corrupted durable artifact inherited authorization", recovered, err)
			}
		})
	}
	originalWitness := f.request.Witnesses
	boundaryWitnesses(t, f, f.key, extra)
	if recovered, err := f.service.recoverAuthorized(ctx, f.request); err != nil || recovered {
		t.Fatal("extra retry signature inherited the original authorization", recovered, err)
	}
	f.request.Witnesses = originalWitness
	if signer.calls != 1 || f.provider.submissions != 0 {
		t.Fatal("recovery signed or dispatched a replacement artifact", signer.calls, f.provider.submissions)
	}
}
