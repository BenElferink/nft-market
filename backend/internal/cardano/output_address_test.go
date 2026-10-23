package cardano

import (
	"bytes"
	"encoding/hex"
	"math/big"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/babbage"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/shelley"
)

type outputAddressWire struct {
	common.TransactionOutput
	wire []byte
}

func (o outputAddressWire) Cbor() []byte { return o.wire }

func TestOutputAddressPreservesPointerWire(t *testing.T) {
	raw, _ := hex.DecodeString("41" + "11111111111111111111111111111111111111111111111111111111" + "8080808000808000808000")
	expected, err := paymentAddressString(raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, envelope := range []any{[]any{raw, uint64(2_000_000)}, []any{raw, uint64(2_000_000), make([]byte, 32)}, map[uint64]any{0: raw, 1: uint64(2_000_000)}} {
		wire, err := Encode(envelope)
		if err != nil {
			t.Fatal(err)
		}
		out, err := babbage.NewBabbageTransactionOutputFromCbor(wire)
		if err != nil {
			t.Fatal(err)
		}
		got, err := OutputAddress(out)
		if err != nil || got != expected || got == out.Address().String() {
			t.Fatalf("original address lost: %q, %v", got, err)
		}
		decoded, err := PaymentAddressBytes(got)
		if err != nil || !bytes.Equal(decoded, raw) {
			t.Fatalf("original bytes lost: %x, %v", decoded, err)
		}
		canonical, err := PaymentAddressBytes(out.Address().String())
		if err != nil || bytes.Equal(decoded, canonical) {
			t.Fatal("different raw pointer spellings must remain distinct", err)
		}
		for _, malformed := range [][]byte{{0x80}, {0xa0}, {0xf6}, {0x82, 0xf6, 0x00}, {0xa1, 0x00, 0x40}, {0xa3, 0x00, 0x40, 0x00, 0x40, 0x01, 0x00}} {
			if _, err := OutputAddress(outputAddressWire{out, malformed}); err == nil {
				t.Fatalf("malformed original output fell back to normalized address: %x", malformed)
			}
		}
	}
	a, err := common.NewAddress(expected)
	if err != nil {
		t.Fatal(err)
	}
	constructed := &shelley.ShelleyTransactionOutput{OutputAddress: a, OutputAmount: 2_000_000}
	if got, err := OutputAddress(constructed); err != nil || got != a.String() {
		t.Fatal("constructed fixture compatibility lost", got, err)
	}
}

func TestJPGValueAskMinimumUsesOriginalPointerBytes(t *testing.T) {
	raw, _ := hex.DecodeString("41" + "11111111111111111111111111111111111111111111111111111111" + "8080808000808000808000")
	address, err := paymentAddressString(raw)
	if err != nil {
		t.Fatal(err)
	}
	rate := big.NewInt(4310)
	minimum, err := jpgValueAskMinimum(JPGValuePayout{Address: address, Lovelace: big.NewInt(1)}, rate)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := Encode([]any{raw, minimum.Uint64()})
	if err != nil {
		t.Fatal(err)
	}
	expected := new(big.Int).Mul(rate, big.NewInt(int64(160+len(wire))))
	if minimum.Cmp(expected) != 0 {
		t.Fatalf("minimum uses normalized pointer bytes: %s != %s", minimum, expected)
	}
	a, err := common.NewAddress(address)
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := jpgValueAskMinimum(JPGValuePayout{Address: a.String(), Lovelace: big.NewInt(1)}, rate)
	if err != nil || minimum.Cmp(canonical) <= 0 {
		t.Fatal("padded pointer requires its actual larger output minimum", err)
	}
	for _, invalid := range []string{address + "q", "", "addr1invalid"} {
		if _, err := PaymentAddressBytes(invalid); err == nil {
			t.Fatal("invalid raw address accepted", invalid)
		}
	}
}
