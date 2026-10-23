package api

import (
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/blinklabs-io/gouroboros/ledger/common"
)

func TestWalletListingAddressHintsDeriveOnlyValidatedPaymentKeys(t *testing.T) {
	payment, stake := strings.Repeat("11", 28), strings.Repeat("22", 28)
	base, _ := cardano.FromKeys(payment, stake, "mainnet")
	enterprise, _ := cardano.FromKeys(payment, "", "mainnet")
	raw := append([]byte{0x41}, make([]byte, 28)...)
	for i := 1; i < 29; i++ {
		raw[i] = 0x11
	}
	raw = append(raw, 1, 2, 3)
	pointer, err := common.NewAddressFromBytes(raw)
	if err != nil {
		t.Fatal(err)
	}
	addresses, keys, err := walletListingAddresses([]string{strings.Join([]string{base, enterprise, pointer.String(), base}, ",")}, "mainnet")
	if err != nil || strings.Join(addresses, ",") != strings.Join([]string{base, enterprise, pointer.String()}, ",") || len(keys) != 1 || keys[0] != payment {
		t.Fatalf("incorrect public key projection: %v %v %v", addresses, keys, err)
	}
	if a, k, e := walletListingAddresses(nil, "mainnet"); e != nil || len(a) != 0 || len(k) != 0 {
		t.Fatal("optional hints changed original query", a, k, e)
	}
	testnet, _ := cardano.FromKeys(payment, stake, "preprod")
	script, _ := common.NewAddressFromParts(common.AddressTypeScriptNone, 1, make([]byte, 28), nil)
	cases := [][]string{{""}, {"bad"}, {cardano.Stake(base)}, {script.String()}, {testnet}, {" " + base}, {base, enterprise}, {strings.Repeat(base+",", 200) + base}, {strings.Repeat("x", 40001)}}
	for _, values := range cases {
		if a, k, e := walletListingAddresses(values, "mainnet"); e == nil || a != nil || k != nil {
			t.Fatalf("invalid hints accepted: count=%d error=%v", len(values), e)
		}
	}
	if _, _, err := walletListingAddresses([]string{strings.Repeat(base+",", 199) + base}, "mainnet"); err != nil {
		t.Fatal("bounded 200 addresses rejected", err)
	}
}
