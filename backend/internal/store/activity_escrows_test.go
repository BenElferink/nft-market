package store

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
)

func TestActivityEscrowCursorBounds(t *testing.T) {
	for _, s := range []string{"!", strings.Repeat("a", 513), base64.RawURLEncoding.EncodeToString([]byte(`"other:x"`)), base64.RawURLEncoding.EncodeToString([]byte(`{}`))} {
		if _, e := activityEscrowCursor(s); e == nil {
			t.Fatal("unbound Activity cursor accepted")
		}
	}
}
func TestActivityEscrowCanonicalPrefixKeyset(t *testing.T) {
	db, ctx := catalogDB(t), context.Background()
	for i := range 35 {
		id := "cnft-v3-exchanger:" + strings.Repeat("a", 62) + fmt.Sprintf("%02x", i) + "#0"
		offer := Document{"id": id, "chain": "cardano", "venue": "cnftio", "kind": "asset", "policyId": strings.Repeat("b", 56), "amountLovelace": "3000000", "offeror": "owner", "marketProfile": "cnft-v3-exchanger"}
		if e := UpsertOffer(ctx, db.Pool, offer, "activity"); e != nil {
			t.Fatal(e)
		}
	}
	a, cursor, more, e := db.ActivityEscrowCandidates(ctx, "")
	if e != nil || len(a) != 32 || !more || cursor == "" {
		t.Fatal(len(a), more, cursor, e)
	}
	b, next, more, e := db.ActivityEscrowCandidates(ctx, cursor)
	if e != nil || len(b) != 3 || more || next != "" {
		t.Fatal(len(b), more, next, e)
	}
	seen := map[string]bool{}
	for _, row := range append(a, b...) {
		id := String(row, "id")
		if seen[id] {
			t.Fatal("Activity cursor duplicated source")
		}
		seen[id] = true
	}
}
