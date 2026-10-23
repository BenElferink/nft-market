package cardano

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
)

func encoded(t *testing.T, v any) []byte {
	t.Helper()
	b, e := Encode(v)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func TestStrictCBORBoundary(t *testing.T) {
	for name, raw := range map[string][]byte{"empty": {}, "duplicate map": {0xa2, 0x01, 0x00, 0x01, 0x01}, "trailing": {0x00, 0x00}, "too large": bytes.Repeat([]byte{0x00}, 100001), "too deep": append(bytes.Repeat([]byte{0x81}, 40), 0x00)} {
		t.Run(name, func(t *testing.T) {
			var out any
			if Decode(raw, &out) == nil {
				t.Fatal("accepted invalid or unbounded CBOR")
			}
		})
	}
	for _, raw := range []string{"", "a", "zz", strings.Repeat("00", 100001)} {
		if _, e := Bytes(raw); e == nil {
			t.Fatalf("accepted invalid hex length %d", len(raw))
		}
	}
}

func unsignedFixture(t *testing.T, fee uint64, private ed25519.PrivateKey, valid bool, ttl *uint64) string {
	t.Helper()
	keyHash, _ := hex.DecodeString(KeyHash(private.Public().(ed25519.PublicKey)))
	body := map[uint64]any{0: []any{}, 1: []any{}, 2: fee, 8: uint64(1), 14: cbor.Tag{Number: 258, Content: [][]byte{keyHash}}}
	if ttl != nil {
		body[3] = *ttl
	}
	return hex.EncodeToString(encoded(t, []any{body, map[uint64]any{}, valid, nil}))
}
func fixtureWitness(t *testing.T, unsigned string, private ed25519.PrivateKey) string {
	t.Helper()
	tx, e := ParseTransaction(unsigned)
	if e != nil {
		t.Fatal(e)
	}
	h, _ := hex.DecodeString(tx.Hash)
	return hex.EncodeToString(encoded(t, map[uint64]any{0: cbor.Tag{Number: 258, Content: []any{[]any{private.Public().(ed25519.PublicKey), ed25519.Sign(private, h)}}}}))
}
func TestWitnessMergeAuthenticityAndBodyPreservation(t *testing.T) {
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x11}, 32))
	other := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x22}, 32))
	ttl := uint64(100)
	unsigned := unsignedFixture(t, 10, key, true, &ttl)
	witness := fixtureWitness(t, unsigned, key)
	signed, tx, e := MergeWitnesses(unsigned, witness)
	if e != nil {
		t.Fatal(e)
	}
	original, e := ParseTransaction(unsigned)
	if e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(original.Body, tx.Body) || original.Hash != tx.Hash {
		t.Fatal("merge changed original body or hash")
	}
	_, again, e := MergeWitnesses(signed, witness)
	if e != nil {
		t.Fatal(e)
	}
	if len(again.Ledger.Witnesses().Vkey()) != 1 {
		t.Fatal("identical witness duplicated")
	}
	cases := map[string]struct{ unsigned, witness string }{"wrong body": {unsigned, fixtureWitness(t, unsignedFixture(t, 11, key, true, &ttl), key)}, "wrong key": {unsigned, fixtureWitness(t, unsigned, other)}, "empty": {unsigned, "a0"}, "wallet datum": {unsigned, hex.EncodeToString(encoded(t, map[uint64]any{0: []any{}, 4: []any{uint64(1)}}))}, "no expiry": {unsignedFixture(t, 10, key, true, nil), witness}, "invalid validity": {unsignedFixture(t, 10, key, false, &ttl), witness}}
	for name, v := range cases {
		t.Run(name, func(t *testing.T) {
			if _, _, e := MergeWitnesses(v.unsigned, v.witness); e == nil {
				t.Fatal("accepted unsafe wallet witness")
			}
		})
	}
}

func TestMergePreservesNonCanonicalBodyBytes(t *testing.T) {
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x11}, 32))
	hash, _ := hex.DecodeString(KeyHash(key.Public().(ed25519.PublicKey)))
	// Ledger bodies need not have canonical map order. Their hash is over the exact bytes.
	body := []byte{0xa6, 0x03, 0x18, 0x64, 0x02, 0x0a, 0x01, 0x80, 0x00, 0x80, 0x08, 0x01, 0x0e}
	body = append(body, encoded(t, cbor.Tag{Number: 258, Content: [][]byte{hash}})...)
	unsigned := hex.EncodeToString(encoded(t, []any{cbor.RawMessage(body), map[uint64]any{}, true, nil}))
	parsed, e := ParseTransaction(unsigned)
	if e != nil {
		t.Fatal(e)
	}
	sum := blake2b.Sum256(body)
	if parsed.Hash != hex.EncodeToString(sum[:]) {
		t.Fatal("parser changed raw body hash")
	}
	_, merged, e := MergeWitnesses(unsigned, fixtureWitness(t, unsigned, key))
	if e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(body, merged.Body) {
		t.Fatal("merge canonicalized original body")
	}
}

func TestWitnessMergePreservesServerDatumsAndRejectsConflicts(t *testing.T) {
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x11}, 32))
	ttl := uint64(100)
	unsigned := unsignedFixture(t, 10, key, true, &ttl)
	wire, _ := hex.DecodeString(unsigned)
	var parts []cbor.RawMessage
	if e := Decode(wire, &parts); e != nil {
		t.Fatal(e)
	}
	datum := encoded(t, cbor.Tag{Number: 258, Content: []any{uint64(42)}})
	parts[1] = encoded(t, map[uint64]cbor.RawMessage{4: datum})
	unsigned = hex.EncodeToString(encoded(t, parts))
	witness := fixtureWitness(t, unsigned, key)
	signed, parsed, e := MergeWitnesses(unsigned, witness)
	if e != nil {
		t.Fatal(e)
	}
	var merged map[uint64]cbor.RawMessage
	if e = Decode(parsed.Witness, &merged); e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(merged[4], datum) {
		t.Fatal("wallet merge changed server datum bytes")
	}
	conflict := hex.EncodeToString(encoded(t, map[uint64]any{0: cbor.Tag{Number: 258, Content: []any{[]any{key.Public().(ed25519.PublicKey), bytes.Repeat([]byte{0xff}, 64)}}}}))
	if _, _, e = MergeWitnesses(signed, conflict); e == nil {
		t.Fatal("conflicting same-key witness accepted")
	}
}

func TestWalletSetEncodingsAndBootstrapRejection(t *testing.T) {
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x11}, 32))
	ttl := uint64(100)
	unsigned := unsignedFixture(t, 10, key, true, &ttl)
	parsed, err := ParseTransaction(unsigned)
	if err != nil {
		t.Fatal(err)
	}
	bodyHash, _ := hex.DecodeString(parsed.Hash)
	rows := []any{[]any{key.Public().(ed25519.PublicKey), ed25519.Sign(key, bodyHash)}}
	for _, set := range []any{rows, cbor.Tag{Number: 258, Content: rows}} {
		_, merged, err := MergeWitnesses(unsigned, hex.EncodeToString(encoded(t, map[uint64]any{0: set})))
		if err != nil || merged.Hash != parsed.Hash || !bytes.Equal(merged.Body, parsed.Body) {
			t.Fatal("supported wallet set rejected or changed body", err)
		}
	}
	bootstrap := []any{[]any{key.Public().(ed25519.PublicKey), ed25519.Sign(key, bodyHash), bytes.Repeat([]byte{0}, 32), []byte{0xa0}}}
	for name, witness := range map[string]any{
		"unsupported set tag":       map[uint64]any{0: cbor.Tag{Number: 259, Content: rows}},
		"wallet bootstrap only":     map[uint64]any{2: bootstrap},
		"wallet key plus bootstrap": map[uint64]any{0: rows, 2: bootstrap},
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := MergeWitnesses(unsigned, hex.EncodeToString(encoded(t, witness))); err == nil {
				t.Fatal("unsafe wallet witnesses accepted")
			}
		})
	}
	// Bootstrap witnesses already present in the original transaction must not
	// bypass the restriction on the separate wallet witness payload.
	wire, _ := hex.DecodeString(unsigned)
	var envelope []cbor.RawMessage
	if err := Decode(wire, &envelope); err != nil {
		t.Fatal(err)
	}
	envelope[1] = encoded(t, map[uint64]any{2: bootstrap})
	withBootstrap := hex.EncodeToString(encoded(t, envelope))
	if _, _, err := MergeWitnesses(withBootstrap, hex.EncodeToString(encoded(t, map[uint64]any{0: rows}))); err == nil {
		t.Fatal("original bootstrap witnesses accepted")
	}
}

func TestCollectionCOSESignatureOwnerBinding(t *testing.T) {
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x33}, 32))
	pub := key.Public().(ed25519.PublicKey)
	hash, _ := hex.DecodeString(KeyHash(pub))
	owner, e := common.NewAddressFromParts(common.AddressTypeNoneKey, 1, nil, hash)
	if e != nil {
		t.Fatal(e)
	}
	ownerBytes, e := owner.Bytes()
	if e != nil {
		t.Fatal(e)
	}
	protected := encoded(t, map[any]any{int64(1): int64(-8), "address": ownerBytes})
	payload := []byte("collection-resync:cardano:policy:1000")
	structure := encoded(t, []any{"Signature1", protected, []byte{}, payload})
	signature := ed25519.Sign(key, structure)
	cose := hex.EncodeToString(encoded(t, []any{protected, map[any]any{}, payload, signature}))
	wireKey := hex.EncodeToString(encoded(t, map[int64]any{1: int64(1), 3: int64(-8), -1: int64(6), -2: pub}))
	if !VerifyCOSE(string(payload), cose, wireKey, owner.String()) {
		t.Fatal("authentic owner signature rejected")
	}
	if VerifyCOSE(string(payload)+"\n", cose, wireKey, owner.String()) {
		t.Fatal("accepted changed signed message")
	}
	copiedOwner, e := FromKeys(strings.Repeat("44", 28), KeyHash(pub), "mainnet")
	if e != nil {
		t.Fatal(e)
	}
	attacker := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x44}, 32))
	a, e := common.NewAddress(copiedOwner)
	if e != nil {
		t.Fatal(e)
	}
	addressBytes, e := a.Bytes()
	if e != nil {
		t.Fatal(e)
	}
	protected = encoded(t, map[any]any{int64(1): int64(-8), "address": addressBytes})
	structure = encoded(t, []any{"Signature1", protected, []byte{}, payload})
	cose = hex.EncodeToString(encoded(t, []any{protected, map[any]any{}, payload, ed25519.Sign(attacker, structure)}))
	wireKey = hex.EncodeToString(encoded(t, map[int64]any{1: int64(1), 3: int64(-8), -1: int64(6), -2: attacker.Public().(ed25519.PublicKey)}))
	if VerifyCOSE(string(payload), cose, wireKey, owner.String()) {
		t.Fatal("payment key impersonated copied stake credential")
	}
}

func TestCapturedAdapterParity(t *testing.T) {
	raw, e := os.ReadFile("../../testdata/parity/adapters.json")
	if e != nil {
		t.Fatal(e)
	}
	var fixtures []struct {
		Name, Venue    string
		Raw            UTxO
		Listing, Offer store.Document
	}
	if e = json.Unmarshal(raw, &fixtures); e != nil {
		t.Fatal(e)
	}
	for _, f := range fixtures {
		t.Run(f.Name, func(t *testing.T) {
			var release *config.Release
			if f.Venue == "aggro" {
				// Captures used placeholder addresses and omitted the datum form.
				// Preserve datum parity at the explicitly trusted fixture role.
				release = &config.Release{Network: "mainnet", Scripts: map[string]config.Script{"ask": {Address: "fixture-ask"}, "bid": {Address: "fixture-bid"}}}
				f.Raw.Address = release.Scripts["ask"].Address
				if f.Offer != nil {
					f.Raw.Address = release.Scripts["bid"].Address
				}
				f.Raw.DatumType = "inline"
			}
			listing, offer, e := DecodeMarket(f.Venue, f.Raw, "mainnet", release)
			if f.Name == "aggroAskLegacyUnreleased" {
				if e == nil || listing != nil || offer != nil {
					t.Fatal("accepted unreleased legacy Ask without seller royalty bound")
				}
				return
			}
			if f.Venue != "aggro" {
				// These old parity captures used a generic inferred escrow ABI.
				// None is exact deployment/datum evidence. The profile decoder
				// must reject them, including the native JPG fee collector.
				if e == nil || listing != nil || offer != nil {
					t.Fatal("accepted an unverified historical generic venue fixture")
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			canonical := func(v any) any { b, _ := json.Marshal(v); var out any; json.Unmarshal(b, &out); return out }
			if !reflect.DeepEqual(canonical(listing), canonical(f.Listing)) {
				t.Errorf("listing differs from audited adapter fixture: got %s want %s", store.JSON(listing), store.JSON(f.Listing))
			}
			if !reflect.DeepEqual(canonical(offer), canonical(f.Offer)) {
				t.Errorf("offer differs from audited adapter fixture: got %s want %s", store.JSON(offer), store.JSON(f.Offer))
			}
		})
	}
}

func TestDisplayAssetNameParity(t *testing.T) {
	cases := map[string]string{"416c706861": "Alpha", "000de140416c706861": "Alpha", "000643b0416c706861": "Alpha", "0014df10416c706861": "Alpha", "ffff": "ffff", "0003": "0003", "7107": "7107", "00000000416c706861": "00000000416c706861"}
	for raw, want := range cases {
		if got := DisplayName(raw, "fallback"); got != want {
			t.Errorf("DisplayName(%q)=%q want %q", raw, got, want)
		}
	}
	if got := DisplayName("", "fallback"); got != "fallback" {
		t.Errorf("empty name=%q", got)
	}
}

func TestPaymentTagNestedReferenceAndStrictRoles(t *testing.T) {
	constructor := func(index uint64, fields ...any) cbor.Tag {
		if fields == nil {
			fields = []any{}
		}
		return cbor.Tag{Number: 121 + index, Content: fields}
	}
	hash := bytes.Repeat([]byte{0xac}, 32)
	reference := constructor(0, hash, uint64(65535))
	for role := uint64(0); role <= 5; role++ {
		value, err := DecodePayTag(hex.EncodeToString(encoded(t, constructor(0, reference, constructor(role)))))
		if err != nil || value.Ref.TxHash != strings.Repeat("ac", 32) || value.Ref.Index != 65535 || value.Role != int64(role) {
			t.Fatalf("valid role %d: %#v %v", role, value, err)
		}
	}
	invalid := []any{
		constructor(0, hash, uint64(0), constructor(0)), // old unreleased layout
		constructor(0, reference),
		constructor(0, reference, constructor(0), uint64(0)),
		constructor(1, reference, constructor(0)),
		constructor(0, constructor(1, hash, uint64(0)), constructor(0)),
		constructor(0, constructor(0, hash, int64(-1)), constructor(0)),
		constructor(0, constructor(0, hash, uint64(65536)), constructor(0)),
		constructor(0, constructor(0, hash[:31], uint64(0)), constructor(0)),
		constructor(0, reference, constructor(6)),
		constructor(0, reference, constructor(0, uint64(0))),
		constructor(0, reference, uint64(0)),
	}
	for i, raw := range invalid {
		if _, err := DecodePayTag(hex.EncodeToString(encoded(t, raw))); err == nil {
			t.Fatalf("accepted invalid tag %d", i)
		}
	}
}
