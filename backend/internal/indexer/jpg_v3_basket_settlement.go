package indexer

import (
	"context"
	"encoding/json"
	"math/big"
	"strconv"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

// This is the V3 C0[offset] ABI, independently of JPG V2's C1 group rules.
// A single complete source plus retained ordinary funding gives unambiguous
// order attribution. Unknown funding/mint or another script input yields no sale.
func (e *Engine) jpgV3BasketHistoricalInputs(ctx context.Context, match provider.Match) ([]cardano.UTxO, bool, error) {
	return e.singleValueHistoricalInputs(ctx, match, "jpg-v3-ask")
}

// One authenticated script source, complete exact canonical funding and empty
// mint are required before fungible movements can establish economic delivery.
func (e *Engine) singleValueHistoricalInputs(ctx context.Context, match provider.Match, expectedProfile string) ([]cardano.UTxO, bool, error) {
	if !e.historyEnabled() || e.DB == nil || match.Spent == nil || !cardano.Hash.MatchString(match.Spent.TxHash) || match.Spent.Slot <= 0 {
		return nil, false, nil
	}
	releaseArchive, pinErr := e.PinHistoryDatums(ctx, match.Spent.TxHash, match.DatumHash)
	if pinErr != nil {
		return nil, false, pinErr
	}
	defer releaseArchive()
	tx, err := e.DB.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SET LOCAL statement_timeout='20s'"); err != nil {
		return nil, false, err
	}
	var slot int64
	var ordinal *int32
	var successful bool
	var inputJSON, redeemerJSON, mintJSON, signerJSON json.RawMessage
	err = tx.QueryRow(ctx, `SELECT slot,transaction_index,spends_inputs,spending_inputs,spending_redeemers,transaction_mint,required_extra_signatories FROM chain_history_transactions WHERE transaction_id=$1`, match.Spent.TxHash).Scan(&slot, &ordinal, &successful, &inputJSON, &redeemerJSON, &mintJSON, &signerJSON)
	if err == pgx.ErrNoRows {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	refs, valid := canonicalSpendingRefs(inputJSON, match.UTxO().Ref)
	var mint map[string]string
	var redeemers map[string]string
	var signers []string
	if !valid || !successful || ordinal == nil || slot != match.Spent.Slot || json.Unmarshal(mintJSON, &mint) != nil || mint == nil || len(mint) != 0 || len(redeemerJSON) > 4096 || json.Unmarshal(redeemerJSON, &redeemers) != nil || len(redeemers) != 1 || len(signerJSON) > 40000 || json.Unmarshal(signerJSON, &signers) != nil || signers == nil {
		return nil, false, nil
	}
	sourceIndex := -1
	inputIndexes := map[string]uint32{}
	for i, ref := range refs {
		inputIndexes[ref] = uint32(i)
		if ref == match.UTxO().Ref.String() {
			sourceIndex = i
		}
	}
	if sourceIndex < 0 || redeemers[strconv.Itoa(sourceIndex)] != match.Spent.Redeemer {
		return nil, false, nil
	}
	// The proposed builder always uses the full normal-fee branch. Do not
	// reinterpret an authorizer-signed discount branch as a normal-priced sale.
	seenSigners := map[string]bool{}
	for _, key := range signers {
		if !cardano.Policy.MatchString(key) || key != strings.ToLower(key) || seenSigners[key] {
			return nil, false, nil
		}
		seenSigners[key] = true
		if expectedProfile == "jpg-v3-ask" && (key == "15df89fe62968415bac4de9d8576da39c34db4717f46332572aca3eb" || key == "53391ebae9fa352a1108e2769df9baf0d3efcab0f49404bd6ac56bd4") {
			return nil, false, nil
		}
	}
	rows, err := tx.Query(ctx, `SELECT o.outref,o.body,o.created_slot,o.created_tx_index,o.spent_tx_index,d.cbor FROM chain_history_outputs o LEFT JOIN chain_history_datums d ON d.hash=o.body->>'datum_hash' WHERE o.outref=ANY($1::text[]) ORDER BY o.outref LIMIT 257`, refs)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	inputs := []cardano.UTxO{}
	found := false
	seenInputs := map[string]bool{}
	size := 0
	for rows.Next() {
		var ref string
		var row provider.Match
		var created int64
		var createdOrdinal, spentOrdinal *int32
		var datum *string
		if err = rows.Scan(&ref, &row, &created, &createdOrdinal, &spentOrdinal, &datum); err != nil {
			return nil, false, err
		}
		size += len(store.JSON(row))
		if size > 8000000 {
			return nil, false, provider.ErrMatchOverflow
		}
		index, knownRef := inputIndexes[ref]
		if !knownRef || seenInputs[ref] || ref != row.UTxO().Ref.String() || row.Created == nil || row.Created.Slot != created || createdOrdinal == nil || !historyPositionBefore(created, *createdOrdinal, slot, *ordinal) || spentOrdinal == nil || *spentOrdinal != *ordinal || row.Spent == nil || row.Spent.TxHash != match.Spent.TxHash || row.Spent.Slot != slot || row.Spent.Hash != match.Spent.Hash || row.Spent.InputIndex == nil || *row.Spent.InputIndex != index {
			return nil, false, nil
		}
		source := row.UTxO()
		if source.Datum == nil && datum != nil {
			source.Datum = *datum
		}
		seenInputs[ref] = true
		if int(index) == sourceIndex {
			if string(store.JSON(row)) != string(store.JSON(match)) {
				return nil, false, nil
			}
			if order, err := cardano.DecodeForeignOrder(source, e.Provider.Config.Public.Network); err != nil || order.Profile.ID != expectedProfile || order.RecoveryOnly {
				return nil, false, nil
			}
			found = true
		} else if _, err := cardano.Address(source.Address, e.Provider.Config.Public.Network, true); err != nil {
			return nil, false, nil
		}
		inputs = append(inputs, source)
	}
	if err = rows.Err(); err != nil {
		return nil, false, err
	}
	rows.Close()
	inputs, full, err := appendRetainedFunding(ctx, tx, refs, inputs, slot, *ordinal, e.Provider.Config.Public.Network)
	return inputs, found && full, err
}

func (e *Engine) jpgV3BasketHistoricalEvidence(ctx context.Context, match provider.Match, branch uint64, fields []any, produced []provider.Match) (SpendEvidence, error) {
	if proof, handled, err := e.composedValueHistoricalEvidence(ctx, match, produced); handled {
		return proof, err
	}
	inputs, complete, err := e.jpgV3BasketHistoricalInputs(ctx, match)
	if err != nil || !complete {
		return SpendEvidence{}, err
	}
	outputs, valid := externalOutputMap(match, produced)
	if !valid {
		return SpendEvidence{}, nil
	}
	for _, source := range inputs {
		if source.Ref == match.UTxO().Ref {
			return e.jpgV3BasketSaleEvidence(source, branch, fields, outputs, inputs), nil
		}
	}
	return SpendEvidence{}, nil
}

func (e *Engine) jpgV3BasketSaleEvidence(source cardano.UTxO, branch uint64, fields []any, outputs map[uint32]cardano.UTxO, inputs []cardano.UTxO) SpendEvidence {
	none := SpendEvidence{}
	if branch != 0 || len(fields) != 1 {
		return none
	}
	offset, ok := fields[0].(uint64)
	if !ok || offset > 255 {
		return none
	}
	order, err := cardano.ForeignJPGV3Basket(source, e.Provider.Config.Public.Network)
	if err != nil {
		return none
	}
	tag, err := cardano.JPGV3PaymentTag(source.Ref)
	if err != nil || !orderedExternalPayouts(outputs, uint32(offset), order.Payouts, tag) {
		return none
	}
	manifest := order.JPGV3Basket.Manifest
	excluded := map[string]bool{manifest.MakerAuthority: true}
	requiredRefund := source.Quantity("lovelace")
	for _, row := range manifest.Obligations {
		if row.Address == manifest.RefundAddress {
			requiredRefund.Add(requiredRefund, mustMarketQuantity(row.Exact.Lovelace))
		}
		if address, err := cardano.Address(row.Address, e.Provider.Config.Public.Network, true); err == nil {
			excluded[address.PaymentKeyHash().String()] = true
		}
	}
	refunded := new(big.Int)
	for _, output := range outputs {
		if output.Address == manifest.RefundAddress && output.Datum == nil && output.DatumHash == "" && (output.DatumType == "" || output.DatumType == "none") && output.ReferenceScript == nil {
			refunded.Add(refunded, output.Quantity("lovelace"))
		}
	}
	if refunded.Cmp(requiredRefund) < 0 {
		return none
	}
	if _, valid := marketOrderNetBuyer(source, inputs, outputs, manifest.Offered, nil, excluded); !valid {
		return none
	}
	for _, asset := range manifest.Offered {
		if e.isFeeReceiptPolicy(asset.Unit[:56]) {
			return none
		}
	}
	return SpendEvidence{Action: "buy", Unit: manifest.Offered[0].Unit, OrderID: manifest.OrderID, Members: append([]cardano.Asset{}, manifest.Offered...), PriceLovelace: order.Price.String()}
}
