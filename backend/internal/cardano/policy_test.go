package cardano

import (
	"encoding/hex"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
)

func TestNativePolicyPermanentExpiry(t *testing.T) {
	sig := []any{0, make([]byte, 28)}
	before := func(n int) any { return []any{5, n} }
	after := func(n int) any { return []any{4, n} }
	for _, tc := range []struct {
		name    string
		value   any
		expires bool
		slot    uint64
	}{
		{"signature", sig, false, 0},
		{"before", before(100), true, 100},
		{"after-is-not-permanently-locked", after(200), false, 0},
		{"all", []any{1, []any{sig, before(100), before(200)}}, true, 100},
		{"any", []any{2, []any{before(100), before(200)}}, true, 200},
		{"signature-bypass", []any{2, []any{sig, before(100)}}, false, 0},
		{"reopening", []any{2, []any{before(100), after(200)}}, false, 0},
		{"future-window", []any{1, []any{after(200), before(300)}}, true, 300},
		{"impossible-window", []any{1, []any{after(300), before(200)}}, true, 0},
		{"threshold", []any{3, 2, []any{sig, before(100), before(200)}}, true, 200},
		{"threshold-reopens", []any{3, 2, []any{sig, before(100), after(200)}}, false, 0},
		{"empty-all", []any{1, []any{}}, false, 0},
		{"empty-any", []any{2, []any{}}, true, 0},
		{"zero-threshold", []any{3, 0, []any{}}, false, 0},
		{"negative-threshold", []any{3, -1, []any{}}, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := Encode(tc.value)
			if err != nil {
				t.Fatal(err)
			}
			var script common.NativeScript
			if err = Decode(raw, &script); err != nil {
				t.Fatal(err)
			}
			got, err := NativePolicyExpiry(script.Hash().String(), hex.EncodeToString(raw))
			if err != nil || (got != nil) != tc.expires || got != nil && *got != tc.slot {
				t.Fatalf("got %v (%v), want expiry=%v slot=%d", got, err, tc.expires, tc.slot)
			}
		})
	}
}

func TestNativePolicyEvidenceRejectsMismatchAndMalformed(t *testing.T) {
	for _, raw := range []string{"820500", "82015800", "82005801ff", "820680", "820520", "ff"} {
		if _, err := NativePolicyExpiry(strings.Repeat("a", 56), raw); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
}

func TestNativePolicyNoncanonicalPreimageKeepsIdentity(t *testing.T) {
	// Indefinite array encoding of before(100), deliberately different from
	// canonical 82051864. Both scripts have the same semantics, different hashes.
	raw, err := hex.DecodeString("9f051864ff")
	if err != nil {
		t.Fatal(err)
	}
	var script common.NativeScript
	if err = Decode(raw, &script); err != nil {
		t.Fatal(err)
	}
	got, err := NativePolicyExpiry(script.Hash().String(), hex.EncodeToString(raw))
	if err != nil || got == nil || *got != 100 {
		t.Fatal(got, err)
	}
	if _, err := NativePolicyExpiry(script.Hash().String(), "82051864"); err == nil {
		t.Fatal("re-encoded script reused original identity")
	}
}
