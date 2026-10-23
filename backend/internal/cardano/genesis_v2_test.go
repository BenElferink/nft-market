package cardano

import (
	"bytes"
	"encoding/hex"
	"math/big"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/blake2b"
)

func TestGenesisV2ObservedRawMainnetIdentity(t *testing.T) {
	var fixture struct {
		Transactions []struct {
			TxHash, CBOR, ScriptHash, DatumHash, DatumCBOR, RedeemerCBOR string
			ValidContract                                                bool
			RequiredSigners                                              []string
			Source                                                       UTxO
		}
	}
	legacyFixture(t, "genesis-v2-mainnet.json", &fixture)
	if len(fixture.Transactions) != 2 {
		t.Fatal("missing independent observed buy and cancellation")
	}
	for _, record := range fixture.Transactions {
		t.Run(record.TxHash, func(t *testing.T) {
			var raw []cbor.RawMessage
			if err := Decode(legacyPurchaseHex(t, record.CBOR), &raw); err != nil || len(raw) != 4 || !record.ValidContract {
				t.Fatal("invalid historical transaction", err)
			}
			hash := blake2b.Sum256(raw[0])
			if hex.EncodeToString(hash[:]) != record.TxHash {
				t.Fatal("historical body identity differs")
			}
			var body, witness map[uint64]cbor.RawMessage
			if err := Decode(raw[0], &body); err != nil {
				t.Fatal(err)
			}
			if err := Decode(raw[1], &witness); err != nil {
				t.Fatal(err)
			}
			var programs [][]byte
			if err := Decode(witness[3], &programs); err != nil || len(programs) != 1 || common.PlutusV1Script(programs[0]).Hash().String() != LegacyGenesisV2Hash || record.ScriptHash != LegacyGenesisV2Hash {
				t.Fatal("historical witness differs from deployed v2", err)
			}
			var datums []cbor.RawMessage
			if err := Decode(witness[4], &datums); err != nil || len(datums) != 1 {
				t.Fatal("missing original datum", err)
			}
			datumHash := blake2b.Sum256(datums[0])
			if hex.EncodeToString(datumHash[:]) != record.DatumHash || !bytes.Equal(datums[0], legacyPurchaseHex(t, record.DatumCBOR)) {
				t.Fatal("original datum encoding or hash changed")
			}
			var signers [][]byte
			if err := Decode(body[14], &signers); err != nil || len(signers) != 1 || len(record.RequiredSigners) != 1 || hex.EncodeToString(signers[0]) != record.RequiredSigners[0] {
				t.Fatal("historical authority changed", err)
			}
			record.Source.Datum, record.Source.DatumHash, record.Source.DatumType = record.DatumCBOR, record.DatumHash, "hash"
			datum, err := DecodeLegacyMarket(record.Source, "mainnet")
			if err != nil || datum.Profile != "genesis-v2" || datum.Sale.RoyaltyParameter.Sign() != 0 || datum.Sale.RoyaltyKey != "" {
				t.Fatal("incorrect v2 ABI", err)
			}
			if _, err = PlanLegacyBuy(datum, record.Source); err != nil {
				t.Fatal(err)
			}
			redeemer, err := Datum(record.RedeemerCBOR)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := LegacyMarketRedeemerIndex(redeemer); !ok {
				t.Fatal("original tag-102 redeemer lost")
			}
		})
	}
}

func TestGenesisV2StrictABIAndCoincidentFeeMinimum(t *testing.T) {
	for _, v := range []any{cbor.Tag{Number: 102, Content: []any{uint64(0), []any{uint64(0)}}}, cbor.Tag{Number: 102, Content: []any{int64(-1), []any{}}}, cbor.Tag{Number: 102, Content: []any{uint64(2), []any{}}}} {
		if _, ok := LegacyMarketRedeemerIndex(v); ok {
			t.Fatal("malformed legacy action accepted")
		}
	}
	datum, input := legacySaleFixture(t, "genesis-v2", 1_000_000, 0)
	datum.Sale.FeeKey = datum.Owner
	plan, err := PlanLegacyBuy(datum, input)
	if err != nil || plan.Price.String() != "2000000" || plan.SellerLovelace.String() != "2000000" || plan.VenueFeeLovelace.Sign() != 0 {
		t.Fatal("coincident total underpaid", plan, err)
	}
	datum.Sale.FeeParameter.SetInt64(1)
	plan, err = PlanLegacyBuy(datum, input)
	if err != nil || plan.Price.String() != "10000000" {
		t.Fatal("coincident fee minimum lost", plan, err)
	}
	datum.Sale.RoyaltyKey, datum.Sale.RoyaltyParameter = strings.Repeat("33", 28), big.NewInt(200)
	if _, err := PlanLegacyBuy(datum, input); err == nil {
		t.Fatal("invented v2 royalty accepted")
	}
	for _, witness := range legacyWitnesses(t) {
		if witness.Profile != "genesis-v2" {
			continue
		}
		value, err := Datum(witness.DatumCbor)
		if err != nil {
			t.Fatal(err)
		}
		fields, ok := legacyFields(value, 0, 6)
		if !ok {
			t.Fatal("missing original six fields")
		}
		for _, changed := range [][]any{fields[:5], append(append([]any{}, fields...), uint64(200), bytes.Repeat([]byte{0x33}, 28))} {
			if _, err := ParseLegacyMarketDatum(cbor.Tag{Number: 121, Content: changed}, "genesis-v2", "mainnet"); err == nil {
				t.Fatal("wrong version arity accepted")
			}
		}
		for _, invalid := range []any{int64(0), int64(-1), "400", new(big.Int).Lsh(big.NewInt(1), 64)} {
			changed := append([]any{}, fields...)
			changed[4] = invalid
			if _, err := ParseLegacyMarketDatum(cbor.Tag{Number: 121, Content: changed}, "genesis-v2", "mainnet"); err == nil {
				t.Fatal("invalid inverse denominator accepted")
			}
		}
	}
	for _, profile := range []string{"genesis-v1", "genesis-v4"} {
		if _, err := LegacyMarketRedeemer(profile, "accept"); err == nil {
			t.Fatal("Genesis native offer branch invented")
		}
	}
}
