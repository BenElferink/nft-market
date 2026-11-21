package indexer

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

// SQL fixtures invoke the same decode/reduce boundary as the production pull.
func (e *Engine) persistHistoryBlock(ctx context.Context, tx pgx.Tx, block Block) error {
	return e.persistHistoryBlockDeferred(ctx, tx, block, nil)
}
func (e *Engine) persistHistoryBlockDeferred(ctx context.Context, tx pgx.Tx, block Block, policies map[string]*policyMediaState) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	plan, err := decodeHistoryBlock(ctx, block, e.Provider.Config.Public.Network)
	if err != nil {
		return err
	}
	return e.reduceHistoryBlock(ctx, tx, plan, policies)
}

func TestHistoryDecodeRejectsMalformedBatchBeforeReduction(t *testing.T) {
	first := historyRawTx(strings.Repeat("a", 64), []any{}, []any{}, nil)
	bad := historyRawTx(strings.Repeat("b", 64), []any{}, []any{}, nil)
	bad["outputs"] = "invalid"
	if _, err := decodeHistoryBlock(context.Background(), Block{Transactions: []store.Document{first, bad}}, "mainnet"); err == nil {
		t.Fatal("malformed trailing transaction admitted")
	}
	if _, err := decodeHistoryBlock(context.Background(), Block{Transactions: []store.Document{first, first}}, "mainnet"); err == nil {
		t.Fatal("duplicate transaction admitted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := decodeHistoryBlock(ctx, Block{}, "mainnet"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestHistoryDecodePreservesCreateThenSpendEvents(t *testing.T) {
	id := strings.Repeat("a", 64)
	create := historyRawTx(id, []any{}, []any{historyRawOutput(historyAddress(t, "1"), "2000000", "", "", "")}, nil)
	spend := historyRawTx(strings.Repeat("b", 64), []any{historyBatchInput(id)}, []any{}, nil)
	plan, err := decodeHistoryBlock(context.Background(), Block{Transactions: []store.Document{create, spend}}, "mainnet")
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.transactions) != 2 || len(plan.transactions[0].Outputs) != 1 || len(plan.transactions[1].Inputs) != 1 || plan.transactions[1].Inputs[0].TxHash != id {
		t.Fatal("end-of-block holdings erased ordered market events")
	}
	if plan.block.Transactions != nil || len(plan.successful) != 2 || len(plan.failed) != 0 {
		t.Fatal("invalid resolved event batch")
	}
}
