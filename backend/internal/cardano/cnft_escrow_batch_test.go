package cardano

import (
	"github.com/blinklabs-io/gouroboros/ledger/common/script"
	"math/big"
	"strings"
	"testing"
)

func TestCNFTEscrowBatchExactProgramsAndCompleteRefunds(t *testing.T) {
	for _, n := range []int{2, 3, 16} {
		sources := []UTxO{}
		for i := 0; i < n; i++ {
			sources = append(sources, cnftTestSource(t, "cnft-v3-escrow", cnftTestEscrow(cnftTestOwner, CNFTBidPolicy, CNFTHashes["cnft-v3-direct"]), cnftTestValue(100000000, Asset{Unit: CNFTBidPolicy + CNFTEscrowHash, Quantity: "1"}, Asset{Unit: cnftTestOther, Quantity: "18446744073709551615"}), uint32(i)))
		}
		batch, e := PlanCNFTEscrowBatch(sources, "mainnet", cnftTestAddress(cnftTestOwner))
		if e != nil {
			t.Fatal(e)
		}
		if len(batch.Plan.Mint) != 1 || batch.Plan.Mint[0].Quantity.Cmp(big.NewInt(-int64(n))) != 0 || len(batch.Manifests) != n || len(batch.Plan.Outputs) != n {
			t.Fatal("batch lost original refunds/burn", batch)
		}
		cnftTestWantAll(t, cnftTestAll(t, sources, batch.Plan, nil), true)
		cnftTestWantAll(t, cnftTestAll(t, sources, batch.Plan, func(info *script.TxInfoV1) { info.Signatories = nil }), false)
		if _, e = PlanCNFTEscrowBatch(append(sources, sources[0]), "mainnet", cnftTestAddress(cnftTestOwner)); e == nil {
			t.Fatal("duplicate escrow source admitted")
		}
		for _, m := range batch.Manifests {
			if e := ValidateMarketOrderManifest(m); e != nil || len(m.Offered) != 0 || len(m.SourceAllocations) != 2 {
				t.Fatal("source partition changed", m, e)
			}
		}
	}
}
func TestCNFTEscrowBatchRejectsUnrelatedOwnerAndBurn(t *testing.T) {
	a := cnftTestSource(t, "cnft-v3-escrow", cnftTestEscrow(cnftTestOwner, CNFTBidPolicy, CNFTHashes["cnft-v3-direct"]), cnftTestValue(100000000, Asset{Unit: CNFTBidPolicy + CNFTEscrowHash, Quantity: "1"}), 0)
	b := cnftTestSource(t, "cnft-v3-escrow", cnftTestEscrow(cnftTestBuyer, CNFTBidPolicy, CNFTHashes["cnft-v3-direct"]), cnftTestValue(100000000, Asset{Unit: CNFTBidPolicy + CNFTEscrowHash, Quantity: "1"}), 1)
	if _, e := PlanCNFTEscrowBatch([]UTxO{a, b}, "mainnet", cnftTestAddress(cnftTestOwner)); e == nil {
		t.Fatal("another owner's source admitted")
	}
	b = cnftTestSource(t, "cnft-v3-escrow", cnftTestEscrow(cnftTestOwner, CNFTBidPolicy, CNFTHashes["cnft-v3-direct"]), cnftTestValue(100000000, Asset{Unit: CNFTBidPolicy + strings.Repeat("33", 28), Quantity: "1"}), 1)
	if _, e := PlanCNFTEscrowBatch([]UTxO{a, b}, "mainnet", cnftTestAddress(cnftTestOwner)); e == nil {
		t.Fatal("unbound witness name admitted")
	}
}
