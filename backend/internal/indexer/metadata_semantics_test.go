package indexer

import (
	"encoding/hex"
	"encoding/json"
	"math"
	"math/big"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/fxamacker/cbor/v2"
)

func TestMetadataGeneralSemanticTreeAndDeterministicTraits(t *testing.T) {
	raw := store.Document{
		"name": []any{"Space", "Bud"}, "description": []any{"A ", "bud"}, "image": []any{"ipfs://", "art"},
		"type": "Alien", "traits": []any{"Hat", "Jet", "Hat"},
		"properties": store.Document{"number": json.Number("9007199254740993"), "active": false, "colors": []any{"Red", "Blue"}, "a.b": store.Document{"x[y]": "literal"}},
		"attributes": []any{store.Document{"trait_type": "Level", "value": json.Number("12")}, store.Document{"key": "Color", "value": []any{"Dark", " blue"}}},
		"nothing":    nil, "empty": []any{}, "metadata": store.Document{"nested": "publisher"},
		"unit": "spoof", "quantity": "999", "chain": "evil", "owner": "fake",
	}
	before := string(store.JSON(raw))
	got := Metadata(raw)
	if !reflect.DeepEqual(got["metadata"], raw) {
		t.Fatalf("semantic values/types changed: %s", store.JSON(got))
	}
	if string(store.JSON(raw)) != before {
		t.Fatal("publisher input mutated")
	}
	for _, key := range []string{"unit", "quantity", "chain", "owner", "type", "properties"} {
		if _, present := got[key]; present {
			t.Fatalf("publisher field escaped semantic namespace: %s", key)
		}
	}
	if got["name"] != "SpaceBud" || got["description"] != "A bud" || got["image"] != "https://gateway.pinata.cloud/ipfs/art" {
		t.Fatal(got)
	}
	want := []store.Document{
		{"trait": "Color", "value": " blue"}, {"trait": "Color", "value": "Dark"}, {"trait": "Level", "value": "12"},
		{"trait": "chain", "value": "evil"}, {"trait": "metadata.nested", "value": "publisher"}, {"trait": "owner", "value": "fake"},
		{"trait": "properties.a\\.b.x\\[y\\]", "value": "literal"}, {"trait": "properties.active", "value": "false"},
		{"trait": "properties.colors", "value": "Blue"}, {"trait": "properties.colors", "value": "Red"}, {"trait": "properties.number", "value": "9007199254740993"},
		{"trait": "quantity", "value": "999"}, {"trait": "traits", "value": "Hat"}, {"trait": "traits", "value": "Jet"}, {"trait": "type", "value": "Alien"}, {"trait": "unit", "value": "spoof"},
	}
	if !reflect.DeepEqual(got["traits"], want) {
		t.Fatalf("traits got %s want %s", store.JSON(got["traits"]), store.JSON(want))
	}
	for i := 0; i < 20; i++ {
		if string(store.JSON(Metadata(raw))) != string(store.JSON(got)) {
			t.Fatal("nondeterministic metadata")
		}
	}
	// A known empty snapshot differs from missing metadata and clears old facets.
	empty := Metadata(store.Document{})
	if !reflect.DeepEqual(empty["metadata"], store.Document{}) || !reflect.DeepEqual(empty["traits"], []store.Document{}) || len(Metadata(nil)) != 0 {
		t.Fatal(empty)
	}
}

func TestMetadataCIP25SemanticV1V2Identity(t *testing.T) {
	policy := strings.Repeat("ab", 28)
	p, _ := hex.DecodeString(policy)
	raw := store.Document{"name": "Bud", "type": "Alien", "traits": []any{"Hat", "Jet"}, "properties": store.Document{"level": uint64(9007199254740993)}}
	for _, version := range []int{1, 2} {
		var value any = store.Document{policy: store.Document{"Bud": raw}, "version": "1.0"}
		if version == 2 {
			value = map[any]any{cbor.ByteString(string(p)): map[any]any{cbor.ByteString("Bud"): raw}, "version": "2"}
		}
		wire, err := cardano.Encode(value)
		if err != nil {
			t.Fatal(err)
		}
		original := hex.EncodeToString(wire)
		label, supported, err := historyLabelMetadata(store.Document{"cbor": original})
		if err != nil || !supported {
			t.Fatal(err, supported)
		}
		got := CIP25(store.Document{"721": label}, policy+hex.EncodeToString([]byte("Bud")))
		tree := mapOf(got["metadata"])
		if tree["type"] != "Alien" || !reflect.DeepEqual(tree["traits"], []any{"Hat", "Jet"}) || mapOf(tree["properties"])["level"] != json.Number("9007199254740993") {
			t.Fatalf("v%d: %s", version, store.JSON(got))
		}
		if len(got["traits"].([]store.Document)) != 4 {
			t.Fatal(got)
		}
		if hex.EncodeToString(wire) != original {
			t.Fatal("original CBOR changed")
		}
		if other := CIP25(store.Document{"721": label}, policy+hex.EncodeToString([]byte("Other"))); len(other) != 0 {
			t.Fatal("wrong asset selected", other)
		}
	}
}

func TestMetadataCIP68SemanticTypesAndNestedConstructors(t *testing.T) {
	data := map[any]any{
		cbor.ByteString("name"): []byte("Bud"), cbor.ByteString("type"): []byte("Alien"),
		cbor.ByteString("large"):      new(big.Int).Lsh(big.NewInt(1), 100),
		cbor.ByteString("traits"):     []any{[]byte("Hat"), []byte("Jet")},
		cbor.ByteString("properties"): map[any]any{cbor.ByteString("level"): uint64(9007199254740993), cbor.ByteString("tagged"): cbor.Tag{Number: 122, Content: []any{[]byte("x"), uint64(7)}}},
	}
	for _, nested := range []bool{false, true} {
		var payload any = data
		version := uint64(1)
		policy := strings.Repeat("ab", 28)
		p, _ := hex.DecodeString(policy)
		if nested {
			version = 4
			payload = map[any]any{cbor.ByteString("721"): map[any]any{cbor.ByteString(string(p)): map[any]any{cbor.ByteString("Bud"): data}}}
		}
		wire, err := cardano.Encode(cbor.Tag{Number: 121, Content: []any{payload, version, cbor.Tag{Number: 121, Content: []any{}}}})
		if err != nil {
			t.Fatal(err)
		}
		raw := hex.EncodeToString(wire)
		got, supported := cip68Metadata(raw, policy+"000de140"+hex.EncodeToString([]byte("Bud")))
		if !supported {
			t.Fatal("semantic datum unsupported", got)
		}
		tree := mapOf(got["metadata"])
		props := mapOf(tree["properties"])
		if tree["type"] != "Alien" || !reflect.DeepEqual(tree["traits"], []any{"Hat", "Jet"}) || props["level"] != json.Number("9007199254740993") {
			t.Fatal(got)
		}
		if tree["large"] != json.Number("1267650600228229401496703205376") {
			t.Fatal("large Plutus integer rounded", tree["large"])
		}
		if !reflect.DeepEqual(props["tagged"], store.Document{"constructor": json.Number("1"), "fields": []any{"x", json.Number("7")}}) {
			t.Fatal("constructor meaning lost", props)
		}
		if hex.EncodeToString(wire) != raw {
			t.Fatal("original CBOR changed")
		}
	}
}

func TestMetadataSemanticRejectsUntrustedAndOversizeValues(t *testing.T) {
	cycle := store.Document{}
	cycle["self"] = cycle
	deep := any("leaf")
	for i := 0; i < 33; i++ {
		deep = []any{deep}
	}
	collision := store.Document{"a\x00": "one", "a�": "two"}
	cases := []any{math.NaN(), math.Inf(1), func() {}, json.Number(""), json.Number("bad"), json.Number("1e999999"), json.Number("1e-99999"), strings.Repeat("x", 100001), make([]any, 4097), deep, cycle, collision}
	for i, value := range cases {
		got := Metadata(store.Document{"name": "still invalid", "custom": value})
		if !reflect.DeepEqual(got, store.Document{"complete": false}) {
			t.Fatalf("case%d accepted invalid semantic value", i)
		}
		if _, supported := cip68Metadata(map[any]any{cbor.ByteString("custom"): value}, ""); supported {
			t.Fatalf("case%d supported invalid datum", i)
		}
	}
	// A rendered key collision must not silently pick a random map entry.
	if _, ok := metadataSemanticTree(map[any]any{cbor.ByteString("a"): "bytes", "a": "text"}); ok {
		t.Fatal("colliding keys accepted")
	}
	nul := Metadata(store.Document{"name": "a\x00b", "custom": []any{"c\x00d", nil, true, json.Number("1.25")}})
	if strings.Contains(string(store.JSON(nul)), `\u0000`) || mapOf(nul["metadata"])["name"] != "a�b" {
		t.Fatal(nul)
	}
}

func TestMetadataMergeSemanticSourceFallback(t *testing.T) {
	current := Metadata(store.Document{"name": "current", "type": "Alien", "traits": []any{"Hat"}, "properties": store.Document{"color": "Red", "nil": nil}})
	incoming := Metadata(store.Document{"name": "incoming", "image": "ipfs://art", "traits": []any{"Jet"}, "properties": store.Document{"color": "Blue", "nil": "fallback", "rarity": json.Number("3")}})
	before := string(store.JSON(current)) + string(store.JSON(incoming))
	got := MergeMetadata(current, incoming)
	tree := mapOf(got["metadata"])
	if got["name"] != "current" || got["image"] != "https://gateway.pinata.cloud/ipfs/art" || !reflect.DeepEqual(tree["traits"], []any{"Hat"}) || !reflect.DeepEqual(tree["properties"], store.Document{"color": "Red", "nil": nil, "rarity": json.Number("3")}) {
		t.Fatal(got)
	}
	expectedTraits, valid := metadataTraits(tree)
	if !valid || !reflect.DeepEqual(got["traits"], expectedTraits) {
		t.Fatal("traits do not describe merged semantic tree", got)
	}
	if before != string(store.JSON(current))+string(store.JSON(incoming)) {
		t.Fatal("merge mutated source")
	}
	legacy := MergeMetadata(store.Document{"traits": []store.Document{{"trait": "legacy", "value": "kept"}}}, incoming)
	if !reflect.DeepEqual(legacy["traits"], []store.Document{{"trait": "legacy", "value": "kept"}}) {
		t.Fatal("legacy projection lost", legacy)
	}
}

func TestMetadataTraitProjectionBudgetAndPathIdentity(t *testing.T) {
	values := make([]any, 100)
	for i := range values {
		values[i] = json.Number(strconv.Itoa(i))
	}
	raw := store.Document{strings.Repeat("long", 500): values}
	got := Metadata(raw)
	if got["complete"] != false || !reflect.DeepEqual(got["metadata"], raw) || !reflect.DeepEqual(got["traits"], []store.Document{}) {
		t.Fatal("trait amplification was not bounded")
	}
	got = Metadata(store.Document{"a.b": "literal", "a": store.Document{"b": "nested"}, "objects": []any{store.Document{"x": "first"}, store.Document{"x": "second"}}})
	want := []store.Document{{"trait": "a.b", "value": "nested"}, {"trait": "a\\.b", "value": "literal"}, {"trait": "objects[0].x", "value": "first"}, {"trait": "objects[1].x", "value": "second"}}
	if !reflect.DeepEqual(got["traits"], want) {
		t.Fatalf("ambiguous path identity: %s", store.JSON(got))
	}
	large := strings.Repeat("x", 60000)
	got = MergeMetadata(Metadata(store.Document{"left": large}), Metadata(store.Document{"right": large}))
	if got["complete"] != false || got["metadata"] != nil {
		t.Fatal("merged sources exceeded semantic envelope")
	}
}

func TestMetadataLegacyLabelZeroRetainsCustomAssetFields(t *testing.T) {
	p := strings.Repeat("ab", 28)
	asset := store.Document{"ipfs": "art", "longDescription": "legacy", "type": "Alien", "traits": []any{"Hat", "Jet"}, "custom": store.Document{"level": json.Number("7")}}
	got := CIP25(store.Document{"0": store.Document{"policyId": p, "tokens": store.Document{"Bud": "Bud"}, "asset": asset}}, p+hex.EncodeToString([]byte("Bud")))
	if unrelated := CIP25(store.Document{"0": store.Document{"asset": store.Document{"custom": math.NaN()}}}, p+hex.EncodeToString([]byte("Bud"))); len(unrelated) != 0 {
		t.Fatal("unattributed label0 affected asset", unrelated)
	}
	if !reflect.DeepEqual(got["metadata"], asset) || got["name"] != "Bud" || got["image"] != "https://gateway.pinata.cloud/ipfs/art" || len(got["traits"].([]store.Document)) != 4 {
		t.Fatal(got)
	}
}

func TestMetadataPublisherCannotReplaceIdentityOrCompleteness(t *testing.T) {
	fields := store.Document{"unit": "wrong", "policyId": "wrong", "quantity": "999", "chain": "wrong", "owner": "wrong", "address": "wrong", "stakeAddress": "wrong", "complete": false, "createdAtSlot": json.Number("42")}
	got := Metadata(fields)
	for key := range fields {
		if _, present := got[key]; present {
			t.Fatal("publisher identity escaped namespace", key)
		}
	}
	if !reflect.DeepEqual(got["metadata"], fields) {
		t.Fatal("publisher fields not retained")
	}
}
