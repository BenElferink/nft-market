package cardano

import (
	"encoding/hex"
	"math/big"
	"strings"
	"testing"

	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
)

func TestGeneralPlutusConstructorSemanticReadPreservesAuthenticatedWire(t *testing.T) {
	for _, raw := range []string{"d86682008101", "d8669b0000000000000002009b000000000000000101", "d8669f18009f01ffff"} {
		original, err := hex.DecodeString(raw)
		if err != nil {
			t.Fatal(err)
		}
		before := blake2b.Sum256(original)
		value, err := Datum(raw)
		if err != nil {
			t.Fatal(err)
		}
		index, fields, ok := Constr(value)
		if !ok || index != 0 || len(fields) != 1 || integer(fields[0]).Cmp(big.NewInt(1)) != 0 {
			t.Fatal("general constructor semantics lost", raw)
		}
		if after := blake2b.Sum256(original); after != before || hex.EncodeToString(original) != raw {
			t.Fatal("semantic read changed wire")
		}
	}
	for _, index := range []uint64{0, 6, 7, 127, 128, ^uint64(0)} {
		actual, fields, ok := Constr(cbor.Tag{Number: 102, Content: []any{index, []any{}}})
		if !ok || actual != index || len(fields) != 0 {
			t.Fatal("uint64 alternative rejected", index)
		}
	}
}

func TestGeneralPlutusConstructorRejectsMalformedShapeOrAlternative(t *testing.T) {
	overflow := new(big.Int).Lsh(big.NewInt(1), 64)
	for _, value := range []any{
		uint64(0), cbor.Tag{Number: 102, Content: []any{}},
		cbor.Tag{Number: 102, Content: []any{uint64(0)}},
		cbor.Tag{Number: 102, Content: []any{uint64(0), []any{}, uint64(0)}},
		cbor.Tag{Number: 102, Content: []any{int64(-1), []any{}}},
		cbor.Tag{Number: 102, Content: []any{overflow, []any{}}},
		cbor.Tag{Number: 102, Content: []any{"0", []any{}}},
		cbor.Tag{Number: 102, Content: []any{uint64(0), uint64(0)}},
		cbor.Tag{Number: 128, Content: []any{uint64(0), []any{}}},
	} {
		if _, _, ok := Constr(value); ok {
			t.Fatal("malformed constructor accepted", value)
		}
	}
}

func TestJPGV2GenericConstructorContainer8UsesOriginalDatumHash(t *testing.T) {
	u := foreignFixture(t, "v2")
	original, err := Datum(u.Datum)
	if err != nil {
		t.Fatal(err)
	}
	_, fields, ok := Constr(original)
	if !ok {
		t.Fatal("missing fixture constructor")
	}
	inner, err := Encode(fields)
	if err != nil {
		t.Fatal(err)
	}
	// Only the generic constructor envelope uses an eight-byte array length.
	raw := "d8669b000000000000000200" + hex.EncodeToString(inner)
	preimage, _ := hex.DecodeString(raw)
	hash := blake2b.Sum256(preimage)
	u.Datum, u.DatumType, u.DatumHash = raw, "hash", hex.EncodeToString(hash[:])
	order, err := DecodeForeignOrder(u, "mainnet")
	if err != nil || order.Owner != strings.Repeat("11", 28) || order.Price.String() != "100000000" {
		t.Fatal("authenticated JPG constructor decode failed", err)
	}
	if u.Datum != raw || u.DatumHash != hex.EncodeToString(hash[:]) {
		t.Fatal("source preimage changed")
	}
	// A semantic short-tag replacement has a different authenticated preimage.
	u.Datum = foreignFixture(t, "v2").Datum
	if _, err = DecodeForeignOrder(u, "mainnet"); err == nil {
		t.Fatal("normalized preimage accepted under original datum hash")
	}
}
