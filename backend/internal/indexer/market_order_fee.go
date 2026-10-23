package indexer

import (
	"context"
	"math/big"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/jackc/pgx/v5"
)

// Ogmios Transaction.fee is ValueAdaOnly. Missing evidence stays unknown; the
// input/output difference can contain deposits or withdrawals and is not a fee.
func historyLedgerFee(value any) (string, bool) {
	row := mapOf(value)
	ada := mapOf(row["ada"])
	if len(row) != 1 || len(ada) != 1 {
		return "", false
	}
	if _, floating := ada["lovelace"].(float64); floating {
		return "", false
	}
	raw := JoinText(ada["lovelace"])
	if len(raw) > 20 {
		return "", false
	}
	q := mustMarketQuantity(raw)
	return raw, q != nil && q.Sign() >= 0 && q.IsUint64()
}

func (e *Engine) marketHistoricalFee(ctx context.Context, match provider.Match) (*big.Int, error) {
	if e.DB == nil || match.Spent == nil {
		return nil, nil
	}
	var raw *string
	err := e.DB.Pool.QueryRow(ctx, `SELECT transaction_fee FROM chain_history_transactions WHERE transaction_id=$1 AND slot=$2 AND spends_inputs`, match.Spent.TxHash, match.Spent.Slot).Scan(&raw)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil || raw == nil {
		return nil, err
	}
	fee := mustMarketQuantity(*raw)
	if fee == nil || fee.Sign() < 0 || !fee.IsUint64() {
		return nil, nil
	}
	return fee, nil
}

// Only the actual canonical fee may offset a taker's net ADA acquisition. No
// output padding/overpayment is credited. Requiring ordinary Value conservation
// also excludes unknown net reward, deposit, donation or certificate effects.
func marketOrderNetADA(source cardano.UTxO, inputs []cardano.UTxO, outputs map[uint32]cardano.UTxO, key string, fee, required *big.Int) bool {
	if !cardano.Policy.MatchString(key) || len(inputs) == 0 || len(inputs) > 256 || len(outputs) == 0 || len(outputs) > 256 || fee == nil || required == nil || fee.Sign() < 0 || !fee.IsUint64() || required.Sign() <= 0 {
		return false
	}
	total, acquired := new(big.Int), new(big.Int)
	seen := map[cardano.Ref]bool{}
	foundSource := false
	for _, in := range inputs {
		if seen[in.Ref] || !fliprNativeValidOutputValue(in) {
			return false
		}
		seen[in.Ref] = true
		coins := in.Quantity("lovelace")
		total.Add(total, coins)
		if in.Ref == source.Ref {
			foundSource = true
			continue
		}
		if a, err := cardano.Address(in.Address, "mainnet", true); err == nil && a.PaymentKeyHash().String() == key {
			acquired.Sub(acquired, coins)
		}
	}
	for _, out := range outputs {
		if !fliprNativeValidOutputValue(out) {
			return false
		}
		coins := out.Quantity("lovelace")
		total.Sub(total, coins)
		if !ordinaryValueOutput(out) {
			continue
		}
		if a, err := cardano.Address(out.Address, "mainnet", true); err == nil && a.PaymentKeyHash().String() == key {
			acquired.Add(acquired, coins)
		}
	}
	return foundSource && total.Cmp(fee) == 0 && acquired.Add(acquired, fee).Cmp(required) >= 0
}
