package indexer

import (
	"encoding/json"
	"math"
	"math/big"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/store"
)

func TestHistoryTransactionValueEvidenceWireBounds(t *testing.T) {
	policy := strings.Repeat("a", 56)
	mint := store.Document{policy: store.Document{"41": "9007199254740993"}}
	mintRedeemer := func(index any, raw string) any {
		return store.Document{"validator": store.Document{"purpose": "mint", "index": index}, "redeemer": raw}
	}
	for _, scenario := range []string{"omitted-optional", "empty-optional", "valid", "negative", "fraction", "overflow", "inverted", "equal", "unknown-bound", "null-bounds", "string-bound", "malformed-redeemers", "duplicate-mint", "mint-outside-policy", "negative-pointer", "fraction-pointer", "bad-cbor", "too-many", "collateral"} {
		t.Run(scenario, func(t *testing.T) {
			raw := historyRawTx(strings.Repeat("b", 64), []any{}, []any{}, mint)
			raw["validityInterval"] = store.Document{"invalidBefore": json.Number("9007199254740993"), "invalidAfter": json.Number("9007199254740995")}
			raw["redeemers"] = []any{mintRedeemer(0, "d87980")}
			wantError := true
			switch scenario {
			case "omitted-optional":
				delete(raw, "validityInterval")
				delete(raw, "redeemers")
				wantError = false
			case "empty-optional":
				raw["validityInterval"] = store.Document{}
				raw["redeemers"] = []any{}
				wantError = false
			case "valid":
				wantError = false
			case "negative":
				raw["validityInterval"] = store.Document{"invalidBefore": -1}
			case "fraction":
				raw["validityInterval"] = store.Document{"invalidAfter": 1.5}
			case "overflow":
				raw["validityInterval"] = store.Document{"invalidAfter": json.Number("18446744073709551616")}
			case "inverted":
				raw["validityInterval"] = store.Document{"invalidBefore": 2, "invalidAfter": 1}
			case "equal":
				raw["validityInterval"] = store.Document{"invalidBefore": 1, "invalidAfter": 1}
			case "unknown-bound":
				raw["validityInterval"] = store.Document{"upper": 1}
			case "null-bounds":
				raw["validityInterval"] = nil
			case "string-bound":
				raw["validityInterval"] = store.Document{"invalidAfter": "12"}
			case "malformed-redeemers":
				raw["redeemers"] = store.Document{}
			case "duplicate-mint":
				raw["redeemers"] = []any{mintRedeemer(0, "d87980"), mintRedeemer(0, "d87a80")}
			case "mint-outside-policy":
				raw["redeemers"] = []any{mintRedeemer(1, "d87980")}
			case "negative-pointer":
				raw["redeemers"] = []any{mintRedeemer(-1, "d87980")}
			case "fraction-pointer":
				raw["redeemers"] = []any{mintRedeemer(0.5, "d87980")}
			case "bad-cbor":
				raw["redeemers"] = []any{mintRedeemer(0, "z")}
			case "too-many":
				raw["redeemers"] = make([]any, 65536)
			case "collateral":
				raw["spends"] = "collaterals"
				raw["collaterals"] = []any{}
				raw["mint"] = "ignored malformed failed mint"
				raw["validityInterval"] = nil
				raw["redeemers"] = "ignored malformed failed redeemers"
				wantError = false
			}
			result, err := decodeHistoryTransaction(raw, Block{}, "mainnet")
			if (err != nil) != wantError {
				t.Fatal("wire evidence acceptance", scenario, result, err)
			}
			if wantError {
				return
			}
			if scenario == "collateral" {
				if result.MintingRedeemers != nil || result.ValidityInterval != nil || len(result.Mints) != 0 {
					t.Fatal("failed ledger retained ordinary mint/deadline", result)
				}
				return
			}
			if result.ValidityInterval == nil || result.MintingRedeemers == nil {
				t.Fatal("known empty evidence became unavailable", result)
			}
			if scenario == "valid" && (result.ValidityInterval.InvalidBefore == nil || *result.ValidityInterval.InvalidBefore != 9007199254740993 || result.Mints[policy+"41"].String() != "9007199254740993" || result.MintingRedeemers[0] != "d87980") {
				t.Fatal("integer precision or mint ABI changed", result)
			}
		})
	}
	for _, q := range []*big.Int{nil, big.NewInt(0), new(big.Int).Lsh(big.NewInt(1), 63)} {
		if _, _, err := decodeHistoryValueEvidence(store.Document{}, map[string]*big.Int{policy + "41": q}); err == nil {
			t.Fatal("non-ledger mint quantity retained", q)
		}
	}
}

func TestHistoryTransactionMintPolicyOrderingAndHistoricalSlots(t *testing.T) {
	mints := map[string]*big.Int{strings.Repeat("b", 56) + "41": big.NewInt(2), strings.Repeat("a", 56) + "42": big.NewInt(-1), strings.Repeat("b", 56) + "43": big.NewInt(1)}
	got := historyMintPolicyOrder(mints)
	if len(got) != 2 || got[0] != strings.Repeat("a", 56) || got[1] != strings.Repeat("b", 56) {
		t.Fatal(got)
	}
	stringsValue := historyMintStrings(mints)
	if stringsValue[strings.Repeat("a", 56)+"42"] != "-1" {
		t.Fatal("burn polarity lost", stringsValue)
	}
	for _, test := range []struct {
		slot         uint64
		milliseconds string
	}{{0, "1506203091000"}, {4492799, "1596059071000"}, {4492800, "1596059091000"}, {100000125, "1691566416000"}, {1 << 63, "9223372038446342099000"}, {math.MaxUint64, "18446744075301117906000"}} {
		if got := cnftSlotMilliseconds(&test.slot); got.String() != test.milliseconds {
			t.Fatal("historical Cardano slot conversion", test, got)
		}
	}
	if cnftSlotMilliseconds(nil) != nil {
		t.Fatal("missing historical bound invented")
	}
	if _, ok := cnftIndexedRedeemers(json.RawMessage(`{"01":"d87980"}`), 2, 2); ok {
		t.Fatal("noncanonical mint pointer accepted")
	}
	if _, ok := cnftIndexedRedeemers(json.RawMessage(`{"0":"zz"}`), 2, 2); ok {
		t.Fatal("malformed redeemer bytes accepted")
	}
	if _, ok := cnftIndexedRedeemers(json.RawMessage(`{"2":"d87980"}`), 2, 2); ok {
		t.Fatal("mint pointer outside policy order accepted")
	}
}

func TestHistoryTransactionRetainedIntervalCannotInventUnboundedEvidence(t *testing.T) {
	for _, raw := range []string{"", "null", `{"invalidBefore":null}`, `{"invalidAfter":null}`, `{"invalidAfter":"1"}`, `{"invalidAfter":1.5}`, `{"invalidAfter":-1}`, `{"invalidAfter":18446744073709551616}`, `{"invalidBefore":2,"invalidAfter":1}`, `{"invalidBefore":1,"invalidAfter":1}`, `{"future":1}`, `[]`} {
		if _, ok := cnftHistoricalInterval(json.RawMessage(raw)); ok {
			t.Fatal("malformed historical interval accepted", raw)
		}
	}
	for _, raw := range []string{`{}`, `{"invalidBefore":0}`, `{"invalidAfter":1}`, `{"invalidBefore":9007199254740993,"invalidAfter":9007199254740995}`, `{"invalidBefore":9223372036854775808,"invalidAfter":18446744073709551615}`} {
		if _, ok := cnftHistoricalInterval(json.RawMessage(raw)); !ok {
			t.Fatal("exact historical bounds lost", raw)
		}
	}
}

func TestHistoryTransactionUnsignedSlotPrecision(t *testing.T) {
	for _, value := range []string{"0", "9007199254740993", "9223372036854775808", "18446744073709551615"} {
		t.Run(value, func(t *testing.T) {
			_, interval, err := decodeHistoryValueEvidence(store.Document{
				"validityInterval": store.Document{"invalidAfter": json.Number(value)},
			}, nil)
			if err != nil || interval == nil || interval.InvalidAfter == nil {
				t.Fatal("ledger slot lost", interval, err)
			}
			raw, err := json.Marshal(interval)
			if err != nil || string(raw) != `{"invalidAfter":`+value+`}` {
				t.Fatal("retained slot precision changed", string(raw), err)
			}
			retained, ok := cnftHistoricalInterval(raw)
			if !ok || retained.InvalidAfter == nil || *retained.InvalidAfter != *interval.InvalidAfter {
				t.Fatal("retained slot round trip", retained, ok)
			}
		})
	}
	if got, ok := historySlot(uint64(math.MaxUint64)); !ok || got != math.MaxUint64 {
		t.Fatal("typed unsigned ledger slot rejected", got, ok)
	}
	for _, value := range []any{nil, true, "1", json.Number("+1"), json.Number("-1"), json.Number("1.0"), json.Number("1e1"), json.Number("18446744073709551616"), json.Number(strings.Repeat("9", 21)), -1, int64(-1), 0.5, float64(1 << 53), math.Inf(1), math.NaN()} {
		if got, ok := historySlot(value); ok {
			t.Fatal("malformed or imprecise slot accepted", value, got)
		}
	}
}
