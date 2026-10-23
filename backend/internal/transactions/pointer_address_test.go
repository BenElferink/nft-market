package transactions

import (
	"math/big"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/blinklabs-io/gouroboros/ledger/common"
)

func TestOutputMinimumUsesOriginalPointerBytes(t *testing.T) {
	address := "addr1gyg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3zyg3zyvqszqgqqyqsqqgpqqqq5ksj9"
	minimum, err := outputMinimum(address, big.NewInt(1), nil, nil, "4310")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := cardano.PaymentAddressBytes(address)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := cardano.Encode([]any{raw, minimum.Uint64()})
	if err != nil {
		t.Fatal(err)
	}
	expected := big.NewInt(int64(4310 * (160 + len(wire))))
	if minimum.Cmp(expected) != 0 {
		t.Fatalf("padded pointer minimum lost wire bytes: %s != %s", minimum, expected)
	}
	a, err := common.NewAddress(address)
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := outputMinimum(a.String(), big.NewInt(1), nil, nil, "4310")
	if err != nil || new(big.Int).Sub(minimum, canonical).Cmp(big.NewInt(8*4310)) != 0 {
		t.Fatal("padded minimum must fund all eight additional address bytes", err)
	}
}
