package cardano

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
)

func TestLegacyFeeReceiptDeterministicSourceBinding(t *testing.T) {
	key, source := strings.Repeat("ab", 28), Ref{strings.Repeat("cd", 32), 7}
	receipt, err := NewLegacyFeeReceipt(key, source)
	if err != nil {
		t.Fatal(err)
	}
	if receipt.Policy != "ed67591f9f6bb0860f89d300936e8ceed1b71cac3f4633e993a3b8ad" || receipt.Unit != "ed67591f9f6bb0860f89d300936e8ceed1b71cac3f4633e993a3b8ade335e59c3adf3978834da4093afe6f9884bf4ec6ebc28a244eb9b2314430fb90" || receipt.CBOR != "8200581c"+key {
		t.Fatal("receipt differs from the independent native-policy/source vector", receipt)
	}
	upper, err := NewLegacyFeeReceipt(strings.ToUpper(key), Ref{strings.ToUpper(source.TxHash), source.Index})
	if err != nil || *upper != *receipt {
		t.Fatal("hex case changed the receipt identity", err)
	}
	for _, changed := range []Ref{{strings.Repeat("ce", 32), 7}, {source.TxHash, 8}} {
		other, err := NewLegacyFeeReceipt(key, changed)
		if err != nil || other.Policy != receipt.Policy || other.Unit == receipt.Unit {
			t.Fatal("source identity was not bound to the receipt", err)
		}
	}
	for _, invalid := range []struct {
		key    string
		source Ref
	}{{"", source}, {strings.Repeat("00", 27), source}, {strings.Repeat("zz", 28), source}, {key, Ref{"", 0}}, {key, Ref{strings.Repeat("cd", 31), 7}}, {key, Ref{source.TxHash, 65536}}} {
		if _, err := NewLegacyFeeReceipt(invalid.key, invalid.source); err == nil {
			t.Fatal("invalid key or source accepted", invalid)
		}
	}
	policy, err := LegacyFeeReceiptPolicy(key)
	if err != nil || policy != receipt.Policy {
		t.Fatal("receipt policy identity differs", policy, err)
	}
}

func legacyFeeFixture(t *testing.T) (*LegacyFeeReceipt, ed25519.PrivateKey, ed25519.PrivateKey) {
	t.Helper()
	payer := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x11}, 32))
	authorizer := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x29}, 32))
	receipt, err := NewLegacyFeeReceipt(KeyHash(authorizer.Public().(ed25519.PublicKey)), Ref{strings.Repeat("cd", 32), 7})
	if err != nil {
		t.Fatal(err)
	}
	return receipt, payer, authorizer
}

func legacyFeeTransaction(t *testing.T, receipt *LegacyFeeReceipt, change func(map[uint64]any, map[uint64]any), keys ...ed25519.PrivateKey) *Transaction {
	t.Helper()
	payer := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x11}, 32))
	policy, _ := hex.DecodeString(receipt.Policy)
	name, _ := hex.DecodeString(receipt.Unit[56:])
	script, _ := hex.DecodeString(receipt.CBOR)
	payerHash, _ := hex.DecodeString(KeyHash(payer.Public().(ed25519.PublicKey)))
	body := map[uint64]any{0: []any{}, 1: []any{}, 2: uint64(1_000_000), 3: uint64(500), 8: uint64(100), 9: map[cbor.ByteString]map[cbor.ByteString]int64{cbor.ByteString(string(policy)): {cbor.ByteString(string(name)): 1}}, 14: cbor.Tag{Number: 258, Content: [][]byte{payerHash}}}
	witnesses := map[uint64]any{1: cbor.Tag{Number: 258, Content: []any{cbor.RawMessage(script)}}}
	if change != nil {
		change(body, witnesses)
	}
	rawBody := encoded(t, body)
	digest := blake2b.Sum256(rawBody)
	if len(keys) > 0 {
		rows := []any{}
		for _, key := range keys {
			rows = append(rows, []any{key.Public().(ed25519.PublicKey), ed25519.Sign(key, digest[:])})
		}
		witnesses[0] = cbor.Tag{Number: 258, Content: rows}
	}
	tx, err := ParseTransaction(hex.EncodeToString(encoded(t, []any{cbor.RawMessage(rawBody), witnesses, true, nil})))
	if err != nil {
		t.Fatal(err)
	}
	return tx
}

func TestLegacyFeeReceiptRejectsUnrelatedMintAndNativePurposes(t *testing.T) {
	receipt, _, _ := legacyFeeFixture(t)
	if err := ValidateLegacyFeeReceipt(legacyFeeTransaction(t, receipt, nil), receipt); err != nil {
		t.Fatal("unsigned exact receipt rejected", err)
	}
	policy, _ := hex.DecodeString(receipt.Policy)
	name, _ := hex.DecodeString(receipt.Unit[56:])
	unit := func(quantity int64) map[cbor.ByteString]map[cbor.ByteString]int64 {
		return map[cbor.ByteString]map[cbor.ByteString]int64{cbor.ByteString(string(policy)): {cbor.ByteString(string(name)): quantity}}
	}
	for label, change := range map[string]func(map[uint64]any, map[uint64]any){
		"missing mint": func(body, _ map[uint64]any) { delete(body, 9) },
		"burn":         func(body, _ map[uint64]any) { body[9] = unit(-1) },
		"two receipts": func(body, _ map[uint64]any) { body[9] = unit(2) },
		"wrong name": func(body, _ map[uint64]any) {
			body[9] = map[cbor.ByteString]map[cbor.ByteString]int64{cbor.ByteString(string(policy)): {"other": 1}}
		},
		"extra policy": func(body, _ map[uint64]any) {
			mint := unit(1)
			mint[cbor.ByteString(strings.Repeat("z", 28))] = map[cbor.ByteString]int64{"extra": 1}
			body[9] = mint
		},
		"extra name": func(body, _ map[uint64]any) {
			mint := unit(1)
			mint[cbor.ByteString(string(policy))]["other"] = 1
			body[9] = mint
		},
		"missing script": func(_, witnesses map[uint64]any) { delete(witnesses, 1) },
		"extra native script": func(_, witnesses map[uint64]any) {
			raw, _ := hex.DecodeString(receipt.CBOR)
			witnesses[1] = []any{cbor.RawMessage(raw), []any{uint64(1), []any{}}}
		},
		"noncanonical script": func(_, witnesses map[uint64]any) {
			raw, _ := hex.DecodeString(receipt.CBOR)
			witnesses[1] = []any{cbor.RawMessage(append([]byte{0x82, 0x18, 0x00}, raw[2:]...))}
		},
		"mint redeemer": func(_, witnesses map[uint64]any) {
			witnesses[5] = map[[2]uint64]any{{1, 0}: []any{cbor.Tag{Number: 121, Content: []any{}}, []any{uint64(1), uint64(1)}}}
		},
	} {
		t.Run(label, func(t *testing.T) {
			if err := ValidateLegacyFeeReceipt(legacyFeeTransaction(t, receipt, change), receipt); err == nil {
				t.Fatal("unexpected mint or native policy accepted")
			}
		})
	}
	_, _, authorizer := legacyFeeFixture(t)
	otherSource, _ := NewLegacyFeeReceipt(KeyHash(authorizer.Public().(ed25519.PublicKey)), Ref{strings.Repeat("ce", 32), 7})
	if err := ValidateLegacyFeeReceipt(legacyFeeTransaction(t, receipt, nil), otherSource); err == nil {
		t.Fatal("receipt for another authorized source accepted")
	}
}

func TestLegacyFeeAuthorizationUsesActualVerifiedWitnesses(t *testing.T) {
	receipt, payer, authorizer := legacyFeeFixture(t)
	key := KeyHash(authorizer.Public().(ed25519.PublicKey))
	other := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x33}, 32))
	for _, tc := range []struct {
		name string
		keys []ed25519.PrivateKey
		ok   bool
	}{{"payer only", []ed25519.PrivateKey{payer}, false}, {"pinned actual authorizer", []ed25519.PrivateKey{payer, authorizer}, true}, {"wrong authorizer", []ed25519.PrivateKey{payer, other}, false}} {
		t.Run(tc.name, func(t *testing.T) {
			tx := legacyFeeTransaction(t, receipt, nil, tc.keys...)
			if len(tx.Ledger.RequiredSigners()) != 1 {
				t.Fatal("fee authorization changed the one-payer body context")
			}
			if err := VerifyLegacyFeeAuthorization(tx, key); (err == nil) != tc.ok {
				t.Fatal("unexpected fee authorization outcome", err)
			}
		})
	}
	tx := legacyFeeTransaction(t, receipt, nil, payer, authorizer)
	var witnesses map[uint64]any
	if err := Decode(tx.Witness, &witnesses); err != nil {
		t.Fatal(err)
	}
	wrongDigest := bytes.Repeat([]byte{0}, 32)
	witnesses[0] = []any{[]any{payer.Public().(ed25519.PublicKey), ed25519.Sign(payer, wrongDigest)}, []any{authorizer.Public().(ed25519.PublicKey), ed25519.Sign(authorizer, wrongDigest)}}
	forged, err := ParseTransaction(hex.EncodeToString(encoded(t, []any{cbor.RawMessage(tx.Body), witnesses, true, nil})))
	if err != nil {
		t.Fatal(err)
	}
	if _, invalid := common.FirstInvalidNativeScript(forged.Ledger, 100); invalid {
		t.Fatal("fixture should isolate cryptographic checking from native key presence")
	}
	if err := VerifyLegacyFeeAuthorization(forged, key); err == nil {
		t.Fatal("key presence substituted for a valid exact-body signature")
	}
	if err := VerifyLegacyFeeAuthorization(tx, KeyHash(other.Public().(ed25519.PublicKey))); err == nil {
		t.Fatal("another pinned key accepted")
	}
}
