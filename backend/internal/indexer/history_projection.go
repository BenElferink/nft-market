package indexer

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
)

// The source adapter owns transport, original bytes and chain identity. Decode
// creates the ordered facts consumed by catalogue and market reducers. It has no
// database or provider handle and cannot advance a durable checkpoint.
type decodedHistoryBlock struct {
	block        Block
	transactions []historyTransaction
	references   []string
	successful   []string
	failed       []string
}

func decodeHistoryBlock(ctx context.Context, block Block, network string) (decodedHistoryBlock, error) {
	plan := decodedHistoryBlock{block: block, transactions: make([]historyTransaction, 0, len(block.Transactions)), successful: []string{}, failed: []string{}}
	// Transactions are represented by decoded facts from here onward. Original
	// evidence remains a separate provenance-bearing payload, never re-encoded.
	plan.block.Transactions = nil
	seenRefs, seenTransactions := map[string]bool{}, map[string]bool{}
	for _, raw := range block.Transactions {
		if err := ctx.Err(); err != nil {
			return decodedHistoryBlock{}, err
		}
		transaction, err := decodeHistoryTransaction(raw, block, network)
		if err != nil {
			// Native blocks are decoded (and wrapped) in DecodeOriginalBlock first, so
			// this wrap only names Ogmios-path transactions. The id may be absent.
			id := store.String(raw, "id")
			if !cardano.Hash.MatchString(id) {
				id = "<unknown>"
			}
			return decodedHistoryBlock{}, fmt.Errorf("invalid history transaction %s in block %d/%s: %w", id, block.Slot, block.Hash, err)
		}
		if seenTransactions[transaction.ID] {
			return decodedHistoryBlock{}, errors.New("duplicate transaction in history block")
		}
		seenTransactions[transaction.ID] = true
		plan.transactions = append(plan.transactions, transaction)
		if transaction.Successful {
			plan.successful = append(plan.successful, transaction.ID)
		} else {
			plan.failed = append(plan.failed, transaction.ID)
		}
		for _, references := range [][]cardano.Ref{transaction.Inputs, transaction.References} {
			for _, ref := range references {
				key := ref.String()
				if !seenRefs[key] {
					seenRefs[key] = true
					plan.references = append(plan.references, key)
				}
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return decodedHistoryBlock{}, err
	}
	sort.Strings(plan.references)
	return plan, nil
}
