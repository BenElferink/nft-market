package transactions

import (
	"errors"
	"math/big"
	"strconv"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/blinklabs-io/gouroboros/ledger/common"
)

func executionKey(tag string, index uint32) string {
	return tag + ":" + strconv.FormatUint(uint64(index), 10)
}
func executionTag(tag common.RedeemerTag) (string, error) {
	switch tag {
	case common.RedeemerTagSpend:
		return "spend", nil
	case common.RedeemerTagMint:
		return "mint", nil
	}
	return "", errors.New("unrelated script purpose")
}

// The provider may estimate with an unlimited execution budget. Both declared
// transaction totals and each actual evaluation must fit the reviewed ledger
// limits before any wallet or fee-authorizer signature is dispatched.
func checkExecutionLimits(tx *cardano.Transaction, p provider.Protocol) error {
	memory, steps := new(big.Int), new(big.Int)
	count := 0
	for _, redeemer := range tx.Ledger.Witnesses().Redeemers().Iter() {
		count++
		if redeemer.ExUnits.Memory <= 0 || redeemer.ExUnits.Steps <= 0 {
			return errors.New("script execution budget must be positive")
		}
		memory.Add(memory, big.NewInt(redeemer.ExUnits.Memory))
		steps.Add(steps, big.NewInt(redeemer.ExUnits.Steps))
	}
	if count == 0 {
		return nil
	}
	maxMemory, err := positive(p.MaxTxExMem)
	if err != nil {
		return errors.New("current protocol memory limit is unavailable")
	}
	maxSteps, err := positive(p.MaxTxExSteps)
	if err != nil {
		return errors.New("current protocol execution limit is unavailable")
	}
	if memory.Cmp(maxMemory) > 0 || steps.Cmp(maxSteps) > 0 {
		return errors.New("transaction script execution exceeds the protocol limit; split the batch")
	}
	return nil
}
func checkEvaluatedBudgets(tx *cardano.Transaction, results []provider.Evaluation) error {
	declared := map[string]common.ExUnits{}
	for key, value := range tx.Ledger.Witnesses().Redeemers().Iter() {
		tag, err := executionTag(key.Tag)
		if err != nil {
			return err
		}
		declared[executionKey(tag, key.Index)] = value.ExUnits
	}
	if len(results) != len(declared) {
		return errors.New("script evaluation did not cover every declared redeemer")
	}
	seen := map[string]bool{}
	for _, result := range results {
		if result.Index < 0 || uint64(result.Index) > uint64(^uint32(0)) {
			return errors.New("invalid script evaluation index")
		}
		key := executionKey(result.Tag, uint32(result.Index))
		budget, ok := declared[key]
		if !ok || seen[key] {
			return errors.New("unexpected or duplicate script evaluation result")
		}
		seen[key] = true
		memory, err := amount(result.Memory)
		if err != nil {
			return err
		}
		steps, err := amount(result.CPU)
		if err != nil {
			return err
		}
		if memory.Sign() <= 0 || steps.Sign() <= 0 || memory.Cmp(big.NewInt(budget.Memory)) > 0 || steps.Cmp(big.NewInt(budget.Steps)) > 0 {
			return errors.New("declared script execution budget is below its actual evaluation")
		}
	}
	return nil
}
