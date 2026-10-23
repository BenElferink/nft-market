package cardano

import (
	"math/big"
	"strings"
	"testing"

	"github.com/blinklabs-io/gouroboros/ledger/common/script"
)

func TestCNFTValueManifestBindsRawChoiceAndEverySourceRefund(t *testing.T) {
	for _, profile := range []string{"cnft-v1", "cnft-v2", "cnft-v3-direct"} {
		t.Run(profile, func(t *testing.T) {
			u := cnftTestSource(t, profile, cnftTestDirect(nil, nil, CNFTActivityPolicy), cnftTestValue(3000000, Asset{cnftTestNFT, "2"}, Asset{cnftTestOther, "7"}), 0)
			if profile != "cnft-v3-direct" {
				d := cnftConstr(0, cnftBytes(cnftTestOwner), big.NewInt(100000000), cnftConstr(1))
				if profile == "cnft-v2" {
					d = cnftConstr(0, cnftBytes(cnftTestOwner), cnftBytes(cnftTestFee), cnftConstr(0, big.NewInt(100000000), big.NewInt(0)), cnftConstr(1))
				}
				u = cnftTestSource(t, profile, d, cnftTestValue(3000000, Asset{cnftTestNFT, "2"}, Asset{cnftTestOther, "7"}), 0)
			}
			o, e := DecodeCNFTOrder(u, profile, "mainnet")
			if e != nil {
				t.Fatal(e)
			}
			selected := []Asset{{cnftTestNFT, "1"}, {cnftTestOther, "2"}}
			var p *CNFTPlan
			if profile == "cnft-v3-direct" {
				p, e = PlanCNFTDirectSpend(u, "mainnet", cnftTestAddress(cnftTestBuyer), "buy", cnftTestNFT, nil, nil, selected)
			} else {
				p, e = PlanCNFTLegacySpend(u, profile, "mainnet", cnftTestAddress(cnftTestBuyer), "buy", cnftTestNFT, selected)
			}
			if e != nil {
				t.Fatal(e)
			}
			m, e := CNFTValueManifest(u, o, p, cnftTestAddress(cnftTestBuyer))
			if e != nil || len(m.Offered) != 2 || len(m.SourceAllocations) < 2 {
				t.Fatal(m, e)
			}
			for _, a := range m.Offered {
				if a.Unit == cnftTestOther && a.Quantity != "2" {
					t.Fatal("unselected source leaked to buyer", m)
				}
			}
			if e = ValidateMarketOrderManifest(m); e != nil {
				t.Fatal(e)
			}
		})
	}
}
func TestCNFTAggregateRequestedValueSplitsPhysicalOutputsAndPublishedProgram(t *testing.T) {
	max := new(big.Int).SetUint64(^uint64(0))
	wanted := strings.Repeat("77", 28) + "41"
	d := cnftTestDirect(nil, nil, CNFTActivityPolicy)
	_, f, _ := Constr(d)
	f[1] = []any{cnftConstr(0, cnftBytes(cnftTestOwner), CNFTValueData(cnftTestValue(0, Asset{wanted, max.String()}))), cnftConstr(0, cnftBytes(cnftTestOwner), CNFTValueData(cnftTestValue(0, Asset{wanted, max.String()})))}
	u := cnftTestSource(t, "cnft-v3-direct", d, cnftTestValue(3000000, Asset{cnftTestNFT, "1"}), 0)
	p, e := PlanCNFTDirectSpend(u, "mainnet", cnftTestAddress(cnftTestBuyer), "buy", cnftTestNFT, nil, nil, []Asset{{cnftTestNFT, "1"}})
	if e != nil {
		t.Fatal(e)
	}
	if p.ExternalFunding[wanted].Cmp(new(big.Int).Mul(max, big.NewInt(2))) != 0 {
		t.Fatal("aggregate funding truncated", p.ExternalFunding)
	}
	count := 0
	for _, out := range p.Outputs {
		if q := out.Value[wanted]; q != nil && q.Sign() > 0 {
			count++
			if !q.IsUint64() {
				t.Fatal("physical output exceeded Word64")
			}
		}
	}
	if count != 2 {
		t.Fatal("recipient was not split", p.Outputs)
	}
	bounded := *p
	bounded.ExternalFunding = cnftClone(p.ExternalFunding)
	bounded.ExternalFunding[wanted] = new(big.Int).Set(max)
	info := cnftTestInfo(t, []UTxO{u}, &bounded)
	info.Inputs = info.Inputs[:1]
	for i := range 2 {
		wallet := UTxO{Ref: Ref{TxHash: strings.Repeat("bb", 32), Index: uint32(i)}, Address: cnftTestAddress(cnftTestBuyer), Lovelace: "10000000", Assets: []Asset{{wanted, max.String()}}}
		info.Inputs = append(info.Inputs, script.ResolvedInput(legacyPurchaseLedgerInput(t, wallet)))
	}
	if _, e = cnftTestEvaluate(t, CNFTHashes["cnft-v3-direct"], cnftTestRawDatum(t, u), cnftTestDecode(t, p.Redeemer), info, legacyPurchaseLedgerInput(t, u), nil, nil); e != nil {
		t.Fatal("exact published DirectSale rejected bounded physical split", e)
	}
}

func TestCNFTValueManifestExcludesActiveReceiptsButRetainsOriginalSource(t *testing.T) {
	key := strings.Repeat("79", 28)
	policy, e := LegacyFeeReceiptPolicy(key)
	if e != nil {
		t.Fatal(e)
	}
	receipt := policy + strings.Repeat("ef", 32)
	u := cnftTestSource(t, "cnft-v3-direct", cnftTestDirect(nil, nil, CNFTActivityPolicy), cnftTestValue(3000000, Asset{cnftTestNFT, "1"}, Asset{receipt, "1"}), 0)
	o, e := DecodeCNFTOrder(u, "cnft-v3-direct", "mainnet")
	if e != nil {
		t.Fatal(e)
	}
	if e = QualifyCNFTValueOrder(u, o, key); e != nil {
		t.Fatal(e)
	}
	if len(o.Manifest.Offered) != 1 || o.Manifest.Offered[0].Unit != cnftTestNFT || len(o.Manifest.Source.Value.Assets) != 2 || o.Policy+o.Name != cnftTestNFT {
		t.Fatal("active receipt became a market target or disappeared", o.Manifest)
	}
}
func TestCNFTValueInvalidTradeConsiderationStillPermitsCompleteOwnerRecovery(t *testing.T) {
	u := cnftTestSource(t, "cnft-v1", cnftConstr(0, cnftBytes(cnftTestOwner), big.NewInt(10), cnftConstr(1)), cnftTestValue(3000000, Asset{cnftTestNFT, "1"}), 0)
	o, e := DecodeCNFTOrder(u, "cnft-v1", "mainnet")
	if e != nil {
		t.Fatal(e)
	}
	if e = QualifyCNFTValueOrder(u, o); e != nil || !o.RecoveryOnly {
		t.Fatal(o, e)
	}
	p, e := PlanCNFTLegacySpend(u, "cnft-v1", "mainnet", cnftTestAddress(cnftTestOwner), "cancel", "")
	if e != nil {
		t.Fatal(e)
	}
	m, e := CNFTValueManifest(u, o, p, cnftTestAddress(cnftTestOwner))
	if e != nil || len(m.Offered) != 0 || len(m.SourceAllocations) != 1 {
		t.Fatal("economic classification blocked source-only owner recovery", m, e)
	}
}
