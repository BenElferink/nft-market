package transactions

import (
	"encoding/hex"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
)

func executionFixture(t *testing.T, memory, steps uint64, second bool) *cardano.Transaction {
	t.Helper()
	f := newFixture(t)
	redeemers := map[[2]uint64]any{{0, 0}: []any{constr(0), []any{memory, steps}}}
	if second {
		redeemers[[2]uint64{1, 0}] = []any{constr(0), []any{memory, steps}}
	}
	wire := hex.EncodeToString(enc(t, []any{f.body, map[uint64]any{5: redeemers}, true, nil}))
	tx, err := cardano.ParseTransaction(wire)
	if err != nil {
		t.Fatal(err)
	}
	return tx
}
func TestExecutionBudgetTotalsEnforceCurrentProtocolLimits(t *testing.T) {
	p := provider.Protocol{MaxTxExMem: "14000000", MaxTxExSteps: "10000000000"}
	for _, scenario := range []struct {
		name          string
		memory, steps uint64
		second, valid bool
	}{{"single-valid", 1_000_000, 100_000_000, false, true}, {"aggregate-valid", 7_000_000, 5_000_000_000, true, true}, {"aggregate-memory", 7_000_001, 1_000_000, true, false}, {"aggregate-cpu", 1_000_000, 5_000_000_001, true, false}, {"zero-budget", 0, 1_000_000, false, false}} {
		t.Run(scenario.name, func(t *testing.T) {
			err := checkExecutionLimits(executionFixture(t, scenario.memory, scenario.steps, scenario.second), p)
			if (err == nil) != scenario.valid {
				t.Fatal(err)
			}
		})
	}
	if err := checkExecutionLimits(executionFixture(t, 1, 1, false), provider.Protocol{}); err == nil {
		t.Fatal("accepted unavailable protocol execution limits")
	}
}
func TestProviderEvaluationMustCoverEachRedeemerWithinDeclaredBudget(t *testing.T) {
	tx := executionFixture(t, 1_000_000, 10_000_000, true)
	good := []provider.Evaluation{{Tag: "spend", Index: 0, Memory: "999999", CPU: "10000000"}, {Tag: "mint", Index: 0, Memory: "1000000", CPU: "9999999"}}
	for _, scenario := range []string{"valid", "missing", "duplicate", "unexpected", "over-memory", "over-cpu", "zero", "negative", "bad-index"} {
		t.Run(scenario, func(t *testing.T) {
			results := append([]provider.Evaluation(nil), good...)
			switch scenario {
			case "missing":
				results = results[:1]
			case "duplicate":
				results[1] = results[0]
			case "unexpected":
				results[1].Tag = "withdrawal"
			case "over-memory":
				results[0].Memory = "1000001"
			case "over-cpu":
				results[1].CPU = "10000001"
			case "zero":
				results[0].Memory = "0"
			case "negative":
				results[0].CPU = "-1"
			case "bad-index":
				results[0].Index = -1
			}
			err := checkEvaluatedBudgets(tx, results)
			if (err == nil) != (scenario == "valid") {
				t.Fatal(scenario, err)
			}
		})
	}
}
