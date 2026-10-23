package cardano

import (
	"github.com/blinklabs-io/gouroboros/ledger/common"
	"math/big"
	"strings"
	"testing"
)

func cnftValueProgramProof(t *testing.T, u UTxO, p *CNFTPlan) {
	t.Helper()
	info := cnftTestInfo(t, []UTxO{u}, p)
	_, e := cnftTestEvaluate(t, CNFTHashes[p.Profile], cnftTestRawDatum(t, u), cnftTestDecode(t, p.Redeemer), info, legacyPurchaseLedgerInput(t, u), p.ValidFromMs, p.ValidToMs)
	if e != nil {
		t.Fatal(e)
	}
	for _, m := range p.Mint {
		if _, e := cnftTestEvaluate(t, m.Policy, nil, cnftTestDecode(t, m.Redeemer), info, common.Utxo{}, nil, nil); e != nil {
			t.Fatal(e)
		}
	}
}
func TestCNFTExplicitValueFormsExecuteOriginalPrograms(t *testing.T) {
	token := strings.Repeat("ab", 28)
	wanted := strings.Repeat("bc", 28) + "42"
	max := new(big.Int).SetUint64(^uint64(0))
	for _, profile := range []string{"cnft-v1", "cnft-v2", "cnft-v3-direct"} {
		t.Run(profile, func(t *testing.T) {
			var datum any
			if profile == "cnft-v1" {
				datum = cnftConstr(0, cnftBytes(cnftTestOwner), big.NewInt(100_000_000), cnftConstr(1))
			} else if profile == "cnft-v2" {
				datum = cnftConstr(0, cnftBytes(cnftTestOwner), cnftBytes(cnftTestRoyalty), cnftConstr(0, big.NewInt(100_000_000), big.NewInt(25)), cnftConstr(1))
			} else {
				datum = cnftConstr(0, cnftBytes(cnftTestOwner), []any{cnftConstr(0, cnftBytes(cnftTestOwner), CNFTValueData(cnftTestValue(100_000_000, Asset{wanted, "3"}))), cnftConstr(0, cnftBytes(cnftTestRoyalty), CNFTValueData(cnftTestValue(1_000_000, Asset{wanted, "2"})))}, cnftConstr(1), cnftBytes(CNFTActivityName), cnftBytes(CNFTActivityPolicy), cnftBytes("434e4654"), cnftBytes(cnftTestBoost), cnftBytes(cnftTestFee))
			}
			u := cnftTestSource(t, profile, datum, cnftTestValue(3_000_000, Asset{cnftTestNFT, "2"}, Asset{token, max.String()}, Asset{cnftTestOther, "7"}, Asset{cnftTestBoost + "434e4654", "3"}), 0)
			selected := []Asset{{cnftTestNFT, "1"}, {token, new(big.Int).Sub(max, big.NewInt(1)).String()}}
			var p *CNFTPlan
			var e error
			if profile == "cnft-v3-direct" {
				p, e = PlanCNFTDirectSpend(u, "mainnet", cnftTestAddress(cnftTestBuyer), "buy", "", nil, nil, selected)
			} else {
				p, e = PlanCNFTLegacySpend(u, profile, "mainnet", cnftTestAddress(cnftTestBuyer), "buy", "", selected)
			}
			if e != nil {
				t.Fatal(e)
			}
			cnftValueProgramProof(t, u, p)
			var got CNFTValue
			for _, x := range p.SourceTransfers {
				if x.Key == cnftTestBuyer {
					got = x.Value
				}
			}
			if cnftQuantity(got, token).Cmp(new(big.Int).Sub(max, big.NewInt(1))) != 0 || cnftQuantity(got, cnftTestNFT).String() != "1" {
				t.Fatal("selected raw basket changed", got)
			}
			for _, bad := range [][]Asset{{{token, "0"}}, {{token, "18446744073709551616"}}, {{token, "1"}, {token, "1"}}, {{wanted, "1"}}} {
				if _, e := cnftSelectedReceives(p.SourceValue, "", [][]Asset{bad}); e == nil {
					t.Fatal("invalid receives admitted", bad)
				}
			}
		})
	}
}
func TestCNFTMultiTargetExistingOfferKeepsSourceAndWalletFundingSeparate(t *testing.T) {
	extra := strings.Repeat("bc", 28) + "42"
	datum := cnftConstr(0, cnftBytes(cnftTestOwner), []any{cnftConstr(0, cnftBytes(cnftTestOwner), CNFTValueData(cnftTestValue(0, Asset{cnftTestNFT, "2"}, Asset{extra, "4"}))), cnftConstr(0, cnftBytes(cnftTestFee), CNFTValueData(cnftTestValue(2_000_000, Asset{extra, "3"})))}, cnftConstr(1), cnftBytes(CNFTActivityName), cnftBytes(CNFTActivityPolicy), cnftBytes("434e4654"), cnftBytes(cnftTestBoost), cnftBytes(cnftTestFee))
	u := cnftTestSource(t, "cnft-v3-direct", datum, cnftTestValue(100_000_000, Asset{cnftTestOther, "7"}), 0)
	p, e := PlanCNFTDirectSpend(u, "mainnet", cnftTestAddress(cnftTestBuyer), "accept", "", nil, nil, []Asset{{cnftTestOther, "2"}})
	if e != nil {
		t.Fatal(e)
	}
	cnftValueProgramProof(t, u, p)
	if cnftQuantity(p.ExternalFunding, cnftTestNFT).String() != "2" || cnftQuantity(p.ExternalFunding, extra).String() != "7" {
		t.Fatal("wallet requested funding changed", p.ExternalFunding)
	}
	for _, x := range p.SourceTransfers {
		if x.Key == cnftTestBuyer && cnftQuantity(x.Value, cnftTestOther).String() != "2" {
			t.Fatal("selected proceeds changed")
		}
		if x.Key == cnftTestOwner && cnftQuantity(x.Value, cnftTestOther).String() != "5" {
			t.Fatal("unselected source did not refund maker")
		}
	}
}
