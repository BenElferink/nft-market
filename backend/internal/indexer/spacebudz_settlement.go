package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"strconv"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/jackc/pgx/v5"
)

// spaceBudzSaleEvidence proves a SpaceBudz.io Buy (Offer source, redeemer 0)
// or Sell (Bid source, redeemer 1). It mirrors the validator: the sole body
// signer is the buyer (Buy) or seller (Sell); the SpaceBud reaches the buyer's
// payment key; the seller's key and the fee keys receive correctSplit. The
// launch instance checked each input on its own, so one payment could satisfy
// two buys: a sale is proven only as the transaction's sole Buy/Sell spend.
// Anything unproven stays an unpriced unlist or bid cancellation.
func (e *Engine) spaceBudzSaleEvidence(ctx context.Context, m provider.Match, u cardano.UTxO, branch uint64, fields int, produced []provider.Match) (SpendEvidence, error) {
	none := SpendEvidence{}
	network := e.Provider.Config.Public.Network
	if fields != 0 || (branch != cardano.SpaceBudzBuy && branch != cardano.SpaceBudzSell) {
		return none, nil
	}
	if _, ok := cardano.SpaceBudzProfileForAddress(m.Address, network); !ok {
		return none, nil
	}
	raw, err := cardano.AuthenticatedDatum(u)
	if err != nil {
		return none, nil
	}
	d, err := cardano.ParseSpaceBudzDatum(raw)
	if err != nil || branch == cardano.SpaceBudzBuy && d.Kind != "offer" || branch == cardano.SpaceBudzSell && d.Kind != "bid" {
		return none, nil
	}
	actor, err := e.legacyFillActor(ctx, m)
	if err != nil || actor == "" {
		return none, err
	}
	sole, err := e.spaceBudzSoleSaleSpend(ctx, m)
	if err != nil || !sole {
		return none, err
	}
	outputs, valid := externalOutputMap(m, produced)
	if !valid {
		return none, nil
	}
	unit := cardano.SpaceBudzUnit(d.BudID)
	price := new(big.Int).Set(d.Requested)
	buyer, seller := actor, d.Owner
	action := "buy"
	if branch == cardano.SpaceBudzSell {
		locked, ok := new(big.Int).SetString(u.Lovelace, 10)
		if !ok || locked.Sign() <= 0 {
			return none, nil
		}
		price, buyer, seller, action = locked, d.Owner, actor, "accept"
	}
	if buyer == seller {
		return none, nil
	}
	key := func(hash string) string {
		address, err := cardano.FromKeys(hash, "", network)
		if err != nil {
			return ""
		}
		return address
	}
	buyerKey, sellerKey := key(buyer), key(seller)
	paid := map[string]*big.Int{}
	delivered := false
	for _, out := range outputs {
		owner := cardano.Enterprise(out.Address)
		if owner == "" {
			continue
		}
		coins, ok := new(big.Int).SetString(out.Lovelace, 10)
		if !ok {
			return none, nil
		}
		if paid[owner] == nil {
			paid[owner] = new(big.Int)
		}
		paid[owner].Add(paid[owner], coins)
		if owner == buyerKey && out.Quantity(unit).Sign() > 0 {
			delivered = true
		}
	}
	sellerShare, owner1Share, owner2Share := cardano.SpaceBudzSplit(price)
	received := func(address string, minimum *big.Int) bool {
		got := paid[address]
		return minimum.Sign() == 0 || got != nil && got.Cmp(minimum) >= 0
	}
	if !delivered || buyerKey == "" || sellerKey == "" || !received(sellerKey, sellerShare) || !received(key(cardano.SpaceBudzOwner1Key), owner1Share) || !received(key(cardano.SpaceBudzOwner2Key), owner2Share) {
		return none, nil
	}
	return SpendEvidence{Action: action, Unit: unit, PriceLovelace: price.String()}, nil
}

// spaceBudzSoleSaleSpend reports whether m is the transaction's only Buy/Sell
// SpaceBudz spend and every other redeemed input is a retained SpaceBudz Cancel
// (the dapp's cancel-bid-and-buy and cancel-offer-and-sell forms). A BidHigher
// beside a sale could reuse the seller's output as the outbid refund, and an
// unretained script input (another venue, or a SpaceBudz base address) cannot
// be accounted, so either leaves the sale unproven. The complete spending
// redeemer map retained with the successful transaction names every script input.
func (e *Engine) spaceBudzSoleSaleSpend(ctx context.Context, m provider.Match) (bool, error) {
	if !e.historyEnabled() || e.DB == nil || m.Spent == nil {
		return false, nil
	}
	tx, err := e.DB.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SET LOCAL statement_timeout='20s'"); err != nil {
		return false, err
	}
	var inputsJSON, redeemersJSON []byte
	err = tx.QueryRow(ctx, `SELECT spending_inputs,spending_redeemers FROM chain_history_transactions WHERE transaction_id=$1 AND slot=$2 AND spends_inputs`, m.Spent.TxHash, m.Spent.Slot).Scan(&inputsJSON, &redeemersJSON)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var inputs []cardano.Ref
	var redeemers map[string]string
	if len(inputsJSON) == 0 || len(redeemersJSON) == 0 || json.Unmarshal(inputsJSON, &inputs) != nil || json.Unmarshal(redeemersJSON, &redeemers) != nil || len(redeemers) == 0 || len(redeemers) > 16 {
		return false, nil
	}
	rows, err := tx.Query(ctx, `SELECT body FROM chain_history_outputs WHERE spend_tx=$1 AND address=ANY($2::text[]) ORDER BY outref LIMIT 17`, m.Spent.TxHash, []string{cardano.SpaceBudzLaunchAddress, cardano.SpaceBudzV1Address})
	if err != nil {
		return false, err
	}
	retained := map[cardano.Ref]provider.Match{}
	for rows.Next() {
		var input provider.Match
		if err = rows.Scan(&input); err != nil {
			rows.Close()
			return false, err
		}
		retained[input.UTxO().Ref] = input
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return false, err
	}
	self := false
	for key, redeemer := range redeemers {
		index, err := strconv.Atoi(key)
		if err != nil || strconv.Itoa(index) != key || index < 0 || index >= len(inputs) {
			return false, nil
		}
		input, ok := retained[inputs[index]]
		if !ok || input.Spent == nil || input.Spent.TxHash != m.Spent.TxHash || input.Spent.Redeemer != redeemer {
			return false, nil
		}
		data, err := cardano.Datum(redeemer)
		if err != nil {
			return false, nil
		}
		branch, fields, ok := cardano.Constr(data)
		if !ok || len(fields) != 0 {
			return false, nil
		}
		if inputs[index] == m.UTxO().Ref {
			self = branch == cardano.SpaceBudzBuy || branch == cardano.SpaceBudzSell
		} else if branch != cardano.SpaceBudzCancel {
			return false, nil
		}
	}
	return self, nil
}
