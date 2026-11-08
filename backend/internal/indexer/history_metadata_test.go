package indexer

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/fxamacker/cbor/v2"
	"os"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/store"
)

func capturedCIP25(t *testing.T) (Block, store.Document) {
	t.Helper()
	data, err := os.ReadFile("../../testdata/parity/mainnet-detailed-cip25.json")
	if err != nil {
		t.Fatal(err)
	}
	var raw store.Document
	d := json.NewDecoder(strings.NewReader(string(data)))
	d.UseNumber()
	if err = d.Decode(&raw); err != nil {
		t.Fatal(err)
	}
	b, err := ParseBlock(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, tx := range b.Transactions {
		if store.String(tx, "id") == "27872a221d85cd3923e36947b1b0125cce5bee50c140a0984f2657132cbf3fd0" {
			return b, tx
		}
	}
	t.Fatal("captured mint missing")
	return Block{}, nil
}
func TestHistoryCapturedDetailedCIP25(t *testing.T) {
	for _, form := range []string{"both", "detailed", "cbor"} {
		t.Run(form, func(t *testing.T) {
			b, raw := capturedCIP25(t)
			label := mapOf(mapOf(mapOf(raw["metadata"])["labels"])["721"])
			if form == "detailed" {
				delete(label, "cbor")
			}
			if form == "cbor" {
				delete(label, "json")
			}
			got, err := decodeHistoryTransaction(raw, b, "mainnet")
			if err != nil {
				t.Fatal(err)
			}
			if got.MetadataUnsupported || len(got.Mints) != 50 {
				t.Fatal(got.MetadataUnsupported, len(got.Mints))
			}
			for unit, quantity := range got.Mints {
				name, err := hex.DecodeString(unit[56:])
				if err != nil {
					t.Fatal(err)
				}
				want := strings.Replace(string(name), "DEADPXL", "DEADPXL#", 1)
				metadata := CIP25(got.Metadata, unit)
				if store.String(metadata, "name") != want || store.String(metadata, "image") == "" || quantity.String() != "1" {
					t.Fatalf("lost captured metadata %s: %v", unit, metadata)
				}
			}
		})
	}
}

func detailedMetadataTestValue(v any) any {
	switch x := v.(type) {
	case string:
		return store.Document{"string": x}
	case json.Number:
		return store.Document{"int": x}
	case []any:
		rows := []any{}
		for _, v := range x {
			rows = append(rows, detailedMetadataTestValue(v))
		}
		return store.Document{"list": rows}
	case map[string]any:
		rows := []any{}
		for k, v := range x {
			rows = append(rows, store.Document{"k": store.Document{"string": k}, "v": detailedMetadataTestValue(v)})
		}
		return store.Document{"map": rows}
	}
	return nil
}
func TestHistoryMetadataRepresentations(t *testing.T) {
	p := strings.Repeat("ab", 28)
	policy, _ := hex.DecodeString(p)
	display := store.Document{"name": "empty token", "description": []any{"a\x00", "b"}, "image": []any{"ipfs://", "example"}, "decimals": json.Number("18")}
	plain := store.Document{p: store.Document{"": display}}
	detailed := store.Document{"map": []any{store.Document{"k": store.Document{"bytes": p}, "v": store.Document{"map": []any{store.Document{"k": store.Document{"bytes": ""}, "v": detailedMetadataTestValue(display)}}}}}}
	// json.Number is a string-backed Go type; encode the equivalent ledger
	// integer explicitly so all representations preserve the same semantic type.
	cbordisplay := store.Document{}
	for key, value := range display {
		cbordisplay[key] = value
	}
	cbordisplay["decimals"] = uint64(18)
	wire, _ := cardano.Encode(map[any]any{cbor.ByteString(string(policy)): map[any]any{cbor.ByteString(""): cbordisplay}})
	var baseline string
	for i, label := range []store.Document{{"json": plain}, {"json": detailed}, {"cbor": hex.EncodeToString(wire)}, {"cbor": hex.EncodeToString(wire), "json": store.Document{"map": "bad"}}} {
		value, ok, err := historyLabelMetadata(label)
		got := string(store.JSON(CIP25(store.Document{"721": value}, p)))
		if err != nil || !ok || !strings.Contains(got, "empty token") {
			t.Fatal(i, got, ok, err)
		}
		if i == 0 {
			baseline = got
		} else if got != baseline {
			t.Fatal(i, got, baseline)
		}
	}
	for _, d := range []store.Document{{"bytes": ""}, {"bytes": "00ff"}, {"int": json.Number("18446744073709551615")}, {"int": json.Number("-18446744073709551616")}} {
		if _, ok, err := historyLabelMetadata(store.Document{"json": d}); err != nil || !ok {
			t.Fatal(d, ok, err)
		}
	}
}
func TestHistoryMetadataByteAssetIdentity(t *testing.T) {
	p := strings.Repeat("ab", 28)
	policy, _ := hex.DecodeString(p)
	typed := map[any]any{cbor.ByteString(string(policy)): map[any]any{cbor.ByteString("A"): store.Document{"name": "A"}, cbor.ByteString("41"): store.Document{"name": "41"}}}
	wire, _ := cardano.Encode(typed)
	pair := func(key, name string) any {
		return store.Document{"k": store.Document{"bytes": key}, "v": detailedMetadataTestValue(store.Document{"name": name})}
	}
	detailed := store.Document{"map": []any{store.Document{"k": store.Document{"bytes": p}, "v": store.Document{"map": []any{pair("41", "A"), pair("3431", "41")}}}}}
	for _, label := range []store.Document{{"cbor": hex.EncodeToString(wire)}, {"json": detailed}} {
		value, ok, err := historyLabelMetadata(label)
		if !ok || err != nil {
			t.Fatal(ok, err)
		}
		for name, want := range map[string]string{"41": "A", "3431": "41", "42": ""} {
			if got := store.String(CIP25(store.Document{"721": value}, p+name), "name"); got != want {
				t.Fatal(name, got, want)
			}
		}
	}
}
func TestHistoryMetadataShapeAndSizeBounds(t *testing.T) {
	nested := func(levels int, detailed bool) any {
		var v any = json.Number("1")
		if detailed {
			v = store.Document{"int": v}
		}
		for i := 0; i < levels; i++ {
			if detailed {
				v = store.Document{"list": []any{v}}
			} else {
				v = []any{v}
			}
		}
		return v
	}
	for _, detailed := range []bool{false, true} {
		for _, n := range []int{32, 33} {
			_, ok, err := historyLabelMetadata(store.Document{"json": nested(n, detailed)})
			if err != nil || ok != (n == 32) {
				t.Fatal(detailed, n, ok, err)
			}
		}
		for _, n := range []int{4096, 4097} {
			list := make([]any, n)
			for i := range list {
				list[i] = json.Number("1")
				if detailed {
					list[i] = store.Document{"int": list[i]}
				}
			}
			var value any = list
			if detailed {
				value = store.Document{"list": list}
			}
			_, ok, err := historyLabelMetadata(store.Document{"json": value})
			if err != nil || ok != (n == 4096) {
				t.Fatal(detailed, n, ok, err)
			}
		}
	}
	for _, n := range []int{99995, 99996} {
		value := strings.Repeat("x", n)
		wire, _ := cardano.Encode(value)
		for i, label := range []store.Document{{"json": value}, {"json": store.Document{"string": value}}, {"cbor": hex.EncodeToString(wire)}} {
			_, ok, err := historyLabelMetadata(label)
			if i == 2 && n == 99996 {
				if err == nil {
					t.Fatal("oversized wire accepted")
				}
				continue
			}
			if err != nil || ok != (n == 99995) {
				t.Fatal(i, n, ok, err)
			}
		}
	}
}
func TestHistoryMetadataMalformedDoesNotLoseLedgerSupply(t *testing.T) {
	pair := func(k any) any { return store.Document{"k": k, "v": store.Document{"string": "value"}} }
	cases := []any{
		store.Document{"int": json.Number("18446744073709551616")}, store.Document{"int": json.Number("-18446744073709551617")},
		store.Document{"int": json.Number("1e3")}, store.Document{"int": "1"}, store.Document{"int": 1.0}, store.Document{"int": json.Number("-0")},
		store.Document{"bytes": "0"}, store.Document{"bytes": "gg"}, store.Document{"string": 1}, store.Document{"list": nil},
		store.Document{"map": []any{pair(store.Document{"list": []any{}})}},
		store.Document{"map": []any{pair(store.Document{"int": json.Number("1")}), pair(store.Document{"string": "1"})}},
		store.Document{"map": []any{pair(store.Document{"bytes": "41"}), pair(store.Document{"string": "41"})}},
		store.Document{"map": []any{pair(store.Document{"string": "same"}), pair(store.Document{"string": "same"})}},
		store.Document{"map": []any{store.Document{"k": store.Document{"string": "key"}, "v": store.Document{"string": "value"}, "extra": true}}},
		store.Document{"map": []any{pair(store.Document{"string": "key", "int": json.Number("1")})}},
	}
	for i, value := range cases {
		raw := historyFixtureTransaction()
		raw["metadata"] = store.Document{"labels": store.Document{"721": store.Document{"json": value}}}
		got, err := decodeHistoryTransaction(raw, Block{}, "mainnet")
		if err != nil || !got.MetadataUnsupported || got.Mints[strings.Repeat("a", 56)+"01"].String() != "9007199254740993" {
			t.Fatal(i, got, err)
		}
	}
	for _, wire := range []string{"a201616161316162", "a2414161616234316162", "a26161616161616162"} {
		if _, ok, err := historyLabelMetadata(store.Document{"cbor": wire}); err != nil || ok {
			t.Fatal(wire, ok, err)
		}
	}
}
func TestHistoryCapturedCIP25PostgresProjection(t *testing.T) {
	e := integrationEngine(t)
	b, _ := capturedCIP25(t)
	persistHistoryFixture(t, e, b)
	var count int
	if err := e.DB.Pool.QueryRow(context.Background(), `SELECT count(*) FROM assets WHERE policy_id=$1 AND quantity='1' AND complete AND name LIKE 'DEADPXL#%' AND image LIKE 'https://gateway.pinata.cloud/ipfs/%'`, "0a3c905527ef7de685688edda978ba4b888e6a913f67c3bdc95d1a06").Scan(&count); err != nil || count != 50 {
		t.Fatal(count, err)
	}
}
