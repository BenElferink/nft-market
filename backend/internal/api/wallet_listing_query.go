package api

import (
	"strings"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/blinklabs-io/gouroboros/ledger/common"
)

// These public discovery hints do not establish wallet ownership or signing
// authority. Derive the enterprise projection and owner key from validated
// payment addresses rather than accepting caller-supplied keys.
func walletListingAddresses(values []string, network string) ([]string, []string, error) {
	addresses, keys := []string{}, []string{}
	if len(values) == 0 {
		return addresses, keys, nil
	}
	if len(values) != 1 || len(values[0]) > 40000 {
		return nil, nil, invalid("Invalid wallet payment-address lookup.")
	}
	rows := strings.Split(values[0], ",")
	if len(rows) > 200 {
		return nil, nil, invalid("Wallet lookup accepts at most 200 payment addresses.")
	}
	seenAddresses, seenKeys := map[string]bool{}, map[string]bool{}
	for _, raw := range rows {
		if len(raw) == 0 || len(raw) > 200 || raw != strings.TrimSpace(raw) {
			return nil, nil, invalid("Invalid wallet payment address.")
		}
		a, err := cardano.Address(raw, network, true)
		// Shelley key-payment base, pointer and enterprise forms only. Reward
		// addresses can contain key payloads but cannot identify a payment key.
		if err != nil || a.String() != strings.ToLower(raw) || common.CheckAddressPointerInRange(a) != nil || (a.Type() != common.AddressTypeKeyKey && a.Type() != common.AddressTypeKeyScript && a.Type() != common.AddressTypeKeyPointer && a.Type() != common.AddressTypeKeyNone) {
			return nil, nil, invalid("Invalid wallet payment address or network.")
		}
		enterprise := cardano.Enterprise(a.String())
		if enterprise == "" {
			return nil, nil, invalid("Invalid wallet payment address.")
		}
		for _, address := range []string{a.String(), enterprise} {
			if !seenAddresses[address] {
				seenAddresses[address] = true
				addresses = append(addresses, address)
			}
		}
		key := a.PaymentKeyHash().String()
		if !seenKeys[key] {
			seenKeys[key] = true
			keys = append(keys, key)
		}
	}
	return addresses, keys, nil
}
