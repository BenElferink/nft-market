package indexer

import (
	"encoding/hex"
	"encoding/json"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/fxamacker/cbor/v2"
	"os"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/store"
)

func historyFixtureTransaction() store.Document {
	return store.Document{"id": strings.Repeat("b", 64), "spends": "inputs", "inputs": []any{}, "outputs": []any{}, "mint": store.Document{strings.Repeat("a", 56): store.Document{"01": json.Number("9007199254740993")}}}
}
func TestHistoryLedgerOutcome(t *testing.T) {
	tx := historyFixtureTransaction()
	b := Block{Slot: 100, Hash: strings.Repeat("c", 64)}
	decoded, err := decodeHistoryTransaction(tx, b, "mainnet")
	if err != nil || decoded.Mints[strings.Repeat("a", 56)+"01"].String() != "9007199254740993" {
		t.Fatalf("%v %v", decoded, err)
	}
	tx["spends"] = "collaterals"
	tx["collaterals"] = []any{}
	decoded, err = decodeHistoryTransaction(tx, b, "mainnet")
	if err != nil || len(decoded.Mints) != 0 {
		t.Fatalf("failed mint applied: %v %v", decoded, err)
	}
	mints, err := MintUnits(Block{Transactions: []store.Document{tx}})
	if err != nil || len(mints) != 0 {
		t.Fatal(mints, err)
	}
	delete(tx, "spends")
	if _, err = decodeHistoryTransaction(tx, b, "mainnet"); err == nil {
		t.Fatal("missing outcome accepted")
	}
}
func TestHistoryRedeemerCanonicalInputOrder(t *testing.T) {
	tx := historyFixtureTransaction()
	a, c := strings.Repeat("1", 64), strings.Repeat("2", 64)
	tx["inputs"] = []any{store.Document{"transaction": store.Document{"id": c}, "index": 3}, store.Document{"transaction": store.Document{"id": a}, "index": 2}, store.Document{"transaction": store.Document{"id": a}, "index": 1}}
	tx["redeemers"] = []any{store.Document{"validator": store.Document{"purpose": "spend", "index": 0}, "redeemer": "d87980"}}
	decoded, err := decodeHistoryTransaction(tx, Block{}, "mainnet")
	if err != nil || decoded.Inputs[0].Index != 1 || decoded.Inputs[0].TxHash != a || decoded.Redeemers[0] != "d87980" {
		t.Fatal(decoded, err)
	}
	tx["redeemers"] = []any{store.Document{"validator": store.Document{"purpose": "spend", "index": 3}, "redeemer": "d87980"}}
	if _, err = decodeHistoryTransaction(tx, Block{}, "mainnet"); err == nil {
		t.Fatal("out of range redeemer accepted")
	}
}
func TestHistoryRejectsTamperedWitnessDatum(t *testing.T) {
	tx := historyFixtureTransaction()
	tx["datums"] = store.Document{strings.Repeat("1", 64): "d87980"}
	if _, err := decodeHistoryTransaction(tx, Block{}, "mainnet"); err == nil {
		t.Fatal("tampered datum accepted")
	}
}
func TestHistoryMetadataLabels(t *testing.T) {
	tx := historyFixtureTransaction()
	p := strings.Repeat("a", 56)
	tx["metadata"] = store.Document{"labels": store.Document{"721": store.Document{"json": store.Document{p: store.Document{"\x01": store.Document{"name": "historical", "image": "https://example.com/a.png"}}}}}}
	decoded, err := decodeHistoryTransaction(tx, Block{}, "mainnet")
	if err != nil || store.String(CIP25(decoded.Metadata, p+"01"), "name") != "historical" {
		t.Fatal(decoded, err)
	}
}

func TestHistoryRealMainnetMaryBlock(t *testing.T) {
	bytes, err := os.ReadFile("../../testdata/parity/mainnet-mary-history.json")
	if err != nil {
		t.Fatal(err)
	}
	var raw store.Document
	d := json.NewDecoder(strings.NewReader(string(bytes)))
	d.UseNumber()
	if err = d.Decode(&raw); err != nil {
		t.Fatal(err)
	}
	b, err := ParseBlock(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, tx := range b.Transactions {
		if _, err = decodeHistoryTransaction(tx, b, "mainnet"); err != nil {
			t.Fatal(err)
		}
	}
}

func TestHistoryCIP25V2ByteKeys(t *testing.T) {
	tx := historyFixtureTransaction()
	p := strings.Repeat("ab", 28)
	policy, _ := hex.DecodeString(p)
	value := map[any]any{cbor.ByteString(string(policy)): map[any]any{cbor.ByteString("A"): map[any]any{"name": "binary keys", "image": "https://example.com/a.png"}}}
	bytes, err := cardano.Encode(value)
	if err != nil {
		t.Fatal(err)
	}
	tx["metadata"] = store.Document{"labels": store.Document{"721": store.Document{"cbor": hex.EncodeToString(bytes)}}}
	decoded, err := decodeHistoryTransaction(tx, Block{}, "mainnet")
	if err != nil || store.String(CIP25(decoded.Metadata, p+"41"), "name") != "binary keys" {
		t.Fatal(decoded, err)
	}
}

func TestHistoryOmittedOutputs(t *testing.T) {
	for _, outcome := range []string{"inputs", "collaterals"} {
		t.Run(outcome, func(t *testing.T) {
			raw := historyFixtureTransaction()
			raw["spends"] = outcome
			raw["collaterals"] = []any{}
			raw["inputs"] = []any{store.Document{"transaction": store.Document{"id": strings.Repeat("1", 64)}, "index": 0}}
			raw["redeemers"] = []any{store.Document{"validator": store.Document{"purpose": "spend", "index": 0}, "redeemer": "d87980"}}
			delete(raw, "outputs")
			if outcome == "collaterals" {
				raw["collateralReturn"] = historyRawOutput(historyAddress(t, "2"), "3000000", "", "", "")
			}
			got, err := decodeHistoryTransaction(raw, Block{}, "mainnet")
			if err != nil {
				t.Fatal(err)
			}
			raw["outputs"] = []any{}
			explicit, err := decodeHistoryTransaction(raw, Block{}, "mainnet")
			if err != nil || string(store.JSON(got)) != string(store.JSON(explicit)) {
				t.Fatal(got, explicit, err)
			}
			if outcome == "inputs" && (len(got.Outputs) != 0 || got.Mints[strings.Repeat("a", 56)+"01"].String() != "9007199254740993" || len(got.Inputs) != 1 || got.Redeemers[0] != "d87980") {
				t.Fatal(got)
			}
			if outcome == "collaterals" && (len(got.Outputs) != 1 || got.Outputs[0].Index != 0 || len(got.Mints) != 0 || len(got.Redeemers) != 0) {
				t.Fatal(got)
			}
		})
	}
	for _, invalid := range []any{nil, "", 0, store.Document{}, make([]any, 65536), []any{store.Document{}}} {
		raw := historyFixtureTransaction()
		raw["outputs"] = invalid
		if _, err := decodeHistoryTransaction(raw, Block{}, "mainnet"); err == nil {
			t.Fatalf("invalid outputs accepted: %T", invalid)
		}
	}
}

func TestHistoryRealMainnetOmittedOutputs(t *testing.T) {
	bytes, err := os.ReadFile("../../testdata/parity/mainnet-mary-empty-outputs.json")
	if err != nil {
		t.Fatal(err)
	}
	var raw store.Document
	d := json.NewDecoder(strings.NewReader(string(bytes)))
	d.UseNumber()
	if err = d.Decode(&raw); err != nil {
		t.Fatal(err)
	}
	b, err := ParseBlock(raw)
	if err != nil {
		t.Fatal(err)
	}
	if b.Height != 5447327 || b.Slot != 23895800 {
		t.Fatal(b)
	}
	absent := 0
	for _, tx := range b.Transactions {
		decoded, err := decodeHistoryTransaction(tx, b, "mainnet")
		if err != nil {
			t.Fatal(err)
		}
		if _, present := tx["outputs"]; !present {
			absent++
			if len(decoded.Outputs) != 0 || len(decoded.Inputs) != 1 || len(decoded.Mints) != 0 {
				t.Fatal(decoded)
			}
		}
	}
	if absent != 1 {
		t.Fatal(absent)
	}
}
