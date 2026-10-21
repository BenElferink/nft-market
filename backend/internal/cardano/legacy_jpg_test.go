package cardano

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"os"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
)

func TestLegacyJPGPublishedProgramMatchesExactDeployment(t *testing.T) {
	var fixture struct{ ExactScriptCBOR, PublishedEnvelopeCBOR, Hash, SourceCommit string }
	raw, err := os.ReadFile("testdata/legacy-jpg-script.json")
	if err != nil || json.Unmarshal(raw, &fixture) != nil {
		t.Fatal("script identity fixture unavailable", err)
	}
	exact, err := hex.DecodeString(fixture.ExactScriptCBOR)
	if err != nil {
		t.Fatal(err)
	}
	wrapped, err := hex.DecodeString(fixture.PublishedEnvelopeCBOR)
	if err != nil {
		t.Fatal(err)
	}
	var published []byte
	if err = Decode(wrapped, &published); err != nil {
		t.Fatal(err)
	}
	if fixture.SourceCommit != "2113993ee7bca2c73551a092724c39fd647f1872" || fixture.Hash != LegacyJPGScriptHash || common.PlutusV1Script(exact).Hash().String() != LegacyJPGScriptHash {
		t.Fatal("retained validator does not authenticate the pinned deployment")
	}
	address, err := Address(LegacyJPGAddress, "mainnet", false)
	if err != nil {
		t.Fatal(err)
	}
	credential, ok := address.PayloadPayload().(common.AddressPayloadScriptHash)
	if !ok || hex.EncodeToString(credential.Hash[:]) != LegacyJPGScriptHash {
		t.Fatal("pinned address is not the authenticated script")
	}
	// UPLC decode confirms this final bytestring is the applied parameter. All
	// program bytes, including its flat encoding and tail, must be identical.
	if len(exact) != len(published) || len(exact) < 30 || !bytes.Equal(exact[:len(exact)-30], published[:len(published)-30]) || !bytes.Equal(exact[len(exact)-2:], published[len(published)-2:]) || hex.EncodeToString(exact[len(exact)-30:len(exact)-2]) != LegacyJPGMarketplaceKey || hex.EncodeToString(published[len(published)-30:len(published)-2]) != "eb23924b4ebe67a4e9a86d9c4852a038a244e957cea7cf9c3d1e0614" {
		t.Fatal("published validator differs beyond the applied marketplace key")
	}
}

func legacyJPGFixture(t *testing.T, name []byte) (UTxO, []any) {
	t.Helper()
	fields := []any{bytes.Repeat([]byte{0x11}, 28), uint64(60000000), bytes.Repeat([]byte{0xaa}, 28), name, bytes.Repeat([]byte{0x33}, 28), uint64(50)}
	u := UTxO{Address: LegacyJPGAddress, Lovelace: "2000000", Assets: []Asset{{Unit: strings.Repeat("aa", 28) + hex.EncodeToString(name), Quantity: "1"}}, Datum: cbor.Tag{Number: 121, Content: fields}}
	return u, fields
}

func TestLegacyJPGTypedDatumAndListing(t *testing.T) {
	for _, name := range [][]byte{{0x41}, {}} {
		u, _ := legacyJPGFixture(t, name)
		sale, err := DecodeLegacyJPGSale(u, "mainnet")
		if err != nil || sale.Royalty != strings.Repeat("33", 28) || sale.RoyaltyPerMille.Cmp(big.NewInt(50)) != 0 {
			t.Fatal("typed royalty datum lost", sale, err)
		}
		raw, err := PlutusDataCBOR(u.Datum)
		if err != nil {
			t.Fatal(err)
		}
		hash := blake2b.Sum256(raw)
		u.Datum = hex.EncodeToString(raw)
		u.DatumHash = hex.EncodeToString(hash[:])
		u.DatumType = "hash"
		listing, _, err := DecodeMarket("jpg-v2", u, "mainnet", nil)
		seller, _ := FromKeys(strings.Repeat("11", 28), "", "mainnet")
		if err != nil || listing["seller"] != seller || listing["priceLovelace"] != "60000000" || Stake(listing["seller"].(string)) != "" {
			t.Fatal("legacy seller/price changed", listing, err)
		}
	}
	for _, scenario := range []string{"wrong-address", "wrong-network", "extra-field", "wrong-constructor", "negative-price", "text-price", "negative-royalty", "excess-royalty", "text-royalty", "bad-seller", "bad-policy", "bad-royalty-key", "bad-name-type", "long-name", "wrong-unit", "quantity-two", "duplicate-asset", "reference-nft"} {
		t.Run(scenario, func(t *testing.T) {
			u, fields := legacyJPGFixture(t, []byte{0x41})
			network := "mainnet"
			switch scenario {
			case "wrong-address":
				u.Address = "other"
			case "wrong-network":
				network = "preprod"
			case "extra-field":
				u.Datum = cbor.Tag{Number: 121, Content: append(fields, uint64(1))}
			case "wrong-constructor":
				u.Datum = cbor.Tag{Number: 122, Content: fields}
			case "negative-price":
				fields[1] = int64(-1)
			case "text-price":
				fields[1] = "60000000"
			case "negative-royalty":
				fields[5] = int64(-1)
			case "excess-royalty":
				fields[5] = uint64(1001)
			case "text-royalty":
				fields[5] = "50"
			case "bad-seller":
				fields[0] = []byte{1}
			case "bad-policy":
				fields[2] = []byte{1}
			case "bad-royalty-key":
				fields[4] = []byte{1}
			case "bad-name-type":
				fields[3] = "41"
			case "long-name":
				fields[3] = bytes.Repeat([]byte{1}, 33)
			case "wrong-unit":
				u.Assets[0].Unit = strings.Repeat("bb", 28) + "41"
			case "quantity-two":
				u.Assets[0].Quantity = "2"
			case "duplicate-asset":
				u.Assets = append(u.Assets, u.Assets[0])
			case "reference-nft":
				fields[3] = []byte{0, 6, 0x43, 0xb0}
				u.Assets[0].Unit = strings.Repeat("aa", 28) + "000643b0"
			}
			if _, err := DecodeLegacyJPGSale(u, network); err == nil {
				t.Fatal("invalid legacy sale accepted")
			}
		})
	}
}
