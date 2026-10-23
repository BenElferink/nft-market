package transactions

import (
	"encoding/hex"
	"errors"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/fxamacker/cbor/v2"
)

func integrityFixture(t *testing.T, language string, reference bool) (*cardano.Transaction, provider.Protocol, []cardano.UTxO, func([]byte, []byte) *cardano.Transaction) {
	t.Helper()
	f := newFixture(t)
	program := []byte{0x41, 0x01}
	scriptHash, err := cardano.ScriptHash(&cardano.Script{Language: language, CBOR: hex.EncodeToString(program)})
	if err != nil {
		t.Fatal(err)
	}
	rows := append([]cardano.UTxO(nil), f.provider.rows[:1]...)
	rows[0].Address = foreignTestAddress(t, scriptHash)
	// A valid historical datum with a definite map and indefinite constructor
	// and nested list. Its semantic canonicalization has a different hash.
	datum := decodeHex(t, "d8799fa141aa9f01ffff")
	datums := append([]byte{0x81}, datum...)
	redeemers := enc(t, map[[2]uint64]any{{0, 0}: []any{constr(0), []any{uint64(1_000_000), uint64(1_000_000)}}})
	witnesses := map[uint64]any{4: cbor.RawMessage(datums), 5: cbor.RawMessage(redeemers)}
	version := uint(0)
	key := uint64(3)
	switch language {
	case "PlutusV2":
		version, key = 1, 6
	case "PlutusV3":
		version, key = 2, 7
	}
	if reference {
		row := f.provider.rows[1]
		row.ReferenceScript = &cardano.Script{Language: language, CBOR: hex.EncodeToString(program)}
		rows = append(rows, row)
		f.body[18] = []any{txInput(t, row.Ref)}
	} else {
		witnesses[key] = [][]byte{program}
	}
	p := provider.Protocol{CostModels: map[string]map[string]int64{language: {"0": 1, "1": 2}}}
	views, err := common.EncodeLangViews(map[uint]struct{}{version: {}}, map[uint][]int64{version: {1, 2}})
	if err != nil {
		t.Fatal(err)
	}
	preimage := append(append(append([]byte(nil), redeemers...), datums...), views...)
	hash := common.Blake2b256Hash(preimage)
	mode, err := cbor.EncOptions{IndefLength: cbor.IndefLengthAllowed}.EncMode()
	if err != nil {
		t.Fatal(err)
	}
	makeTx := func(hashBytes, datumBytes []byte) *cardano.Transaction {
		t.Helper()
		if hashBytes == nil {
			delete(f.body, 11)
		} else {
			f.body[11] = hashBytes
		}
		witnesses[4] = cbor.RawMessage(datumBytes)
		wire, err := mode.Marshal([]any{f.body, witnesses, true, nil})
		if err != nil {
			t.Fatal(err)
		}
		tx, err := cardano.ParseTransaction(hex.EncodeToString(wire))
		if err != nil {
			t.Fatal(err)
		}
		return tx
	}
	return makeTx(hash.Bytes(), datums), p, rows, makeTx
}

func TestScriptIntegrityBindsOriginalWitnessBytesAndActiveLanguage(t *testing.T) {
	for _, language := range []string{"PlutusV1", "PlutusV2", "PlutusV3"} {
		for _, reference := range []bool{false, true} {
			t.Run(language+map[bool]string{false: "/witness", true: "/reference"}[reference], func(t *testing.T) {
				tx, p, rows, makeTx := integrityFixture(t, language, reference)
				if err := checkScriptDataIntegrity(tx, p, rows); err != nil {
					t.Fatal("original wire rejected", err)
				}
				original := tx.Ledger.ScriptDataHash().Bytes()
				wrong := append([]byte(nil), original...)
				wrong[0] ^= 1
				rawDatums := decodeHex(t, "81d8799fa141aa9f01ffff")
				if err := checkScriptDataIntegrity(makeTx(wrong, rawDatums), p, rows); !errors.Is(err, common.ErrScriptDataHashMismatch) {
					t.Fatal("changed body hash accepted", err)
				}
				if err := checkScriptDataIntegrity(makeTx(nil, rawDatums), p, rows); !errors.Is(err, common.ErrMissingScriptDataHash) {
					t.Fatal("missing hash accepted", err)
				}
				canonical := decodeHex(t, "81d87981a141aa8101")
				if err := checkScriptDataIntegrity(makeTx(original, canonical), p, rows); !errors.Is(err, common.ErrScriptDataHashMismatch) {
					t.Fatal("semantic datum re-encoding accepted under original hash", err)
				}
				p.CostModels[language]["0"]++
				if err := checkScriptDataIntegrity(makeTx(original, rawDatums), p, rows); !errors.Is(err, common.ErrScriptDataHashMismatch) {
					t.Fatal("stale language view accepted", err)
				}
			})
		}
	}
}

func TestScriptIntegrityExcludesUnusedReferenceLanguage(t *testing.T) {
	tx, p, rows, _ := integrityFixture(t, "PlutusV2", false)
	row := newFixture(t).provider.rows[1]
	row.ReferenceScript = &cardano.Script{Language: "PlutusV3", CBOR: "4102"}
	// The body references a registry input, while only its V2 order executes.
	// An unused Aggro V3 script must not add a language view to a V2 migration.
	var body map[uint64]any
	if err := cardano.Decode(tx.Body, &body); err != nil {
		t.Fatal(err)
	}
	body[18] = []any{txInput(t, row.Ref)}
	mode, _ := cbor.EncOptions{IndefLength: cbor.IndefLengthAllowed}.EncMode()
	wire, err := mode.Marshal([]any{body, cbor.RawMessage(tx.Witness), true, nil})
	if err != nil {
		t.Fatal(err)
	}
	tx, err = cardano.ParseTransaction(hex.EncodeToString(wire))
	if err != nil {
		t.Fatal(err)
	}
	if err = checkScriptDataIntegrity(tx, p, append(rows, row)); err != nil {
		t.Fatal("unused language affected script integrity", err)
	}
	if err = checkScriptDataIntegrity(tx, p, rows); err == nil {
		t.Fatal("unresolved reference accepted")
	}
}
