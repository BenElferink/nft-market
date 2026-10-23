package cardano

import (
	"fmt"
	"math/big"
	"strings"
	"testing"
)

func TestCNFTActivityRedemptionBoundedSourcesAndManifests(t *testing.T) {
	for _, n := range []int{1, 2, 32} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			counter := cnftTestSource(t, "cnft-v3-exchanger", cnftConstr(1, cnftConstr(0, big.NewInt(10), cnftBytes(CNFTActivityPolicy), cnftBytes(CNFTActivityName))), cnftTestValue(5000000, Asset{Unit: CNFTCounterUnit, Quantity: "1"}, Asset{Unit: CNFTRewardUnit, Quantity: "1000"}, Asset{Unit: cnftTestOther, Quantity: "7"}), 0)
			escrows := []UTxO{}
			for i := 0; i < n; i++ {
				owner := cnftTestOwner
				if i%2 == 1 {
					owner = cnftTestRoyalty
				}
				escrows = append(escrows, cnftTestSource(t, "cnft-v3-exchanger", cnftConstr(0, cnftConstr(0, cnftBytes(owner))), cnftTestValue(2000000, Asset{Unit: CNFTActivityPolicy + CNFTActivityName, Quantity: "3"}, Asset{Unit: cnftTestOther, Quantity: "2"}, Asset{Unit: CNFTRewardUnit, Quantity: "4"}), uint32(i+1)))
			}
			state, e := CNFTExchangeCounterState(counter, escrows)
			if e != nil || state.BurnQuantity != fmt.Sprint(n*3) || state.NextCount != fmt.Sprint(10+n*3) {
				t.Fatal(state, e)
			}
			for _, u := range escrows {
				m, e := CNFTExchangeEscrowManifest(u, true, state.ActivityUnit)
				if e != nil || ValidateMarketOrderManifest(m) != nil || len(m.SourceAllocations) != 2 || m.SourceAllocations[1].Role != MarketOrderBurn || len(m.Offered) != 0 {
					t.Fatal(m, e)
				}
			}
			p, e := PlanCNFTExchange(counter, escrows, "mainnet", cnftTestAddress(cnftTestBuyer))
			if e != nil {
				t.Fatal(e)
			}
			if p.RequiresOwnerInput || p.RequiredSigner != cnftTestBuyer {
				t.Fatal("permissionless redemption acquired owner authority")
			}
			sources := append(append([]UTxO{}, escrows...), counter)
			failures := 0
			for _, e := range cnftTestAll(t, sources, p, nil) {
				if e != nil {
					if n != 32 || !strings.Contains(e.Error(), "out of budget") {
						t.Fatal("exact published program rejected bounded redemption", e)
					}
					failures++
				}
			}
			if n == 32 && failures == 0 {
				t.Fatal("expected measured pinned counter budget limit at 32 sources changed; review capacity")
			}
			if n == 32 {
				t.Log("32 sources have valid exact manifests; published counter program exceeds the 100,000,000-memory pure allowance and cannot fit the mainnet transaction limit")
			}
		})
	}
}

func TestCNFTActivityRedemptionCounterIntegerAndAggregateReward(t *testing.T) {
	count := new(big.Int).Lsh(big.NewInt(1), 80)
	counter := cnftTestSource(t, "cnft-v3-exchanger", cnftConstr(1, cnftConstr(0, count, cnftBytes(CNFTActivityPolicy), cnftBytes(CNFTActivityName))), cnftTestValue(5000000, Asset{Unit: CNFTCounterUnit, Quantity: "1"}, Asset{Unit: CNFTRewardUnit, Quantity: "100"}), 0)
	escrow := cnftTestSource(t, "cnft-v3-exchanger", cnftConstr(0, cnftConstr(0, cnftBytes(cnftTestOwner))), cnftTestValue(3000000, Asset{Unit: CNFTActivityPolicy + CNFTActivityName, Quantity: "3"}, Asset{Unit: CNFTRewardUnit, Quantity: "18446744073709551615"}), 1)
	state, e := CNFTExchangeCounterState(counter, []UTxO{escrow})
	if e != nil || state.Count != count.String() || state.NextCount != new(big.Int).Add(count, big.NewInt(3)).String() {
		t.Fatal(state, e)
	}
	p, e := PlanCNFTExchange(counter, []UTxO{escrow}, "mainnet", cnftTestAddress(cnftTestBuyer))
	if e != nil {
		t.Fatal(e)
	}
	if len(p.Outputs) != 3 {
		t.Fatal("aggregate owner reward did not split physical Word64 outputs", p.Outputs)
	}
	for _, e := range cnftTestAll(t, []UTxO{escrow, counter}, p, nil) {
		if e != nil {
			t.Fatal(e)
		}
	}
}
