package cardano

import (
	"bytes"
	"encoding/hex"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/fxamacker/cbor/v2"
)

func TestAggroMarketAdmissionBindsEscrowAndScriptRole(t *testing.T) {
	r := &config.Release{Network: "mainnet", Scripts: map[string]config.Script{"ask": {Address: "fixture-ask"}, "bid": {Address: "fixture-bid"}, "registry": {Address: "fixture-registry"}}}
	for _, collection := range []bool{false, true} {
		for _, base := range []bool{false, true} {
			target := cbor.Tag{Number: 121, Content: []any{bytes.Repeat([]byte{0xaa}, 28), []byte{0x41}}}
			if collection {
				target = cbor.Tag{Number: 122, Content: []any{bytes.Repeat([]byte{0xaa}, 28)}}
			}
			stake := cbor.Tag{Number: 122, Content: []any{}}
			if base {
				stake = cbor.Tag{Number: 121, Content: []any{bytes.Repeat([]byte{0x22}, 28)}}
			}
			datum := encoded(t, cbor.Tag{Number: 121, Content: []any{bytes.Repeat([]byte{0x11}, 28), uint64(70000000), target, stake}})
			valid := UTxO{Address: r.Scripts["bid"].Address, Lovelace: "70000000", Datum: hex.EncodeToString(datum), DatumType: "inline"}
			listing, offer, err := DecodeMarket("aggro", valid, "mainnet", r)
			if err != nil || listing != nil || offer["amountLovelace"] != "70000000" {
				t.Fatalf("valid collection=%v base=%v: %v %v", collection, base, offer, err)
			}
			for _, invalid := range []string{"underfunded", "overfunded", "token", "zero-token", "ask-script", "registry-script", "foreign-script", "empty-address", "hash-datum", "missing-form", "negative", "zero", "fraction", "plus", "not-a-number", "missing-release", "wrong-network"} {
				t.Run(invalid, func(t *testing.T) {
					u, release := valid, r
					switch invalid {
					case "underfunded":
						u.Lovelace = "2000000"
					case "overfunded":
						u.Lovelace = "70000001"
					case "token":
						u.Assets = []Asset{{Unit: "unexpected", Quantity: "1"}}
					case "zero-token":
						u.Assets = []Asset{{Unit: "unexpected", Quantity: "0"}}
					case "ask-script":
						u.Address = r.Scripts["ask"].Address
					case "registry-script":
						u.Address = r.Scripts["registry"].Address
					case "foreign-script":
						u.Address = "foreign"
					case "empty-address":
						u.Address = ""
					case "hash-datum":
						u.DatumType = "hash"
					case "missing-form":
						u.DatumType = ""
					case "negative":
						u.Lovelace = "-70000000"
					case "zero":
						u.Lovelace = "0"
					case "fraction":
						u.Lovelace = "70000000.0"
					case "plus":
						u.Lovelace = "+70000000"
					case "not-a-number":
						u.Lovelace = ""
					case "missing-release":
						release = nil
					case "wrong-network":
						copy := *r
						copy.Network = "preview"
						release = &copy
					}
					l, o, err := DecodeMarket("aggro", u, "mainnet", release)
					if err == nil || l != nil || o != nil {
						t.Fatalf("advertised invalid escrow: %v %v %v", l, o, err)
					}
					// Admission does not redefine the datum parser used to cancel
					// owned malformed outputs and refund their complete live value.
					if _, err := DecodeBid(u.Datum); err != nil {
						t.Fatalf("refund datum parser changed: %v", err)
					}
				})
			}
		}
	}
}

func TestAskAdmissionRequiresItsReleaseScript(t *testing.T) {
	r := &config.Release{Network: "mainnet", Scripts: map[string]config.Script{"ask": {Address: "fixture-ask"}, "bid": {Address: "fixture-bid"}}}
	unit := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa41"
	u := UTxO{Address: "fixture-ask", Lovelace: "2000000", Assets: []Asset{{Unit: unit, Quantity: "1"}}, Datum: hex.EncodeToString(encoded(t, cbor.Tag{Number: 121, Content: []any{bytes.Repeat([]byte{0x11}, 28), bytes.Repeat([]byte{0xaa}, 28), []byte{0x41}, uint64(10000000), cbor.Tag{Number: 122, Content: []any{}}, cbor.Tag{Number: 122, Content: []any{}}, uint64(2500)}}))}
	if l, _, err := DecodeMarket("aggro", u, "mainnet", r); err != nil || l == nil {
		t.Fatalf("valid Ask rejected: %v", err)
	}
	u.Address = "fixture-bid"
	if l, o, err := DecodeMarket("aggro", u, "mainnet", r); err == nil || l != nil || o != nil {
		t.Fatal("Ask datum admitted at Bid script")
	}
}
