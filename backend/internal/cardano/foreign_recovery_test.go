package cardano

import (
	"crypto/sha256"
	"encoding/hex"
	"math/big"
	"strconv"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/common/script"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/blinklabs-io/plutigo/lang"
	"golang.org/x/crypto/blake2b"
)

func TestNonstandardRecoveryPreservesAuthorityAndNeverProjectsASalePrice(t *testing.T) {
	for _, version := range []string{"v2", "v3"} {
		u := foreignFixture(t, version)
		u.Assets = append(u.Assets, Asset{Unit: strings.Repeat("cc", 28) + "42", Quantity: "500"})
		d, _ := AuthenticatedDatum(u)
		_, f, _ := Constr(d)
		if version == "v2" {
			u.Datum = hex.EncodeToString(encoded(t, marketC(0, f[0], []any{})))
		} else {
			u.Datum = hex.EncodeToString(encoded(t, marketC(0, []any{}, f[1])))
		}
		raw, _ := hex.DecodeString(u.Datum.(string))
		sum := blake2b.Sum256(raw)
		u.DatumType, u.DatumHash = "hash", hex.EncodeToString(sum[:])
		order, err := DecodeForeignOrder(u, "mainnet")
		if err != nil || !order.RecoveryOnly || order.Kind != "ask" || order.Price.Sign() != 0 || order.Owner != strings.Repeat("11", 28) {
			t.Fatal("recovery changed source authority or fabricated a price", order, err)
		}
		listing, offer, err := DecodeMarket(order.Profile.Venue, u, "mainnet", nil)
		if err != nil || offer != nil || listing["recoveryOnly"] != true || listing["priceLovelace"] != "0" {
			t.Fatal("recovery was exposed as a priced listing", listing, err)
		}
		u.DatumHash = strings.Repeat("00", 32)
		if _, err = DecodeForeignRecovery(u, "mainnet"); err == nil {
			t.Fatal("owner recovery bypassed the original datum commitment")
		}
	}
}

func TestRecoveryAcceptsUnsignedFullSourceQuantities(t *testing.T) {
	for _, version := range []string{"v2", "v3"} {
		for _, quantity := range []string{"9223372036854775808", "18446744073709551615"} {
			t.Run(version+"/"+quantity, func(t *testing.T) {
				u := foreignFixture(t, version)
				unit := strings.Repeat("cc", 28)
				u.Assets = append(u.Assets, Asset{Unit: unit, Quantity: quantity})
				order, err := DecodeForeignRecovery(u, "mainnet")
				if err != nil || !order.RecoveryOnly || order.Price.Sign() != 0 || order.Owner != strings.Repeat("11", 28) || u.Quantity(unit).String() != quantity {
					t.Fatal("valid unsigned source Value lost recovery or precision", order, err)
				}
			})
		}
	}
}

func TestRecoveryRejectsMalformedNativeQuantities(t *testing.T) {
	for _, quantity := range []string{"0", "-1", "18446744073709551616", "+1", "1.0", "1e2", " 1", "", "not-a-quantity"} {
		t.Run(quantity, func(t *testing.T) {
			u := foreignFixture(t, "v2")
			u.Assets = append(u.Assets, Asset{Unit: strings.Repeat("cc", 28), Quantity: quantity})
			if _, err := DecodeForeignRecovery(u, "mainnet"); err == nil {
				t.Fatal("invalid output quantity accepted", quantity)
			}
		})
	}
	for _, unit := range []string{"", "cc", strings.Repeat("CC", 28), strings.Repeat("cc", 28) + "0g", strings.Repeat("cc", 28) + strings.Repeat("00", 33)} {
		u := foreignFixture(t, "v2")
		u.Assets = append(u.Assets, Asset{Unit: unit, Quantity: "18446744073709551615"})
		if _, err := DecodeForeignRecovery(u, "mainnet"); err == nil {
			t.Fatal("malformed unsigned asset accepted", unit)
		}
	}
}

func TestWayupRecoveryUnsignedSourceValueExecutesExactProgram(t *testing.T) {
	evaluate := wayupRecoveryProgram(t)
	for _, quantity := range []string{"9223372036854775808", "18446744073709551615"} {
		for _, authority := range []string{"payment", "stake"} {
			t.Run(quantity+"/"+authority, func(t *testing.T) {
				d := wayupTestDatum(t, -1)
				if authority == "payment" {
					d.Owner = strings.Repeat("11", 28)
				}
				source := wayupRecoverySource(t, wayupTestData(t, d), []Asset{{Unit: strings.Repeat("aa", 28), Quantity: "1"}, {Unit: strings.Repeat("cc", 28), Quantity: quantity}})
				order, err := DecodeForeignRecovery(source, "mainnet")
				if err != nil || !order.RecoveryOnly || order.Owner != d.Owner {
					t.Fatal("unsigned source changed typed recovery authority", order, err)
				}
				refund := UTxO{Address: order.Seller, Lovelace: source.Lovelace, Assets: append([]Asset{}, source.Assets...)}
				if err := evaluate(source, WayupCancelRedeemer(), []UTxO{refund}, []string{order.Owner}); err != nil {
					t.Fatal("exact unsigned full refund failed deployed program", err)
				}
				for _, signers := range [][]string{nil, {strings.Repeat("33", 28)}} {
					if err := evaluate(source, WayupCancelRedeemer(), []UTxO{refund}, signers); err == nil {
						t.Fatal("unsigned source weakened owner signature authority")
					}
				}
			})
		}
	}
}

func TestRecoveryRejectsDuplicateOrInvalidFullSourceValue(t *testing.T) {
	base := foreignFixture(t, "v2")
	for _, change := range []func(*UTxO){func(u *UTxO) { u.Assets = append(u.Assets, u.Assets[0]) }, func(u *UTxO) { u.Assets[0].Quantity = "-1" }, func(u *UTxO) { u.Assets[0].Quantity = "18446744073709551616" }, func(u *UTxO) { u.Lovelace = "0" }, func(u *UTxO) { u.Address = marketScriptAddress(t, LegacyGenesisV1Hash) }} {
		u := base
		u.Assets = append([]Asset{}, base.Assets...)
		change(&u)
		if _, err := DecodeForeignRecovery(u, "mainnet"); err == nil {
			t.Fatal("invalid or unqualified recovery source accepted", u.Assets)
		}
	}
}

func wayupRecoveryProgram(t *testing.T) func(UTxO, any, []UTxO, []string) error {
	t.Helper()
	var deployment struct{ PaymentHash, CBOR, BytecodeSha256, Language string }
	legacyFixture(t, "wayup-deployment.json", &deployment)
	raw := legacyPurchaseHex(t, deployment.CBOR)
	program := common.PlutusV2Script(raw)
	sum := sha256.Sum256(raw)
	if deployment.Language != "PlutusV2" || deployment.PaymentHash != WayupScriptHash || program.Hash().String() != WayupScriptHash || hex.EncodeToString(sum[:]) != deployment.BytecodeSha256 {
		t.Fatal("Wayup recovery program is not the pinned deployed program")
	}
	var protocol struct {
		CostModels               map[string]map[string]int64
		MaxTxExMem, MaxTxExSteps string
	}
	legacyFixture(t, "mainnet-protocol-2026-10-14.json", &protocol)
	maxMemory, err := strconv.ParseInt(protocol.MaxTxExMem, 10, 64)
	if err != nil || maxMemory <= 0 {
		t.Fatal("missing mainnet memory budget")
	}
	maxSteps, err := strconv.ParseInt(protocol.MaxTxExSteps, 10, 64)
	if err != nil || maxSteps <= 0 {
		t.Fatal("missing mainnet CPU budget")
	}
	model := protocol.CostModels["PlutusV2"]
	params := make([]int64, len(model))
	for i := range params {
		value, ok := model[strconv.Itoa(i)]
		if !ok {
			t.Fatal("missing V2 cost parameter")
		}
		params[i] = value
	}
	evaluator, err := common.PooledEvalContext(lang.LanguageVersionV2, 11, params)
	if err != nil {
		t.Fatal(err)
	}
	return func(source UTxO, redeemer any, outputs []UTxO, signers []string) error {
		resolved := legacyPurchaseLedgerInput(t, source)
		datum, err := data.Decode(legacyPurchaseHex(t, source.Datum.(string)))
		if err != nil {
			t.Fatal(err)
		}
		raw, err := PlutusDataCBOR(redeemer)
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
		for _, signer := range signers {
			var key common.Blake2b224
			copy(key[:], legacyPurchaseHex(t, signer))
			info.Signatories = append(info.Signatories, key)
		}
		purpose := script.ScriptPurposeSpending{Input: resolved, Datum: datum}
		info.Redeemers = script.KeyValuePairs[script.ScriptPurpose, script.Redeemer]{{Key: purpose, Value: script.Redeemer{Data: r}}}
		context := script.NewScriptContextV1V2(info, purpose).ToPlutusData()
		_, err = program.Evaluate(datum, r, context, common.ExUnits{Memory: maxMemory, Steps: maxSteps}, evaluator)
		return err
	}
}

func wayupRecoverySource(t *testing.T, datum any, assets []Asset) UTxO {
	t.Helper()
	w := wayupWitnesses(t)[0]
	raw, err := PlutusDataCBOR(datum)
	if err != nil {
		t.Fatal(err)
	}
	hash := blake2b.Sum256(raw)
	return UTxO{Ref: Ref{TxHash: w.SpentOutput.TxHash, Index: w.SpentOutput.Index}, Address: w.Input.Address, Lovelace: w.Input.Lovelace, Assets: assets, DatumType: "hash", DatumHash: hex.EncodeToString(hash[:]), Datum: hex.EncodeToString(raw)}
}

func TestWayupRecoveryProgramTypedEnvelope(t *testing.T) {
	evaluate := wayupRecoveryProgram(t)
	d := wayupTestDatum(t, 49_000_000)
	_, f, _ := Constr(wayupTestData(t, d))
	_, p, _ := Constr(f[0].([]any)[0])
	values := []struct {
		name              string
		datum             any
		program, recovery bool
	}{
		{"ordinary", wayupConstr(0, f...), true, true},
		// The program can cancel an empty payout list, but owner bytes alone
		// cannot tell the adapter which payment address a stake owner controls.
		{"empty-list-no-refund-address", wayupConstr(0, []any{}, f[1]), true, false},
		{"negative-amount", wayupConstr(0, []any{wayupConstr(0, p[0], int64(-1))}, f[1]), true, true},
		{"zero-amount", wayupConstr(0, []any{wayupConstr(0, p[0], int64(0))}, f[1]), true, true},
		{"huge-amount", wayupConstr(0, []any{wayupConstr(0, p[0], new(big.Int).Lsh(big.NewInt(1), 80))}, f[1]), true, true},
		{"wrong-list-type", wayupConstr(0, int64(0), f[1]), false, false},
		{"opaque-item", wayupConstr(0, []any{int64(0)}, f[1]), false, false},
		{"opaque-amount", wayupConstr(0, []any{wayupConstr(0, p[0], []byte{})}, f[1]), false, false},
		{"opaque-address", wayupConstr(0, []any{wayupConstr(0, int64(0), int64(1))}, f[1]), false, false},
		{"opaque-owner", wayupConstr(0, f[0], int64(0)), false, false},
		{"missing-owner", wayupConstr(0, f[0]), false, false},
		{"wrong-constructor", wayupConstr(1, f...), false, false},
		{"extra-datum-field", wayupConstr(0, f[0], f[1], int64(0)), false, false},
	}
	for _, v := range values {
		t.Run(v.name, func(t *testing.T) {
			source := wayupRecoverySource(t, v.datum, []Asset{{Unit: strings.Repeat("ab", 28), Quantity: "1"}})
			if err := evaluate(source, WayupCancelRedeemer(), nil, []string{d.Owner}); (err == nil) != v.program {
				t.Fatal("deployed Wayup typed cancellation changed", err)
			}
			recovered, err := DecodeForeignRecovery(source, "mainnet")
			if (err == nil) != v.recovery || v.recovery && (recovered.Wayup == nil || recovered.Price.Sign() != 0 || !recovered.RecoveryOnly) {
				t.Fatal("recovery did not respect typed envelope and refund authority", recovered, err)
			}
		})
	}
}

func TestWayupBundleAndTokenRecoveryUsesExactOwnerAndCompleteSourceValue(t *testing.T) {
	evaluate := wayupRecoveryProgram(t)
	full, _ := FromKeys(strings.Repeat("11", 28), strings.Repeat("22", 28), "mainnet")
	for _, authority := range []string{"payment", "stake"} {
		for _, form := range []string{"bundle", "token-only", "empty-name-nft"} {
			for _, amount := range []int64{0, -1, 49_000_000} {
				t.Run(authority+"/"+form+"/"+strconv.FormatInt(amount, 10), func(t *testing.T) {
					d := wayupTestDatum(t, amount)
					if authority == "payment" {
						d.Owner = strings.Repeat("11", 28)
					}
					assets := []Asset{{Unit: strings.Repeat("aa", 28), Quantity: "1"}}
					if form == "token-only" {
						assets[0].Quantity = "500"
					}
					if form == "bundle" {
						assets = append(assets, Asset{Unit: strings.Repeat("bb", 28) + "42", Quantity: "1"}, Asset{Unit: strings.Repeat("cc", 28) + "00", Quantity: "713"})
					}
					source := wayupRecoverySource(t, wayupTestData(t, d), assets)
					// Positive raw baskets now have a priced adapter as well. Request
                    // the explicit owner-only decoder to test cancellation.
                    order, err := DecodeForeignRecovery(source, "mainnet")
					if err != nil || !order.RecoveryOnly || order.Wayup == nil || order.Owner != d.Owner || order.Seller != full || order.Kind != "ask" || order.Price.Sign() != 0 || order.Escrow.String() != source.Lovelace || order.Deposit.String() != source.Lovelace || len(order.Payouts) != 0 {
						t.Fatal("recovery invented a sale, changed identity or lost escrow", order, err)
					}
					owner, err := WayupCancellationAuthority(order.Wayup, full)
					if err != nil || owner.Kind != authority {
						t.Fatal("payment/stake authority differs", owner, err)
					}
					refund := UTxO{Address: order.Seller, Lovelace: source.Lovelace, Assets: append([]Asset{}, source.Assets...)}
					if err := evaluate(source, WayupCancelRedeemer(), []UTxO{refund}, []string{order.Owner}); err != nil {
						t.Fatal("full-Value owner refund failed deployed cancellation", err)
					}
					for _, signers := range [][]string{nil, {strings.Repeat("33", 28)}} {
						if err := evaluate(source, WayupCancelRedeemer(), []UTxO{refund}, signers); err == nil {
							t.Fatal("deployed program accepted missing or wrong cancellation authority")
						}
					}
					if authority == "stake" {
						if err := evaluate(source, WayupCancelRedeemer(), []UTxO{refund}, []string{strings.Repeat("11", 28)}); err == nil {
							t.Fatal("payment key replaced the actual stake cancellation owner")
						}
					}
					if err := evaluate(source, wayupConstr(1, uint64(0)), []UTxO{refund}, []string{order.Owner}); err == nil {
						t.Fatal("extra redeemer field accepted")
					}
				})
			}
		}
	}
}

func TestWayupRecoveryPreservesDatumCommitmentAndRejectsInvalidFullSourceValue(t *testing.T) {
	base := wayupRecoverySource(t, wayupTestData(t, wayupTestDatum(t, -1)), []Asset{{Unit: strings.Repeat("aa", 28), Quantity: "500"}})
	for _, change := range []func(*UTxO){
		func(u *UTxO) { u.DatumHash = strings.Repeat("00", 32) },
		func(u *UTxO) { u.Assets = append(u.Assets, u.Assets[0]) },
		func(u *UTxO) { u.Assets[0].Quantity = "-1" },
		func(u *UTxO) { u.Assets[0].Quantity = "18446744073709551616" },
		func(u *UTxO) { u.Assets[0].Unit = strings.ToUpper(u.Assets[0].Unit) },
		func(u *UTxO) {
			u.Assets = append(u.Assets, Asset{Unit: strings.ToUpper(u.Assets[0].Unit), Quantity: "1"})
		},
		func(u *UTxO) { u.Lovelace = "0" },
		func(u *UTxO) { u.Address = marketScriptAddress(t, strings.Repeat("00", 28)) },
	} {
		u := base
		u.Assets = append([]Asset{}, base.Assets...)
		change(&u)
		if _, err := DecodeForeignRecovery(u, "mainnet"); err == nil {
			t.Fatal("accepted unauthenticated or invalid recovery source")
		}
	}
	if _, err := DecodeForeignRecovery(base, "preview"); err == nil {
		t.Fatal("accepted mainnet recovery on another network")
	}
}

func TestWayupRecoveryDoesNotGuessStakeOwnerRefunds(t *testing.T) {
	d := wayupTestDatum(t, -1)
	wrong, _ := FromKeys(strings.Repeat("33", 28), strings.Repeat("44", 28), "mainnet")
	d.Payouts[0].Address = wrong
	if _, err := DecodeForeignRecovery(wayupRecoverySource(t, wayupTestData(t, d), []Asset{{Unit: strings.Repeat("aa", 28), Quantity: "1"}}), "mainnet"); err == nil {
		t.Fatal("guessed an enterprise payment address for an unbound stake owner")
	}
	payment, owner := mustWayupHex(t, strings.Repeat("11", 28)), mustWayupHex(t, strings.Repeat("22", 28))
	pointer := wayupConstr(0, wayupConstr(0, payment), wayupConstr(0, wayupConstr(1, uint64(1), uint64(2), uint64(3))))
	value := wayupConstr(0, []any{wayupConstr(0, pointer, int64(-1))}, payment)
	recovered, err := DecodeForeignRecovery(wayupRecoverySource(t, value, []Asset{{Unit: strings.Repeat("aa", 28), Quantity: "500"}}), "mainnet")
	want, _ := FromKeys(hex.EncodeToString(payment), "", "mainnet")
	if err != nil || recovered.Owner != hex.EncodeToString(payment) || recovered.Seller != want {
		t.Fatal("typed pointer changed exact payment owner refund", recovered, err)
	}
	if _, err := DecodeForeignRecovery(wayupRecoverySource(t, wayupConstr(0, []any{wayupConstr(0, pointer, int64(-1))}, owner), []Asset{{Unit: strings.Repeat("aa", 28), Quantity: "500"}}), "mainnet"); err == nil {
		t.Fatal("pointer data was treated as stake owner authority")
	}
	for _, rawAddress := range []any{
		wayupConstr(0, wayupConstr(1, payment), wayupConstr(0, wayupConstr(0, wayupConstr(0, owner)))),
		wayupConstr(0, wayupConstr(0, payment), wayupConstr(0, wayupConstr(0, wayupConstr(1, owner)))),
	} {
		value := wayupConstr(0, []any{wayupConstr(0, rawAddress, int64(-1))}, owner)
		if _, err := DecodeForeignRecovery(wayupRecoverySource(t, value, []Asset{{Unit: strings.Repeat("aa", 28), Quantity: "500"}}), "mainnet"); err == nil {
			t.Fatal("script payment or script stake was coerced into wallet key ownership")
		}
	}
	d = wayupTestDatum(t, -1)
	d.Payouts = append([]ForeignPayout{{Address: wrong, Lovelace: big.NewInt(1)}}, d.Payouts...)
	recovered, err = DecodeForeignRecovery(wayupRecoverySource(t, wayupTestData(t, d), []Asset{{Unit: strings.Repeat("aa", 28), Quantity: "500"}}), "mainnet")
	if err != nil || recovered.Seller != d.Payouts[1].Address {
		t.Fatal("did not find the authenticated owner refund after an unrelated payout", recovered, err)
	}
}
