package store

import (
	"strings"
	"testing"
)

func TestPresentAcceptedActivityPreservesMissingPrice(t *testing.T) {
	rows := presentActivity([]Document{{"id": "known-fill", "kind": "accept", "priceScope": "order", "atMs": int64(1), "name": "raw source"}})
	if len(rows) != 1 || rows[0]["amountLovelace"] != nil || !strings.Contains(String(rows[0], "label"), "settlement price unavailable") || strings.Contains(String(rows[0], "label"), "₳0") {
		t.Fatal("missing financial attribution became a cancellation or a zero price", rows)
	}
	if _, exists := rows[0]["amountLovelace"]; exists {
		t.Fatal("absent optional amount was serialized as null", rows[0])
	}
	known := presentActivity([]Document{{"id": "priced-fill", "kind": "accept", "atMs": int64(1), "priceLovelace": "500000"}})
	if String(known[0], "amountLovelace") != "500000" || !strings.Contains(String(known[0], "label"), "₳0.5") {
		t.Fatal("known price fallback changed", known)
	}
}
