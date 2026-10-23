package cardano

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"math/big"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
)

func marketC(index uint64, fields ...any) cbor.Tag {
	if fields == nil {
		fields = []any{}
	}
	return cbor.Tag{Number: 121 + index, Content: fields}
}
func marketAddr(payment byte, scriptPayment, scriptStake bool) any {
	pk := uint64(0)
	if scriptPayment {
		pk = 1
	}
	sk := uint64(0)
	if scriptStake {
		sk = 1
	}
	return marketC(0, marketC(pk, bytes.Repeat([]byte{payment}, 28)), marketC(0, marketC(0, marketC(sk, bytes.Repeat([]byte{0x33}, 28)))))
}
func marketScriptAddress(t *testing.T, hash string) string {
	t.Helper()
	raw, _ := hex.DecodeString(hash)
	a, err := common.NewAddressFromParts(common.AddressTypeScriptNone, 1, raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	return a.String()
}
func foreignFixture(t *testing.T, version string) UTxO {
	t.Helper()
	hash := JPGV3ScriptHash
	var datum any
	if version == "v3" {
		datum = marketC(0, []any{marketC(0, marketAddr(0x22, false, true), uint64(5_000_000)), marketC(0, marketAddr(0x11, false, false), uint64(95_000_000))}, bytes.Repeat([]byte{0x11}, 28))
	} else {
		hash = JPGV2ScriptHash
		datum = marketC(0, bytes.Repeat([]byte{0x11}, 28), []any{marketC(0, marketAddr(0x11, false, false), map[cbor.ByteString]any{"": marketC(0, uint64(0), map[cbor.ByteString]any{"": uint64(100_000_000)})})})
	}
	return UTxO{Ref: Ref{strings.Repeat("a", 64), 1}, Address: marketScriptAddress(t, hash), Datum: hex.EncodeToString(encoded(t, datum)), DatumType: "inline", Lovelace: "2000000", Assets: []Asset{{Unit: strings.Repeat("bb", 28) + "41", Quantity: "1"}}}
}
func TestForeignMarketProfilesDecodeExactSchemasAndRecipients(t *testing.T) {
	for _, version := range []string{"v2", "v3"} {
		t.Run(version, func(t *testing.T) {
			u := foreignFixture(t, version)
			o, err := DecodeForeignOrder(u, "mainnet")
			if err != nil {
				t.Fatal(err)
			}
			if o.Kind != "ask" || o.Policy != strings.Repeat("bb", 28) || o.Owner != strings.Repeat("11", 28) {
				t.Fatal("wrong order or prematurely enabled action", o)
			}
			want := "100000000"
			if version == "v3" {
				want = "102040816"
				if len(o.Payouts) != 3 || o.Payouts[0].Address != JPGMarketplaceAddress || o.Payouts[1].Label != "Collection royalties" {
					t.Fatal("wrong ordered payouts", o.Payouts)
				}
				addr, _ := common.NewAddress(o.Payouts[1].Address)
				if addr.Type() != common.AddressTypeKeyScript {
					t.Fatal("lost script staking credential")
				}
			}
			if o.Price.String() != want {
				t.Fatal("wrong complete buyer price", o.Price)
			}
			listing, offer, err := DecodeMarket(o.Profile.Venue, u, "mainnet", nil)
			if err != nil || offer != nil || listing["marketProfile"] != o.Profile.ID || listing["marketAddress"] != u.Address {
				t.Fatal(listing, offer, err)
			}
			if _, _, err = DecodeMarket("flipr", u, "mainnet", nil); err == nil {
				t.Fatal("venue label impersonated another script")
			}
		})
	}
}
func TestForeignMarketRejectsUnboundOrAmbiguousOrders(t *testing.T) {
	for _, scenario := range []string{"network", "fee-address", "wrong-abi", "bundle", "fractional", "wrong-hash", "nonwire-hash", "missing-datum", "negative-price"} {
		t.Run(scenario, func(t *testing.T) {
			u := foreignFixture(t, "v3")
			network := "mainnet"
			switch scenario {
			case "network":
				network = "preprod"
			case "fee-address":
				u.Address = JPGMarketplaceAddress
			case "wrong-abi":
				u.Address = marketScriptAddress(t, JPGV2ScriptHash)
			case "bundle":
				u.Assets = append(u.Assets, Asset{Unit: strings.Repeat("cc", 28) + "41", Quantity: "1"})
			case "fractional":
				u.Assets[0].Quantity = "0.5"
			case "wrong-hash":
				u.DatumType = "hash"
				u.DatumHash = strings.Repeat("0", 64)
			case "nonwire-hash":
				u.DatumType = "hash"
				u.DatumHash = strings.Repeat("0", 64)
				u.Datum = marketC(0)
			case "missing-datum":
				u.Datum = nil
			case "negative-price":
				u.Datum = hex.EncodeToString(encoded(t, marketC(0, []any{marketC(0, marketAddr(0x11, false, false), int64(-1))}, bytes.Repeat([]byte{0x11}, 28))))
			}
			order, err := DecodeForeignOrder(u, network)
			if scenario == "bundle" {
				if err != nil || order.JPGV3Basket == nil || order.RecoveryOnly || order.Price.Sign() <= 0 {
					t.Fatal("valid V3 basket lost its authenticated price", order, err)
				}
				return
			}
			if scenario == "negative-price" {
				if err != nil || !order.RecoveryOnly || order.Price.Sign() != 0 {
					t.Fatal("nonstandard order was not isolated to owner recovery", order, err)
				}
				return
			}
			if err == nil {
				t.Fatal("accepted", scenario)
			}
		})
	}
}
func TestForeignHashedDatumAuthenticatesOriginalWire(t *testing.T) {
	u := foreignFixture(t, "v3")
	raw, _ := hex.DecodeString(u.Datum.(string))
	sum := blake2b.Sum256(raw)
	u.DatumHash = hex.EncodeToString(sum[:])
	u.DatumType = "hash"
	if _, err := DecodeForeignOrder(u, "mainnet"); err != nil {
		t.Fatal(err)
	}
	u.Datum = u.Datum.(string) + "00"
	if _, err := DecodeForeignOrder(u, "mainnet"); err == nil {
		t.Fatal("accepted altered datum preimage")
	}
}
func TestJPGExpectedValueWildcardCannotReuseExactQuantity(t *testing.T) {
	policy := strings.Repeat("aa", 28)
	value := ExpectedValue{policy: ExpectedPolicy{Wildcard: big.NewInt(1), Tokens: map[string]*big.Int{"41": big.NewInt(1)}}}
	if value.Covers(big.NewInt(0), []Asset{{Unit: policy + "41", Quantity: "1"}}) {
		t.Fatal("wildcard double-satisfied by exact token")
	}
	if !value.Covers(big.NewInt(0), []Asset{{Unit: policy + "41", Quantity: "2"}}) {
		t.Fatal("remaining quantity did not satisfy wildcard")
	}
	if !value.Covers(big.NewInt(0), []Asset{{Unit: policy + "41", Quantity: "1"}, {Unit: policy + "42", Quantity: "1"}}) {
		t.Fatal("different token did not satisfy wildcard")
	}
}
func TestJPGExpectedValueParsesTupleAndRejectsOrdinaryValue(t *testing.T) {
	policy := cbor.ByteString(bytes.Repeat([]byte{0x11}, 28))
	good := map[cbor.ByteString]any{policy: marketC(0, uint64(1), map[cbor.ByteString]any{"A": uint64(1)})}
	raw, _ := Datum(hex.EncodeToString(encoded(t, good)))
	if _, err := DecodeJPGExpectedValue(raw); err != nil {
		t.Fatal(err)
	}
	bad := map[cbor.ByteString]any{policy: map[cbor.ByteString]any{"A": uint64(1)}}
	raw, _ = Datum(hex.EncodeToString(encoded(t, bad)))
	if _, err := DecodeJPGExpectedValue(raw); err == nil {
		t.Fatal("ordinary Value misclassified as ExpectedValue")
	}
}
func TestJPGV3PaymentTagMatchesConfirmedMainnetVector(t *testing.T) {
	// Koios tx_info d7d76fb2dfab4e3db6d76be6ff16a2b3b978972dfcab7eeb4cc233d9509db052 output0;
	// compiled ask c727 uses blake2b_256(serialise_data(input OutputReference)).
	tag, err := JPGV3PaymentTag(Ref{"8ba3010362bb915c867e3cee766834971c7f7f86b6401a11ca542503729716e8", 0})
	if err != nil || hex.EncodeToString(tag) != "0eec3cd5c16b55cbd6871169f85f7eb45ffd75ad5c5fdf33c3d5f83e51d25f9e" {
		t.Fatal(hex.EncodeToString(tag), err)
	}
}
func TestJPGV2OfferClassificationPreservesEscrowAndExactTarget(t *testing.T) {
	u := foreignFixture(t, "v2")
	u.Assets = nil
	u.Lovelace = "100000000"
	policy := bytes.Repeat([]byte{0xbb}, 28)
	datum := marketC(0, bytes.Repeat([]byte{0x11}, 28), []any{marketC(0, marketAddr(0x11, false, false), map[cbor.ByteString]any{cbor.ByteString(policy): marketC(0, uint64(0), map[cbor.ByteString]any{"A": uint64(1)})}), marketC(0, marketAddr(0x22, false, true), map[cbor.ByteString]any{"": marketC(0, uint64(0), map[cbor.ByteString]any{"": uint64(5_000_000)})})})
	u.Datum = hex.EncodeToString(encoded(t, datum))
	o, err := DecodeForeignOrder(u, "mainnet")
	if err != nil || o.Kind != "asset" || o.Name != "41" || o.Price.String() != u.Lovelace || o.Terms()["sellerLovelace"] != "95000000" {
		t.Fatal(o, err)
	}
	l, bid, err := DecodeMarket("jpg-v2", u, "mainnet", nil)
	if err != nil || l != nil || bid["kind"] != "asset" || bid["amountLovelace"] != u.Lovelace {
		t.Fatal(l, bid, err)
	}
}

func TestForeignDatumWitnessBytesSurviveWalletAndAuthorizationAssembly(t *testing.T) {
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x11}, 32))
	ttl := uint64(100)
	base := unsignedFixture(t, 10, key, true, &ttl)
	tx, err := ParseTransaction(base)
	if err != nil {
		t.Fatal(err)
	}
	datum := append([]byte{0xd8, 0x79, 0x9f, 0x58, 0x20}, bytes.Repeat([]byte{0x66}, 32)...)
	datum = append(datum, 0xff)
	set := append([]byte{0x9f}, datum...)
	set = append(set, 0xff)
	witness, err := witnessEncode.Marshal(map[uint64]any{4: cbor.RawMessage(set)})
	if err != nil {
		t.Fatal(err)
	}
	wire := append([]byte{0x84}, tx.Body...)
	wire = append(wire, witness...)
	wire = append(wire, 0xf5, 0xf6)
	unsigned := hex.EncodeToString(wire)
	wallet := fixtureWitness(t, unsigned, key)
	signed, parsed, err := MergeWitnesses(unsigned, wallet)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Hash != tx.Hash {
		t.Fatal("wallet merge changed body hash")
	}
	reserved, err := WithReservedAuthorization(signed, strings.Repeat("33", 28))
	if err != nil {
		t.Fatal(err)
	}
	for _, serialized := range []string{signed, reserved} {
		candidate, err := ParseTransaction(serialized)
		if err != nil {
			t.Fatal(err)
		}
		var actual map[uint64]cbor.RawMessage
		if err = Decode(candidate.Witness, &actual); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(actual[4], set) {
			t.Fatal("original hashed datum witness encoding changed")
		}
		sum := blake2b.Sum256(datum)
		datums := candidate.Ledger.Witnesses().PlutusData()
		if len(datums) != 1 || datums[0].Hash().String() != hex.EncodeToString(sum[:]) {
			t.Fatal("authenticated datum hash changed")
		}
	}
}

func TestAggroEmptyAssetNamesRemainDistinctFromMalformedNamesAndCollectionTargets(t *testing.T) {
	ask := marketC(0, bytes.Repeat([]byte{0x11}, 28), bytes.Repeat([]byte{0xaa}, 28), []byte{}, uint64(100000000), marketC(1), marketC(1), uint64(0))
	parsed, err := DecodeAsk(ask)
	if err != nil || parsed.Name != "" {
		t.Fatal("empty-name NFT ask rejected", parsed, err)
	}
	assetBid := marketC(0, bytes.Repeat([]byte{0x11}, 28), uint64(100000000), marketC(0, bytes.Repeat([]byte{0xaa}, 28), []byte{}), marketC(1))
	bid, err := DecodeBid(assetBid)
	if err != nil || bid.Name != "" || bid.Kind != "asset" {
		t.Fatal("empty-name asset bid confused with collection", bid, err)
	}
	invalid := ask
	invalid.Content = append([]any(nil), ask.Content.([]any)...)
	invalid.Content.([]any)[2] = uint64(0)
	if _, err = DecodeAsk(invalid); err == nil {
		t.Fatal("non-bytes name accepted as empty-name NFT")
	}
	invalid = assetBid
	invalid.Content = append([]any(nil), assetBid.Content.([]any)...)
	invalid.Content.([]any)[2] = marketC(0, bytes.Repeat([]byte{0xaa}, 28), uint64(0))
	if _, err = DecodeBid(invalid); err == nil {
		t.Fatal("non-bytes target accepted as empty-name NFT")
	}
}

func TestValidIndefiniteWalletSignatureRowsRemainAccepted(t *testing.T) {
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x11}, 32))
	ttl := uint64(100)
	unsigned := unsignedFixture(t, 10, key, true, &ttl)
	tx, err := ParseTransaction(unsigned)
	if err != nil {
		t.Fatal(err)
	}
	hash, _ := hex.DecodeString(tx.Hash)
	sig := ed25519.Sign(key, hash)
	row := []byte{0x9f, 0x58, 0x20}
	row = append(row, key.Public().(ed25519.PublicKey)...)
	row = append(row, 0x58, 0x40)
	row = append(row, sig...)
	row = append(row, 0xff)
	raw, err := witnessEncode.Marshal(map[uint64]any{0: cbor.Tag{Number: 258, Content: []cbor.RawMessage{row}}})
	if err != nil {
		t.Fatal(err)
	}
	signed, merged, err := MergeWitnesses(unsigned, hex.EncodeToString(raw))
	if err != nil || merged.Hash != tx.Hash {
		t.Fatal("valid alternate wallet CBOR rejected", err)
	}
	if _, err = WithReservedAuthorization(signed, strings.Repeat("33", 28)); err != nil {
		t.Fatal(err)
	}
}
