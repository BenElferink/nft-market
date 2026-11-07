package indexer

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/fxamacker/cbor/v2"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/blake2b"
)

func TestCIP25DoesNotAttributeOtherTokenMetadata(t *testing.T) {
	p := strings.Repeat("ab", 28)
	for _, key := range []string{"Other", "SpaceBud#10", "spacebud10"} {
		root := store.Document{"721": store.Document{p: store.Document{key: store.Document{"name": "wrong", "image": "ipfs://wrong"}}}}
		if got := CIP25(root, p+hex.EncodeToString([]byte("SpaceBud10"))); len(got) != 0 {
			t.Fatal(key, got)
		}
	}
	// A CIP-67 label is part of a CIP-25 asset identity, even when display strips it.
	root := store.Document{"721": store.Document{p: store.Document{"SpaceBud10": store.Document{"name": "wrong"}}}}
	if got := CIP25(root, p+"000de140"+hex.EncodeToString([]byte("SpaceBud10"))); len(got) != 0 {
		t.Fatal(got)
	}
	root = store.Document{"721": store.Document{p: store.Document{"SpaceBud10": store.Document{"name": "right"}}}}
	if got := CIP25(root, p+hex.EncodeToString([]byte("SpaceBud10"))); got["name"] != "right" {
		t.Fatal(got)
	}
	// A v1 text key "41" belongs only to literal "41", never token "A".
	root = store.Document{"721": store.Document{p: store.Document{"41": store.Document{"name": "literal"}}}}
	if got := CIP25(root, p+"41"); len(got) != 0 {
		t.Fatal("hex text alias selected A", got)
	}
	if got := CIP25(root, p+"3431"); got["name"] != "literal" {
		t.Fatal(got)
	}
	// Declaring v2 cannot turn raw text policy/name keys into byte keys.
	mapOf(root["721"])["version"] = "2"
	if got := CIP25(root, p+"3431"); len(got) != 0 {
		t.Fatal("v2 accepted text keys", got)
	}
}

func cip68NestedDatum(t *testing.T, policy, name, title string) string {
	t.Helper()
	p, err := hex.DecodeString(policy)
	if err != nil {
		t.Fatal(err)
	}
	n, err := hex.DecodeString(name)
	if err != nil {
		t.Fatal(err)
	}
	data := map[any]any{cbor.ByteString("721"): map[any]any{
		cbor.ByteString(string(p)): map[any]any{
			cbor.ByteString(string(n)): map[any]any{cbor.ByteString("name"): []byte(title), cbor.ByteString("image"): []byte("ipfs://" + title)},
			cbor.ByteString("Other"):   map[any]any{cbor.ByteString("name"): []byte("wrong")},
		},
	}}
	b, err := cardano.Encode(cbor.Tag{Number: 121, Content: []any{data, uint64(4), cbor.Tag{Number: 121, Content: []any{}}}})
	if err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(b)
}

func TestCIP68NestedMetadataUsesRawPolicyAndUnlabelledName(t *testing.T) {
	p := strings.Repeat("ab", 28)
	for _, name := range []string{"", "41", "3431", "ff00"} {
		datum := cip68NestedDatum(t, p, name, "right")
		for _, label := range []string{"000643b0", "000de140", "0014df10", "001bc280"} {
			unit := p + label + name
			got, supported := cip68Metadata(datum, unit)
			if !supported || got["name"] != "right" || got["image"] != "https://gateway.pinata.cloud/ipfs/right" {
				t.Fatal(unit, got, supported)
			}
		}
		for _, unit := range []string{strings.Repeat("cd", 28) + "000de140" + name, p + "000de14042", ""} {
			if got, supported := cip68Metadata(datum, unit); supported || len(got) > 0 {
				t.Fatal(unit, got, supported)
			}
		}
	}
}

func TestCIP68RejectsUnsupportedConstructorAndVersion(t *testing.T) {
	for _, datum := range []any{
		cbor.Tag{Number: 122, Content: []any{store.Document{"name": "wrong"}, uint64(1)}},
		cbor.Tag{Number: 121, Content: []any{store.Document{"name": "wrong"}, uint64(0)}},
		cbor.Tag{Number: 121, Content: []any{store.Document{"name": "wrong"}, uint64(5)}},
		cbor.Tag{Number: 121, Content: []any{store.Document{"name": "wrong"}, uint64(4)}},
	} {
		b, err := cardano.Encode(datum)
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := cip68Metadata(hex.EncodeToString(b), ""); ok || len(got) > 0 {
			t.Fatal(got, ok)
		}
	}
	for _, version := range []uint64{1, 2, 3} {
		b, err := cardano.Encode(cbor.Tag{Number: 121, Content: []any{map[any]any{cbor.ByteString("name"): []byte("direct")}, version, cbor.Tag{Number: 121, Content: []any{}}}})
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := cip68Metadata(hex.EncodeToString(b), ""); !ok || got["name"] != "direct" {
			t.Fatal(version, got, ok)
		}
	}
}

func TestCIP68RejectsConstructorWrappedMetadataPayload(t *testing.T) {
	p := strings.Repeat("ab", 28)
	policy, _ := hex.DecodeString(p)
	unit := p + "000de14041"
	metadata := map[any]any{cbor.ByteString("name"): []byte("must-not-unwrap")}
	for _, tag := range []uint64{121, 122} {
		for _, nested := range []bool{false, true} {
			t.Run(fmt.Sprintf("constructor-%d/nested-%t", tag, nested), func(t *testing.T) {
				var payload any = cbor.Tag{Number: tag, Content: []any{metadata}}
				version := uint64(1)
				if nested {
					version = 4
					payload = map[any]any{cbor.ByteString("721"): map[any]any{
						cbor.ByteString(string(policy)): map[any]any{cbor.ByteString("A"): payload},
					}}
				}
				wire, err := cardano.Encode(cbor.Tag{Number: 121, Content: []any{payload, version, cbor.Tag{Number: 121, Content: []any{}}}})
				if err != nil {
					t.Fatal(err)
				}
				if got, supported := cip68Metadata(hex.EncodeToString(wire), unit); supported || len(got) != 0 {
					t.Fatal("wrapped metadata was authenticated", got, supported)
				}
			})
		}
	}
}

// Synthetic ledger fixtures verify local PostgreSQL projection, not a mainnet witness.
func TestHistoryCIP68NestedProjectionUpdateWitnessBurnAndAtomicity(t *testing.T) {
	for _, label := range []string{"000de140", "0014df10", "001bc280"} {
		t.Run(label, func(t *testing.T) {
			e := integrationEngine(t)
			installMetadataIndexFixture(t, e)
			ctx := context.Background()
			p := strings.Repeat("ab", 28)
			ref, user := p+"000643b0ff00", p+label+"ff00"
			hash := strings.Repeat("b", 64)
			first := cip68NestedDatum(t, p, "ff00", "first")
			raw := historyRawTx(hash, []any{}, []any{historyRawOutput(historyAddress(t, "1"), "2000000", ref, "1", first)}, store.Document{p: store.Document{ref[56:]: "1", user[56:]: "1"}})
			persistHistoryFixture(t, e, Block{Slot: 100, Transactions: []store.Document{raw}})
			check := func(title string, complete bool) {
				t.Helper()
				a, err := e.DB.Asset(ctx, user)
				if err != nil || a["name"] != title || a["complete"] != complete || a["quantity"] != "1" {
					t.Fatal(a, err)
				}
			}
			check("first", true)
			next := cip68NestedDatum(t, p, "ff00", "next")
			data, _ := hex.DecodeString(next)
			sum := blake2b.Sum256(data)
			datumHash := hex.EncodeToString(sum[:])
			output := historyRawOutput(historyAddress(t, "1"), "2000000", ref, "1", "")
			output["datumHash"] = datumHash
			delete(output, "datum")
			update := historyRawTx(strings.Repeat("c", 64), []any{store.Document{"transaction": store.Document{"id": hash}, "index": 0}}, []any{output}, nil)
			// The source and projected view share the SQL transaction. A failed batch cannot publish the update.
			rejected := errors.New("reject metadata batch")
			if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error {
				if err := e.persistHistoryBlock(ctx, tx, Block{Slot: 200, Transactions: []store.Document{update}}); err != nil {
					return err
				}
				return rejected
			}); !errors.Is(err, rejected) {
				t.Fatal(err)
			}
			check("first", true)
			persistHistoryFixture(t, e, Block{Slot: 200, Transactions: []store.Document{update}})
			// A hash-only reference is incomplete until an authenticated preimage arrives.
			check("ff00", false)
			witness := historyRawTx(strings.Repeat("d", 64), []any{}, []any{}, nil)
			witness["datums"] = store.Document{datumHash: next}
			persistHistoryFixture(t, e, Block{Slot: 201, Transactions: []store.Document{witness}})
			drainMetadataDatumFixtures(t, e)
			check("next", true)
			var retained string
			if err := e.DB.Pool.QueryRow(ctx, `SELECT cbor FROM chain_history_datums WHERE hash=$1`, datumHash).Scan(&retained); err != nil || retained != next {
				t.Fatal(retained, err)
			}
			burn := historyRawTx(strings.Repeat("e", 64), []any{}, []any{}, store.Document{p: store.Document{user[56:]: "-1"}})
			burn["metadata"] = store.Document{"labels": store.Document{"721": store.Document{"json": store.Document{p: store.Document{user[56:]: store.Document{"name": "spoofed-burn"}}}}}}
			persistHistoryFixture(t, e, Block{Slot: 300, Transactions: []store.Document{burn}})
			if a, err := e.DB.Asset(ctx, user); err != nil || a != nil {
				t.Fatal("burn retained public asset", a, err)
			}
		})
	}
}
