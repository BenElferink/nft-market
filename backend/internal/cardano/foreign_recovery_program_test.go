package cardano

import (
	"encoding/hex"
	"math/big"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/common/script"
	"github.com/blinklabs-io/plutigo/cek"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/blinklabs-io/plutigo/lang"
	"golang.org/x/crypto/blake2b"
)

// A language-correct deployed-program check, separate from full private
// settlement validation and balanced browser-body checks.
func recoveryV2ProgramEvaluator(t *testing.T, profile string) func(UTxO, any, []UTxO, string) error {
	t.Helper()
	var fixture struct {
		Profiles []struct{ ID, PaymentHash, CBOR string }
	}
	legacyFixture(t, "jpg-deployments.json", &fixture)
	var program common.PlutusV2Script
	for _, p := range fixture.Profiles {
		if p.ID == profile {
			program = common.PlutusV2Script(legacyPurchaseHex(t, p.CBOR))
			if program.Hash().String() != p.PaymentHash {
				t.Fatal("recovery program identity changed")
			}
		}
	}
	if len(program) == 0 {
		t.Fatal("missing pinned recovery program")
	}
	return func(source UTxO, redeemer any, outputs []UTxO, signer string) error {
		resolved := legacyPurchaseLedgerInput(t, source)
		datum, err := data.Decode(legacyPurchaseHex(t, source.Datum.(string)))
		if err != nil {
			t.Fatal(err)
		}
		raw, err := Encode(redeemer)
		if err != nil {
			t.Fatal(err)
		}
		r, err := data.Decode(raw)
		if err != nil {
			t.Fatal(err)
		}
		var hash common.Blake2b256
		copy(hash[:], legacyPurchaseHex(t, source.DatumHash))
		info := script.TxInfoV2{Inputs: []script.ResolvedInput{script.ResolvedInput(resolved)}, Fee: big.NewInt(200000), Data: script.KeyValuePairs[common.Blake2b256, data.PlutusData]{{Key: hash, Value: datum}}}
		for _, output := range outputs {
			info.Outputs = append(info.Outputs, legacyPurchaseLedgerInput(t, output).Output)
		}
		var key common.Blake2b224
		copy(key[:], legacyPurchaseHex(t, signer))
		info.Signatories = []common.Blake2b224{key}
		purpose := script.ScriptPurposeSpending{Input: resolved, Datum: datum}
		info.Redeemers = script.KeyValuePairs[script.ScriptPurpose, script.Redeemer]{{Key: purpose, Value: script.Redeemer{Data: r}}}
		ctx := script.NewScriptContextV1V2(info, purpose).ToPlutusData()
		_, err = program.Evaluate(datum, r, ctx, common.ExUnits{Memory: 100000000, Steps: 100000000000}, cek.NewDefaultEvalContext(lang.LanguageVersionV2, cek.ProtoVersion{Major: 11}))
		return err
	}
}

func TestJPGNonstandardOwnerRecoveryDeployedPrograms(t *testing.T) {
	owner := strings.Repeat("11", 28)
	for _, version := range []string{"v2", "v3"} {
		profile, branch := "jpg-v2-swap", uint64(0)
		if version == "v3" {
			profile, branch = "jpg-v3-ask", 1
		}
		evaluate := recoveryV2ProgramEvaluator(t, profile)
		for _, form := range []string{"bundle", "token-swap", "unpriced", "invalid-sale-only-fields", "opaque-payout-item"} {
			t.Run(version+"/"+form, func(t *testing.T) {
				u := foreignFixture(t, version)
				u.Assets = append(u.Assets, Asset{Unit: strings.Repeat("cc", 28), Quantity: "500"})
				if form == "token-swap" {
					u.Assets = []Asset{{Unit: strings.Repeat("cc", 28), Quantity: "500"}}
				}
				if form == "unpriced" || form == "invalid-sale-only-fields" || form == "opaque-payout-item" {
					var unused any = []any{}
					if form == "invalid-sale-only-fields" {
						unused = int64(-1)
					}
					if form == "opaque-payout-item" {
						unused = []any{int64(-1)}
					}
					if version == "v2" {
						u.Datum = hex.EncodeToString(encoded(t, marketC(0, legacyPurchaseHex(t, owner), unused)))
					} else {
						u.Datum = hex.EncodeToString(encoded(t, marketC(0, unused, legacyPurchaseHex(t, owner))))
					}
				}
				raw := legacyPurchaseHex(t, u.Datum.(string))
				hash := blake2b.Sum256(raw)
				u.DatumType, u.DatumHash = "hash", hex.EncodeToString(hash[:])
				o, err := DecodeForeignRecovery(u, "mainnet")
				if form == "invalid-sale-only-fields" || form == "opaque-payout-item" {
					if err == nil {
						t.Fatal("untyped payout envelope advertised as recoverable")
					}
					if err = evaluate(u, marketC(branch), nil, owner); err == nil {
						t.Fatal("invalid envelope unexpectedly accepted")
					}
					return
				}
				if err != nil || !o.RecoveryOnly {
					t.Fatal("minimal owner recovery was not isolated", o, err)
				}
				refund := UTxO{Address: o.Seller, Lovelace: u.Lovelace, Assets: u.Assets}
				if err = evaluate(u, marketC(branch), []UTxO{refund}, owner); err != nil {
					t.Fatal("qualified owner recovery failed exact deployed program", err)
				}
				if err = evaluate(u, marketC(branch), []UTxO{refund}, strings.Repeat("22", 28)); err == nil {
					t.Fatal("wrong owner accepted by exact deployed program")
				}
			})
		}
	}
}
