package cardano

import (
	"bytes"
	"encoding/hex"
	"fmt"
	ledgercbor "github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/common/script"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/blinklabs-io/plutigo/lang"
	"golang.org/x/crypto/blake2b"
	"math/big"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

var cnftTestOwner = strings.Repeat("11", 28)
var cnftTestBuyer = strings.Repeat("22", 28)
var cnftTestRoyalty = strings.Repeat("33", 28)
var cnftTestFee = strings.Repeat("44", 28)
var cnftTestBoost = strings.Repeat("55", 28)
var cnftTestNFT = strings.Repeat("aa", 28) + "41"
var cnftTestOther = strings.Repeat("66", 28) + "61"

func cnftTestAddress(key string) string { a, _ := FromKeys(key, "", "mainnet"); return a }
func cnftTestValue(coins int64, assets ...Asset) CNFTValue {
	v := CNFTValue{"": big.NewInt(coins)}
	for _, a := range assets {
		q, _ := new(big.Int).SetString(a.Quantity, 10)
		v[a.Unit] = q
	}
	return v
}
func cnftTestSource(t *testing.T, profile string, datum any, v CNFTValue, index uint32) UTxO {
	t.Helper()
	raw, e := Encode(datum)
	if e != nil {
		t.Fatal(e)
	}
	hash := blake2b.Sum256(raw)
	coins, assets := CNFTValueAssets(v)
	return UTxO{Ref: Ref{TxHash: strings.Repeat("cc", 32), Index: index}, Address: cnftScriptAddress(CNFTHashes[profile]), Lovelace: coins.String(), Assets: assets, DatumType: "hash", Datum: hex.EncodeToString(raw), DatumHash: hex.EncodeToString(hash[:])}
}
func cnftTestDirect(payouts []CNFTPayout, close any, activity string) any {
	if payouts == nil {
		payouts = []CNFTPayout{{Key: cnftTestOwner, Value: cnftTestValue(100_000_000)}}
	}
	p := []any{}
	for _, x := range payouts {
		p = append(p, cnftConstr(0, cnftBytes(x.Key), CNFTValueData(x.Value)))
	}
	if close == nil {
		close = cnftConstr(1)
	}
	if activity == "" {
		activity = CNFTActivityPolicy
	}
	return cnftConstr(0, cnftBytes(cnftTestOwner), p, close, cnftBytes(CNFTActivityName), cnftBytes(activity), cnftBytes("434e4654"), cnftBytes(cnftTestBoost), cnftBytes(cnftTestFee))
}
func cnftTestEscrow(owner, policy, unlocker string) any {
	return cnftConstr(0, cnftBytes(owner), cnftConstr(0, big.NewInt(100_000_000), CNFTValueData(cnftTestValue(0, Asset{Unit: cnftTestNFT, Quantity: "1"})), big.NewInt(10), big.NewInt(20)), cnftBytes(unlocker), cnftBytes(policy))
}
func cnftTestDecode(t *testing.T, raw any) data.PlutusData {
	t.Helper()
	if original, ok := raw.(data.PlutusData); ok {
		return original
	}
	b, e := Encode(raw)
	if e != nil {
		t.Fatal(e)
	}
	d, e := data.Decode(b)
	if e != nil {
		t.Fatal(e)
	}
	return d
}
func cnftTestRawDatum(t *testing.T, u UTxO) data.PlutusData {
	t.Helper()
	d, e := data.Decode(cnftBytes(u.Datum.(string)))
	if e != nil {
		t.Fatal(e)
	}
	return d
}
func cnftTestInfo(t *testing.T, sources []UTxO, p *CNFTPlan) script.TxInfoV1 {
	t.Helper()
	info := script.TxInfoV1{Fee: big.NewInt(200_000)}
	appendDatum := func(hash string, d data.PlutusData) {
		var h common.Blake2b256
		copy(h[:], cnftBytes(hash))
		for _, old := range info.Data {
			if old.Key == h {
				if !old.Value.Equal(d) {
					t.Fatal("ambiguous datum")
				}
				return
			}
		}
		info.Data = append(info.Data, script.KeyValuePair[common.Blake2b256, data.PlutusData]{Key: h, Value: d})
	}
	for _, u := range sources {
		info.Inputs = append(info.Inputs, script.ResolvedInput(legacyPurchaseLedgerInput(t, u)))
		appendDatum(u.DatumHash, cnftTestRawDatum(t, u))
	}
	coins, assets := CNFTValueAssets(p.ExternalFunding)
	coins.Add(coins, big.NewInt(10_000_000))
	wallet := UTxO{Ref: Ref{TxHash: strings.Repeat("bb", 32), Index: 0}, Address: cnftTestAddress(p.Actor), Lovelace: coins.String(), Assets: assets}
	info.Inputs = append(info.Inputs, script.ResolvedInput(legacyPurchaseLedgerInput(t, wallet)))
	for j, o := range p.Outputs {
		coins, assets := CNFTValueAssets(o.Value)
		u := UTxO{Ref: Ref{TxHash: strings.Repeat("dd", 32), Index: uint32(j)}, Address: o.Address, Lovelace: coins.String(), Assets: assets}
		if o.DatumCBOR != "" {
			u.DatumType, u.DatumHash = "hash", o.DatumHash
			appendDatum(o.DatumHash, cnftTestDecode(t, o.Datum))
		}
		info.Outputs = append(info.Outputs, legacyPurchaseLedgerInput(t, u).Output)
	}
	var signer common.Blake2b224
	copy(signer[:], cnftBytes(p.Actor))
	info.Signatories = []common.Blake2b224{signer}
	m := map[common.Blake2b224]map[ledgercbor.ByteString]*big.Int{}
	for _, x := range p.Mint {
		var hash common.Blake2b224
		copy(hash[:], cnftBytes(x.Policy))
		if m[hash] == nil {
			m[hash] = map[ledgercbor.ByteString]*big.Int{}
		}
		m[hash][ledgercbor.NewByteString(cnftBytes(x.Name))] = new(big.Int).Set(x.Quantity)
	}
	info.Mint = common.NewMultiAsset(m)
	return info
}
func cnftTestEvaluate(t *testing.T, hash string, datum, redeemer data.PlutusData, info script.TxInfoV1, source common.Utxo, from, to *big.Int) (common.ExUnits, error) {
	t.Helper()
	var fixture struct {
		Programs map[string]struct{ Hash, CBOR string }
	}
	legacyFixture(t, "cnft-protocol-programs.json", &fixture)
	var program common.PlutusV1Script
	for _, p := range fixture.Programs {
		if p.Hash == hash {
			program = common.PlutusV1Script(cnftBytes(p.CBOR))
		}
	}
	if len(program) == 0 {
		t.Fatal("unproven program", hash)
	}
	if program.Hash().String() != hash {
		t.Fatal("program hash mismatch")
	}
	var protocol struct{ CostModels map[string]map[string]int64 }
	legacyFixture(t, "mainnet-protocol-2026-10-14.json", &protocol)
	model := protocol.CostModels["PlutusV1"]
	params := make([]int64, len(model))
	for j := range params {
		var ok bool
		params[j], ok = model[strconv.Itoa(j)]
		if !ok {
			t.Fatal("missing cost parameter")
		}
	}
	ec, e := common.PooledEvalContext(lang.LanguageVersionV1, 11, params)
	if e != nil {
		t.Fatal(e)
	}
	var purpose script.ScriptPurpose
	if datum == nil {
		var policy common.Blake2b224
		copy(policy[:], cnftBytes(hash))
		purpose = script.ScriptPurposeMinting{PolicyId: policy}
	} else {
		purpose = script.ScriptPurposeSpending{Input: source, Datum: datum}
	}
	ctx := script.NewScriptContextV1V2(info, purpose).ToPlutusData()
	if from != nil || to != nil {
		bound := func(n *big.Int, lower bool) data.PlutusData {
			tag := uint64(0)
			if !lower {
				tag = 2
			}
			extended := data.NewConstr(tag)
			closed := data.NewConstr(1)
			if n != nil {
				extended = data.NewConstr(1, data.NewInteger(n))
				if !lower {
					closed = data.NewConstr(0)
				}
			}
			return data.NewConstr(0, extended, closed)
		}
		ctx.(*data.Constr).Fields[0].(*data.Constr).Fields[6] = data.NewConstr(0, bound(from, true), bound(to, false))
	}
	return program.Evaluate(datum, redeemer, ctx, common.ExUnits{Memory: 100_000_000, Steps: 100_000_000_000}, ec)
}
func cnftTestAll(t *testing.T, sources []UTxO, p *CNFTPlan, mutate func(*script.TxInfoV1)) []error {
	t.Helper()
	info := cnftTestInfo(t, sources, p)
	if mutate != nil {
		mutate(&info)
	}
	errs := []error{}
	for j, u := range sources {
		resolved := legacyPurchaseLedgerInput(t, u)
		_, e := cnftTestEvaluate(t, CNFTHashes[p.Profile], cnftTestRawDatum(t, u), cnftTestDecode(t, p.Redeemer), info, resolved, p.ValidFromMs, p.ValidToMs)
		errs = append(errs, e)
		_ = j
	}
	for _, m := range p.Mint {
		_, e := cnftTestEvaluate(t, m.Policy, nil, cnftTestDecode(t, m.Redeemer), info, common.Utxo{}, p.ValidFromMs, p.ValidToMs)
		errs = append(errs, e)
	}
	return errs
}
func cnftTestWantAll(t *testing.T, errs []error, want bool) {
	t.Helper()
	passed := true
	for _, e := range errs {
		if e != nil {
			passed = false
		}
	}
	if passed != want {
		t.Fatalf("unexpected exact program outcome: want %v, errors %v", want, errs)
	}
}
func TestCNFTPinnedProgramsAndMintDependencies(t *testing.T) {
	var f struct {
		Programs map[string]struct{ Hash, CBOR, PublishedEnvelopeCbor string }
	}
	legacyFixture(t, "cnft-protocol-programs.json", &f)
	for name, p := range f.Programs {
		t.Run(name, func(t *testing.T) {
			program := common.PlutusV1Script(cnftBytes(p.CBOR))
			if program.Hash().String() != p.Hash {
				t.Fatal("program mismatch")
			}
			if p.PublishedEnvelopeCbor != "" {
				var bytes []byte
				if e := Decode(cnftBytes(p.PublishedEnvelopeCbor), &bytes); e != nil || hex.EncodeToString(bytes) != p.CBOR {
					t.Fatal("published program differs", e)
				}
			}
			if name == "exchanger" {
				for _, parameter := range []string{CNFTRewardUnit[:56], CNFTCounterUnit[:56], CNFTExchangerEmergencyKey} {
					if !bytes.Contains(program, cnftBytes(parameter)) {
						t.Fatal("missing applied parameter")
					}
				}
			}
		})
	}
	for _, policy := range []string{CNFTActivityPolicy, CNFTIncompatibleActivityPolicy, CNFTBidPolicy} {
		program := common.PlutusV1Script(cnftBytes(cnftMintPrograms[policy]))
		if program.Hash().String() != policy {
			t.Fatal("runtime mint program differs")
		}
	}
}
func TestCNFTDirectAskAndExistingOfferExactPrograms(t *testing.T) {
	boost := cnftTestBoost + "434e4654"
	for _, offer := range []bool{false, true} {
		t.Run(fmt.Sprintf("offer%v", offer), func(t *testing.T) {
			sourceValue := cnftTestValue(2_000_000, Asset{Unit: cnftTestNFT, Quantity: "1"}, Asset{Unit: boost, Quantity: "2"}, Asset{Unit: cnftTestOther, Quantity: "3"})
			var payouts []CNFTPayout
			action := "buy"
			if offer {
				sourceValue = cnftTestValue(100_000_000, Asset{Unit: boost, Quantity: "2"}, Asset{Unit: cnftTestOther, Quantity: "3"})
				payouts = []CNFTPayout{{Key: cnftTestOwner, Value: cnftTestValue(0, Asset{Unit: cnftTestNFT, Quantity: "1"})}, {Key: cnftTestFee, Value: cnftTestValue(1_000_000)}, {Key: cnftTestFee, Value: cnftTestValue(1_000_000)}}
				action = "accept"
			}
			u := cnftTestSource(t, "cnft-v3-direct", cnftTestDirect(payouts, nil, ""), sourceValue, 0)
			p, e := PlanCNFTDirectSpend(u, "mainnet", cnftTestAddress(cnftTestBuyer), action, cnftTestNFT, nil, nil)
			if e != nil {
				t.Fatal(e)
			}
			cnftTestWantAll(t, cnftTestAll(t, []UTxO{u}, p, nil), true)
			cnftTestWantAll(t, cnftTestAll(t, []UTxO{u}, p, func(info *script.TxInfoV1) { info.Outputs = info.Outputs[:len(info.Outputs)-2] }), false)
			cnftTestWantAll(t, cnftTestAll(t, []UTxO{u}, p, func(info *script.TxInfoV1) { info.Signatories = append(info.Signatories, common.Blake2b224{}) }), false)
			for _, m := range p.Mint {
				if m.Quantity.Sign() <= 0 || m.Policy != CNFTActivityPolicy || m.Name != CNFTActivityName {
					t.Fatal("wrong mint obligation")
				}
			}
			mapped, e := cnftSum(p.SourceTransfers)
			if e != nil {
				t.Fatal(e)
			}
			for unit, q := range p.SourceValue {
				if cnftQuantity(mapped, unit).Cmp(q) != 0 {
					t.Fatal("unmapped source unit", unit)
				}
			}
		})
	}
}
func TestCNFTDirectCloseAndExpiryProgramBoundaries(t *testing.T) {
	close := cnftConstr(0, cnftConstr(0, cnftConstr(0, big.NewInt(1000)), cnftConstr(0, cnftBytes(cnftTestRoyalty)), CNFTValueData(cnftTestValue(1_000_000, Asset{Unit: cnftTestNFT, Quantity: "1"}))))
	u := cnftTestSource(t, "cnft-v3-direct", cnftTestDirect(nil, close, ""), cnftTestValue(2_000_000, Asset{Unit: cnftTestNFT, Quantity: "1"}), 0)
	p, e := PlanCNFTDirectSpend(u, "mainnet", cnftTestAddress(cnftTestBuyer), "buy", cnftTestNFT, big.NewInt(100), big.NewInt(1000))
	if e != nil {
		t.Fatal(e)
	}
	cnftTestWantAll(t, cnftTestAll(t, []UTxO{u}, p, nil), true)
	p.ValidToMs = big.NewInt(1001)
	cnftTestWantAll(t, cnftTestAll(t, []UTxO{u}, p, nil), false)
	for _, action := range []string{"close", "emergency-close", "cancel"} {
		actor := cnftTestOwner
		if action == "emergency-close" {
			actor = cnftTestRoyalty
		}
		p, e = PlanCNFTDirectSpend(u, "mainnet", cnftTestAddress(actor), action, "", big.NewInt(1001), nil)
		if e != nil {
			t.Fatal(e)
		}
		cnftTestWantAll(t, cnftTestAll(t, []UTxO{u}, p, nil), true)
		if len(p.Outputs) != 1 || p.Outputs[0].Value[cnftTestNFT].Cmp(big.NewInt(1)) != 0 || cnftQuantity(p.Outputs[0].Value, "").Int64() != 2_000_000 {
			t.Fatal("partial recovery")
		}
	}
}
func TestCNFTDirectIncompatiblePolicyHasImmutableIndependentRejection(t *testing.T) {
	u := cnftTestSource(t, "cnft-v3-direct", cnftTestDirect(nil, nil, CNFTIncompatibleActivityPolicy), cnftTestValue(2_000_000, Asset{Unit: cnftTestNFT, Quantity: "1"}), 0)
	if _, e := PlanCNFTDirectSpend(u, "mainnet", cnftTestAddress(cnftTestBuyer), "buy", cnftTestNFT, nil, nil); e == nil {
		t.Fatal("incompatible pair admitted")
	}
	compatible := cnftTestSource(t, "cnft-v3-direct", cnftTestDirect(nil, nil, CNFTActivityPolicy), cnftTestValue(2_000_000, Asset{Unit: cnftTestNFT, Quantity: "1"}), 0)
	p, e := PlanCNFTDirectSpend(compatible, "mainnet", cnftTestAddress(cnftTestBuyer), "buy", cnftTestNFT, nil, nil)
	if e != nil {
		t.Fatal(e)
	}
	for j := range p.Outputs {
		v := p.Outputs[j].Value
		if q := v[CNFTActivityPolicy+CNFTActivityName]; q != nil {
			v[CNFTIncompatibleActivityPolicy+CNFTActivityName] = q
			delete(v, CNFTActivityPolicy+CNFTActivityName)
		}
	}
	p.Mint[0], e = CNFTMintRequirement(CNFTIncompatibleActivityPolicy, CNFTActivityName, p.Mint[0].Quantity)
	if e != nil {
		t.Fatal(e)
	}
	errs := cnftTestAll(t, []UTxO{u}, p, nil)
	if len(errs) != 2 || errs[0] != nil || errs[1] == nil {
		t.Fatalf("expected DirectSale acceptance and paired mint-policy rejection, got %v", errs)
	}

	// The immutable525 allowlist can only be satisfied by another script input.
	// Adding either allowed validator makes525 accept and DirectSale reject its
	// exactly-one-script-input constraint; no joint context admits this pair.
	for _, allowed := range []string{"61baea08ca42ef952c98dc127a7b305aab451821d85d287f889fdb44", "eb89e26f9213e3bc001842ff196bc0f9b1a5045a508916fee7137959"} {
		extra := UTxO{Ref: Ref{TxHash: strings.Repeat("ee", 32), Index: 0}, Address: cnftScriptAddress(allowed), Lovelace: "2000000", DatumType: "hash", DatumHash: strings.Repeat("00", 32)}
		joint := cnftTestAll(t, []UTxO{u}, p, func(info *script.TxInfoV1) {
			info.Inputs = append(info.Inputs, script.ResolvedInput(legacyPurchaseLedgerInput(t, extra)))
		})
		if len(joint) != 2 || joint[0] == nil || joint[1] != nil {
			t.Fatalf("525 companion incompatibility %s: %v", allowed, joint)
		}
	}
}
func TestCNFTEscrowRecoveryWithAuthenticatedBidBurn(t *testing.T) {
	witness := CNFTBidPolicy + CNFTEscrowHash
	for _, hasWitness := range []bool{false, true} {
		v := cnftTestValue(100_000_000, Asset{Unit: cnftTestOther, Quantity: "3"})
		if hasWitness {
			v[witness] = big.NewInt(1)
		}
		u := cnftTestSource(t, "cnft-v3-escrow", cnftTestEscrow(cnftTestOwner, CNFTBidPolicy, LegacyCNFTV3Hash), v, 0)
		p, e := PlanCNFTEscrowCancel(u, "mainnet", cnftTestAddress(cnftTestOwner))
		if e != nil {
			t.Fatal(e)
		}
		cnftTestWantAll(t, cnftTestAll(t, []UTxO{u}, p, nil), true)
		cnftTestWantAll(t, cnftTestAll(t, []UTxO{u}, p, func(info *script.TxInfoV1) { info.Signatories = []common.Blake2b224{{}} }), false)
		if _, e := PlanCNFTEscrowCancel(u, "mainnet", cnftTestAddress(cnftTestBuyer)); e == nil {
			t.Fatal("wrong owner accepted")
		}
		if hasWitness {
			m := p.Mint[0]
			if m.Policy != CNFTBidPolicy || m.Quantity.Int64() != -1 {
				t.Fatal("wrong witness burn")
			}
			p.Outputs[0].Value[witness] = big.NewInt(1)
			cnftTestWantAll(t, cnftTestAll(t, []UTxO{u}, p, nil), false)
		}
	}
}
func TestCNFTExchangerRedemptionAndCounterConservation(t *testing.T) {
	for _, policy := range []string{CNFTActivityPolicy, CNFTIncompatibleActivityPolicy} {
		t.Run(policy, func(t *testing.T) {
			counterDatum := cnftConstr(1, cnftConstr(0, big.NewInt(10), cnftBytes(policy), cnftBytes(CNFTActivityName)))
			counter := cnftTestSource(t, "cnft-v3-exchanger", counterDatum, cnftTestValue(5_000_000, Asset{Unit: CNFTCounterUnit, Quantity: "1"}, Asset{Unit: CNFTRewardUnit, Quantity: "100"}, Asset{Unit: cnftTestOther, Quantity: "7"}), 0)
			escrows := []UTxO{}
			for j, owner := range []string{cnftTestOwner, cnftTestBuyer} {
				escrows = append(escrows, cnftTestSource(t, "cnft-v3-exchanger", cnftConstr(0, cnftConstr(0, cnftBytes(owner))), cnftTestValue(2_000_000, Asset{Unit: policy + CNFTActivityName, Quantity: strconv.Itoa(j + 3)}, Asset{Unit: cnftTestOther, Quantity: "5"}), uint32(j+1)))
			}
			p, e := PlanCNFTExchange(counter, escrows, "mainnet", cnftTestAddress(cnftTestBuyer))
			if e != nil {
				t.Fatal(e)
			}
			sources := append([]UTxO{counter}, escrows...)
			cnftTestWantAll(t, cnftTestAll(t, sources, p, nil), true)
			if len(p.Outputs) != 3 || len(p.Mint) != 1 || p.Mint[0].Quantity.Int64() != -7 || cnftQuantity(p.Outputs[2].Value, CNFTRewardUnit).Int64() != 93 {
				t.Fatal("incorrect conversion")
			}
			continued, e := ParseCNFTExchangerDatum(p.Outputs[2].Datum)
			if e != nil || continued.Count.Int64() != 17 {
				t.Fatal("incorrect counter update", e)
			}
			p.Outputs[0].Value[CNFTRewardUnit].Sub(p.Outputs[0].Value[CNFTRewardUnit], big.NewInt(1))
			cnftTestWantAll(t, cnftTestAll(t, sources, p, nil), false)
			p.Outputs[0].Value[CNFTRewardUnit].Add(p.Outputs[0].Value[CNFTRewardUnit], big.NewInt(1))
			p.Mint[0].Quantity = big.NewInt(-6)
			cnftTestWantAll(t, cnftTestAll(t, sources, p, nil), false)
			if _, e := PlanCNFTExchange(counter, []UTxO{escrows[0], escrows[0]}, "mainnet", cnftTestAddress(cnftTestBuyer)); e == nil {
				t.Fatal("duplicate source accepted")
			}
		})
	}
}
func TestCNFTLegacyExactPayoutsBothBooleansAndRoyaltyRounding(t *testing.T) {
	for _, profile := range []string{"cnft-v1", "cnft-v2"} {
		for _, refund := range []bool{false, true} {
			for _, royalty := range []int64{0, 20, 50} {
				if profile == "cnft-v1" && royalty != 0 {
					continue
				}
				t.Run(fmt.Sprintf("%s refund%v royalty%d", profile, refund, royalty), func(t *testing.T) {
					flag := uint64(0)
					if refund {
						flag = 1
					}
					datum := cnftConstr(0, cnftBytes(cnftTestOwner), big.NewInt(100_000_001), cnftConstr(flag))
					if profile == "cnft-v2" {
						datum = cnftConstr(0, cnftBytes(cnftTestOwner), cnftBytes(cnftTestRoyalty), cnftConstr(0, big.NewInt(100_000_001), big.NewInt(royalty)), cnftConstr(flag))
					}
					u := cnftTestSource(t, profile, datum, cnftTestValue(2_000_000, Asset{Unit: cnftTestNFT, Quantity: "1"}, Asset{Unit: cnftTestOther, Quantity: "2"}), 0)
					p, e := PlanCNFTLegacySpend(u, profile, "mainnet", cnftTestAddress(cnftTestBuyer), "buy", cnftTestNFT)
					if e != nil {
						t.Fatal(e)
					}
					cnftTestWantAll(t, cnftTestAll(t, []UTxO{u}, p, nil), true)
					for _, delta := range []int64{-1, 1} {
						p.Outputs[0].Value[""].Add(p.Outputs[0].Value[""], big.NewInt(delta))
						cnftTestWantAll(t, cnftTestAll(t, []UTxO{u}, p, nil), false)
						p.Outputs[0].Value[""].Sub(p.Outputs[0].Value[""], big.NewInt(delta))
					}
					p.Outputs[0], p.Outputs[1] = p.Outputs[1], p.Outputs[0]
					cnftTestWantAll(t, cnftTestAll(t, []UTxO{u}, p, nil), false)
					p.Outputs[0], p.Outputs[1] = p.Outputs[1], p.Outputs[0]
					for j := 0; j < p.ExactPayoutCount; j++ {
						p.Outputs[j].Value[cnftTestOther] = big.NewInt(1)
						cnftTestWantAll(t, cnftTestAll(t, []UTxO{u}, p, nil), false)
						delete(p.Outputs[j].Value, cnftTestOther)
					}
					recovery, e := PlanCNFTLegacySpend(u, profile, "mainnet", cnftTestAddress(cnftTestOwner), "cancel", "")
					if e != nil {
						t.Fatal(e)
					}
					if !recovery.RequiresOwnerInput {
						t.Fatal("owner input prerequisite absent")
					}
					cnftTestWantAll(t, cnftTestAll(t, []UTxO{u}, recovery, nil), true)
					cnftTestWantAll(t, cnftTestAll(t, []UTxO{u}, recovery, func(info *script.TxInfoV1) { info.Inputs = info.Inputs[:1] }), false)
					if _, e := PlanCNFTLegacySpend(u, profile, "mainnet", cnftTestAddress(cnftTestBuyer), "cancel", ""); e == nil {
						t.Fatal("adapter omitted owner signature requirement")
					}
				})
			}
		}
	}
}
func TestCNFTLegacyAliasedRecipientsKeepTheirDistinctExactPositions(t *testing.T) {
	for _, owner := range []string{CNFTFeeKey, cnftTestOwner} {
		datum := cnftConstr(0, cnftBytes(owner), cnftBytes(owner), cnftConstr(0, big.NewInt(100_000_001), big.NewInt(50)), cnftConstr(1))
		u := cnftTestSource(t, "cnft-v2", datum, cnftTestValue(2_000_000, Asset{Unit: cnftTestNFT, Quantity: "1"}), 0)
		p, e := PlanCNFTLegacySpend(u, "cnft-v2", "mainnet", cnftTestAddress(cnftTestBuyer), "buy", cnftTestNFT)
		if e != nil {
			t.Fatal(e)
		}
		cnftTestWantAll(t, cnftTestAll(t, []UTxO{u}, p, nil), true)
		if p.ExactPayoutCount != 3 {
			t.Fatal("aliased output prefix was merged")
		}
	}
}

func TestCNFTOrderProjectionsNativeMixedAndBroadRecovery(t *testing.T) {
	for _, coins := range []int64{0, 10_000_000} {
		wanted := cnftTestValue(coins, Asset{Unit: cnftTestOther, Quantity: "100"})
		u := cnftTestSource(t, "cnft-v3-direct", cnftTestDirect([]CNFTPayout{{Key: cnftTestOwner, Value: wanted}}, nil, ""), cnftTestValue(2_000_000, Asset{Unit: cnftTestNFT, Quantity: "1"}), 0)
		order, e := DecodeForeignOrder(u, "mainnet")
		if e != nil {
			t.Fatal(e)
		}
		if order.RecoveryOnly || order.Price.Cmp(big.NewInt(coins)) != 0 || len(order.CNFT.PriceAssets) != 1 || order.CNFT.PriceAssets[0].Quantity != "100" {
			t.Fatal("native consideration lost", order)
		}
		doc := CNFTListingDocument(u, order)
		if doc["priceLovelace"] != strconv.FormatInt(coins, 10) || doc["priceAssets"] == nil || coins == 0 && doc["nativePrice"] == nil || coins > 0 && doc["nativePrice"] != nil {
			t.Fatal(doc)
		}
		p, e := PlanCNFTDirectSpend(u, "mainnet", cnftTestAddress(cnftTestBuyer), "buy", cnftTestNFT, nil, nil)
		if e != nil {
			t.Fatal(e)
		}
		cnftTestWantAll(t, cnftTestAll(t, []UTxO{u}, p, nil), true)
	}
	for _, profile := range []string{"cnft-v1", "cnft-v2", "cnft-v3-direct"} {
		var datum any
		switch profile {
		case "cnft-v1":
			datum = cnftConstr(0, cnftBytes(cnftTestOwner), big.NewInt(100_000_000), cnftConstr(0))
		case "cnft-v2":
			datum = cnftConstr(0, cnftBytes(cnftTestOwner), cnftBytes(cnftTestRoyalty), cnftConstr(0, big.NewInt(100_000_000), big.NewInt(0)), cnftConstr(1))
		default:
			datum = cnftTestDirect(nil, nil, "")
		}
		u := cnftTestSource(t, profile, datum, cnftTestValue(3_000_000, Asset{Unit: cnftTestNFT, Quantity: "1"}, Asset{Unit: strings.Repeat("bb", 28) + "42", Quantity: "1"}, Asset{Unit: cnftTestOther, Quantity: "7"}), 0)
		o, e := DecodeForeignOrder(u, "mainnet")
		if e != nil {
			t.Fatal(e)
		}
		if o.RecoveryOnly || o.Price.Sign() <= 0 || o.Policy+o.Name != cnftTestNFT {
			t.Fatal("qualified raw basket lost its authenticated price", o)
		}
		var p *CNFTPlan
		if profile == "cnft-v3-direct" {
			p, e = PlanCNFTDirectSpend(u, "mainnet", cnftTestAddress(cnftTestOwner), "cancel", "", nil, nil)
		} else {
			p, e = PlanCNFTLegacySpend(u, profile, "mainnet", cnftTestAddress(cnftTestOwner), "cancel", "")
		}
		if e != nil {
			t.Fatal(e)
		}
		cnftTestWantAll(t, cnftTestAll(t, []UTxO{u}, p, nil), true)
		if !reflect.DeepEqual(p.Outputs[0].Value, p.SourceValue) {
			t.Fatal("basket source Value lost")
		}
	}
}
