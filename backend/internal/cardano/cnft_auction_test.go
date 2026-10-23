package cardano

import (
	"encoding/hex"
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"github.com/blinklabs-io/gouroboros/ledger/common/script"
	"github.com/blinklabs-io/plutigo/data"
	"github.com/blinklabs-io/plutigo/lang"
	"golang.org/x/crypto/blake2b"
	"math/big"
	"strconv"
	"strings"
	"testing"
)

func cnftAuctionEvaluate(t *testing.T, hash string, datum, redeemer data.PlutusData, info script.TxInfoV1, source common.Utxo, from, to *big.Int) (common.ExUnits, error) {
	t.Helper()
	if hash != CNFTAuctionHash {
		return cnftTestEvaluate(t, hash, datum, redeemer, info, source, from, to)
	}
	var fixture struct{ Hash, CBOR string }
	legacyFixture(t, "cnft-auction-program.json", &fixture)
	program := common.PlutusV1Script(cnftBytes(fixture.CBOR))
	if fixture.Hash != hash || program.Hash().String() != hash {
		t.Fatal("auction program hash mismatch")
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

func cnftAuctionFixture(t *testing.T, highest bool) UTxO {
	t.Helper()
	percentages := &data.Map{Pairs: [][2]data.PlutusData{{data.NewByteString(cnftBytes(cnftTestRoyalty)), data.NewInteger(big.NewInt(25))}, {data.NewByteString(cnftBytes(cnftTestFee)), data.NewInteger(big.NewInt(25))}, {data.NewByteString(cnftBytes(cnftTestOwner)), data.NewInteger(big.NewInt(950))}}}
	high := cnftConstr(1)
	coins := int64(3_000_000)
	if highest {
		high = cnftConstr(0, cnftConstr(0, cnftBytes(cnftTestRoyalty), big.NewInt(100_000_000), big.NewInt(10)))
		coins += 100_000_000
	}
	advertised := cnftTestValue(0, Asset{cnftTestNFT, "1"}, Asset{strings.Repeat("ab", 28), "7"})
	datum := cnftConstr(0, cnftBytes(cnftTestOwner), big.NewInt(10_000), big.NewInt(30_000), big.NewInt(50_000_000), percentages, high, cnftBytes(CNFTEscrowHash), CNFTValueData(advertised), cnftBytes(CNFTBidPolicy), cnftBytes(CNFTActivityName), cnftBytes(CNFTActivityPolicy), cnftConstr(0, cnftBytes(cnftTestOwner)), cnftBytes("434e4654"), cnftBytes(cnftTestBoost), cnftBytes(cnftTestFee))
	raw, e := Encode(datum)
	if e != nil {
		t.Fatal(e)
	}
	h := blake2b.Sum256(raw)
	v := cnftTestValue(coins, Asset{cnftTestNFT, "1"}, Asset{strings.Repeat("ab", 28), "7"}, Asset{cnftTestOther, "3"}, Asset{cnftTestBoost + "434e4654", "2"})
	lovelace, assets := CNFTValueAssets(v)
	return UTxO{Ref: Ref{TxHash: strings.Repeat("cc", 32), Index: 0}, Address: cnftScriptAddress(CNFTAuctionHash), Lovelace: lovelace.String(), Assets: assets, DatumType: "hash", DatumHash: hex.EncodeToString(h[:]), Datum: hex.EncodeToString(raw)}
}
func cnftAuctionBidFixture(t *testing.T, key string, amount, time int64, index uint32) UTxO {
	wanted := cnftTestValue(0, Asset{cnftTestNFT, "1"}, Asset{strings.Repeat("ab", 28), "7"})
	datum := cnftConstr(0, cnftBytes(key), cnftConstr(0, big.NewInt(amount), CNFTValueData(wanted), big.NewInt(1), big.NewInt(time)), cnftBytes(CNFTAuctionHash), cnftBytes(CNFTBidPolicy))
	return cnftTestSource(t, "cnft-v3-escrow", datum, cnftTestValue(amount+3_000_000, Asset{CNFTBidPolicy + CNFTEscrowHash, "1"}, Asset{cnftTestOther, "4"}), index)
}
func cnftAuctionAll(t *testing.T, p *CNFTAuctionPlan, mutate func(*script.TxInfoV1)) []error {
	t.Helper()
	sources := []UTxO{}
	for _, s := range p.Spends {
		sources = append(sources, s.Source)
	}
	info := cnftTestInfo(t, sources, p.CNFTPlan)
	if mutate != nil {
		mutate(&info)
	}
	errs := []error{}
	for _, s := range p.Spends {
		hash := CNFTEscrowHash
		if s.Source.Ref == p.Spends[0].Source.Ref {
			hash = CNFTAuctionHash
		}
		_, e := cnftAuctionEvaluate(t, hash, cnftTestRawDatum(t, s.Source), cnftTestDecode(t, s.Redeemer), info, legacyPurchaseLedgerInput(t, s.Source), p.ValidFromMs, p.ValidToMs)
		errs = append(errs, e)
	}
	for _, m := range p.Mint {
		_, e := cnftAuctionEvaluate(t, m.Policy, nil, cnftTestDecode(t, m.Redeemer), info, common.Utxo{}, p.ValidFromMs, p.ValidToMs)
		errs = append(errs, e)
	}
	return errs
}
func TestCNFTAuctionCollectExactPublishedPrograms(t *testing.T) {
	for _, previous := range []bool{false, true} {
		t.Run(strconv.FormatBool(previous), func(t *testing.T) {
			u := cnftAuctionFixture(t, previous)
			bids := []UTxO{cnftAuctionBidFixture(t, cnftTestBuyer, 110_000_000, 20, 1), cnftAuctionBidFixture(t, cnftTestFee, 120_000_000, 25, 2)}
			p, e := PlanCNFTAuction(u, bids, "mainnet", cnftTestAddress(cnftTestBuyer), "collect-bids", big.NewInt(20000), big.NewInt(25000))
			if e != nil {
				t.Fatal(e)
			}
			if p.Winner.Owner != cnftTestFee || p.EconomicPrice.Sign() != 0 || p.Mint[0].Quantity.String() != "-2" || len(p.Spends) != 3 {
				t.Fatal("collection semantics differ", p)
			}
			cnftTestWantAll(t, cnftAuctionAll(t, p, nil), true)
			cnftTestWantAll(t, cnftAuctionAll(t, p, func(info *script.TxInfoV1) { info.Outputs = info.Outputs[:1] }), false)
			cnftTestWantAll(t, cnftAuctionAll(t, p, func(info *script.TxInfoV1) { info.Inputs = info.Inputs[1:] }), false)
		})
	}
}
func TestCNFTAuctionCloseAndEmergencyExactPublishedPrograms(t *testing.T) {
	for _, test := range []struct {
		high   bool
		action string
		actor  string
	}{{true, "close", cnftTestBuyer}, {false, "close", cnftTestBuyer}, {true, "emergency-close", cnftTestOwner}, {false, "emergency-close", cnftTestOwner}} {
		t.Run(test.action+strconv.FormatBool(test.high), func(t *testing.T) {
			u := cnftAuctionFixture(t, test.high)
			p, e := PlanCNFTAuction(u, nil, "mainnet", cnftTestAddress(test.actor), test.action, big.NewInt(31000), big.NewInt(35000))
			if e != nil {
				t.Fatal(e)
			}
			cnftTestWantAll(t, cnftAuctionAll(t, p, nil), true)
			if test.action == "close" && test.high {
				if p.EconomicPrice.String() != "100000000" || len(p.Mint) != 1 || p.Mint[0].Quantity.String() != "10" {
					t.Fatal("winning price/activity changed", p)
				}
				cnftTestWantAll(t, cnftAuctionAll(t, p, func(info *script.TxInfoV1) { info.Outputs = info.Outputs[:len(info.Outputs)-1] }), false)
			} else if len(p.Mint) != 0 || p.EconomicPrice.Sign() != 0 {
				t.Fatal("recovery acquired trade mint/price")
			}
		})
	}
}
func TestCNFTAuctionRejectsInvalidCouplingAndReviewInputs(t *testing.T) {
	u := cnftAuctionFixture(t, true)
	bid := cnftAuctionBidFixture(t, cnftTestBuyer, 110_000_000, 20, 1)
	for _, name := range []string{"network", "source-hash", "missing-bid", "duplicate-bid", "low-bid", "late-original-bid", "wrong-unlocker", "missing-witness", "wrong-wanted", "close-early", "close-with-bid", "wrong-emergency"} {
		t.Run(name, func(t *testing.T) {
			a, bids, network, action, key := u, []UTxO{bid}, "mainnet", "collect-bids", cnftTestBuyer
			from, to := big.NewInt(20000), big.NewInt(25000)
			switch name {
			case "network":
				network = "preprod"
			case "source-hash":
				a.DatumHash = strings.Repeat("00", 32)
			case "missing-bid":
				bids = nil
			case "duplicate-bid":
				bids = append(bids, bid)
			case "low-bid":
				bids = []UTxO{cnftAuctionBidFixture(t, cnftTestBuyer, 99_000_000, 20, 1)}
			case "late-original-bid":
				bids = []UTxO{cnftAuctionBidFixture(t, cnftTestBuyer, 110_000_000, 10000, 1)}
			case "missing-witness":
				bids[0].Assets = nil
			case "close-early":
				action = "close"
				bids = nil
			case "close-with-bid":
				action = "close"
				from, to = big.NewInt(31000), big.NewInt(35000)
			case "wrong-emergency":
				action = "emergency-close"
				bids = nil
			case "wrong-unlocker", "wrong-wanted":
				d, _ := AuthenticatedDatum(bids[0])
				_, f, _ := Constr(d)
				if name == "wrong-unlocker" {
					f[2] = cnftBytes(CNFTExchangerHash)
				} else {
					_, v, _ := Constr(f[1])
					v[1] = CNFTValueData(cnftTestValue(0, Asset{cnftTestOther, "1"}))
				}
				raw, _ := Encode(d)
				h := blake2b.Sum256(raw)
				bids[0].Datum = hex.EncodeToString(raw)
				bids[0].DatumHash = hex.EncodeToString(h[:])
			}
			if _, e := PlanCNFTAuction(a, bids, network, cnftTestAddress(key), action, from, to); e == nil {
				t.Fatal("invalid coupled operation admitted", name)
			}
		})
	}
}

func TestCNFTAuctionOriginalPercentageOrderAndWord64NativeValue(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		t.Run(strconv.FormatBool(reverse), func(t *testing.T) {
			u := cnftAuctionFixture(t, true)
			tree, e := data.Decode(cnftBytes(u.Datum.(string)))
			if e != nil {
				t.Fatal(e)
			}
			d := tree.(*data.Constr)
			d.Fields[5].(*data.Constr).Fields[0].(*data.Constr).Fields[1] = data.NewInteger(big.NewInt(100_000_039))
			u.Lovelace = "103000039"
			percentages := d.Fields[4].(*data.Map)
			if reverse {
				percentages.Pairs[0], percentages.Pairs[1] = percentages.Pairs[1], percentages.Pairs[0]
			}
			maximum := new(big.Int).SetUint64(^uint64(0))
			unit := strings.Repeat("ab", 28)
			for i := range u.Assets {
				if u.Assets[i].Unit == unit {
					u.Assets[i].Quantity = maximum.String()
				}
			}
			for _, policy := range d.Fields[7].(*data.Map).Pairs {
				if hex.EncodeToString(policy[0].(*data.ByteString).Inner) == unit {
					policy[1].(*data.Map).Pairs[0][1] = data.NewInteger(maximum)
				}
			}
			raw, e := data.Encode(d)
			if e != nil {
				t.Fatal(e)
			}
			hash := blake2b.Sum256(raw)
			u.Datum, u.DatumHash = hex.EncodeToString(raw), hex.EncodeToString(hash[:])
			p, e := PlanCNFTAuction(u, nil, "mainnet", cnftTestAddress(cnftTestBuyer), "close", big.NewInt(31000), big.NewInt(35000))
			if e != nil {
				t.Fatal(e)
			}
			cnftTestWantAll(t, cnftAuctionAll(t, p, nil), true)
			wanted := "2500000"
			if reverse {
				wanted = "2500001"
			}
			found := false
			for _, out := range p.Outputs {
				if out.Label == "Winning bid distributed by authenticated percentages" && out.Address == cnftTestAddress(cnftTestRoyalty) {
					found = true
					if out.Value[""].String() != wanted {
						t.Fatal("original equal-weight percentage order was lost", out)
					}
				}
			}
			if !found || p.Outputs[0].Value[unit].Cmp(maximum) != 0 {
				t.Fatal("raw native quantity or percentage recipient lost")
			}
		})
	}
}
