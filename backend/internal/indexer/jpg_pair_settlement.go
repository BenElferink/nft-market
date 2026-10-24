package indexer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"strconv"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

// A scoped replay retains bound Token Riot Value offers and ADA-only bids
// until their target datum can be authenticated. The decoder and exact target
// policy check still decide whether an order is stored.
func foreignOfferWindowCandidate(m provider.Match, venue, network string) bool {
	p, err := cardano.MarketProfileForAddress(m.Address, network)
	if err != nil || p.Venue != venue || !p.Allows("acceptOffer") && p.ID != "cnft-v3-escrow" {
		return false
	}
	if p.ID == "cnft-v3-escrow" {
		// The authenticated wanted Value is in the bound bid datum, while its
		// original source holds ADA, the witness and incidental refunds.
		return venue == "cnftio" && network == "mainnet"
	}
	if p.ID == "tokenriot-market" {
		return true
	}
	return len(m.Value.Assets) == 0 && (p.Role == "offer" || p.Role == "swap")
}

// The first same-script input controls JPG V2's whole C1 group. Pair accounting
// therefore uses retained canonical inputs and body signers, never a guessed
// seller from a large wallet-change output. The address/slot index bounds this
// lookup; a third Swap input is outside the reviewed two-order form.
func (e *Engine) jpgV2HistoricalInputs(ctx context.Context, m provider.Match, requireFunding ...bool) (string, []cardano.UTxO, bool, bool, error) {
	if !e.historyEnabled() || e.DB == nil || m.Spent == nil || !cardano.Hash.MatchString(m.Spent.TxHash) || m.Spent.Slot <= 0 {
		return "", nil, false, false, nil
	}
	addresses := []string{}
	for _, venue := range e.Watch() {
		p, err := cardano.MarketProfileForAddress(venue.Address, e.Provider.Config.Public.Network)
		if err == nil && p.ID == "jpg-v2-swap" {
			addresses = append(addresses, venue.Address)
		}
	}
	if len(addresses) == 0 {
		return "", nil, false, false, nil
	}
	releaseArchive, pinErr := e.PinHistoryDatums(ctx, m.Spent.TxHash, m.DatumHash)
	if pinErr != nil {
		return "", nil, false, false, pinErr
	}
	defer releaseArchive()
	tx, err := e.DB.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return "", nil, false, false, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SET LOCAL statement_timeout='20s'"); err != nil {
		return "", nil, false, false, err
	}
	var slot int64
	var ordinal *int32
	var successful bool
	var actorJSON, inputJSON, redeemerJSON, mintJSON json.RawMessage
	metaErr := tx.QueryRow(ctx, `SELECT slot,transaction_index,spends_inputs,required_extra_signatories,spending_inputs,spending_redeemers,transaction_mint FROM chain_history_transactions WHERE transaction_id=$1`, m.Spent.TxHash).Scan(&slot, &ordinal, &successful, &actorJSON, &inputJSON, &redeemerJSON, &mintJSON)
	if metaErr != nil && !errors.Is(metaErr, pgx.ErrNoRows) {
		return "", nil, false, false, metaErr
	}
	refs, canonicalRefs := canonicalSpendingRefs(inputJSON, m.UTxO().Ref)
	inputIndexes := map[string]uint32{}
	for index, ref := range refs {
		inputIndexes[ref] = uint32(index)
	}
	scriptRefs, canonicalRedeemers := canonicalJPGV2SpendingScripts(redeemerJSON, refs, m.UTxO().Ref)
	query := `SELECT o.outref,o.body,o.created_slot,o.created_tx_index,o.spent_tx_index,d.cbor
 FROM chain_history_outputs o LEFT JOIN chain_history_datums d ON d.hash=o.body->>'datum_hash'
 WHERE o.address=ANY($1::text[]) AND o.spent_slot=$2 AND o.spend_tx=$3 ORDER BY o.outref LIMIT 3`
	args := []any{addresses, m.Spent.Slot, m.Spent.TxHash}
	if canonicalRefs {
		// Only exact retained outrefs from this successful canonical body.
		// No creator scans or live resolution may substitute missing sources.
		query = `SELECT o.outref,o.body,o.created_slot,o.created_tx_index,o.spent_tx_index,d.cbor
 FROM chain_history_outputs o LEFT JOIN chain_history_datums d ON d.hash=o.body->>'datum_hash'
 WHERE o.outref=ANY($1::text[]) ORDER BY o.outref LIMIT 257`
		args = []any{refs}
	}
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return "", nil, false, false, err
	}
	defer rows.Close()
	inputs := []cardano.UTxO{}
	valid, found, size := canonicalRefs && canonicalRedeemers && metaErr == nil && successful && ordinal != nil && slot == m.Spent.Slot, false, 0
	resolvedScripts := map[string]bool{}
	for rows.Next() {
		var ref string
		var row provider.Match
		var created int64
		var createdOrdinal, spentOrdinal *int32
		var datum *string
		if err = rows.Scan(&ref, &row, &created, &createdOrdinal, &spentOrdinal, &datum); err != nil {
			return "", nil, false, false, err
		}
		size += len(store.JSON(row))
		if size > 8000000 {
			return "", inputs, false, false, provider.ErrMatchOverflow
		}
		if row.UTxO().Ref.String() == m.UTxO().Ref.String() {
			found = true
			valid = valid && string(store.JSON(row)) == string(store.JSON(m))
		}
		valid = valid && ref == row.UTxO().Ref.String() && row.Created != nil && row.Created.Slot == created && createdOrdinal != nil && ordinal != nil && historyPositionBefore(created, valueOrZero(createdOrdinal), slot, valueOrZero(ordinal)) && spentOrdinal != nil && ordinal != nil && valueOrZero(spentOrdinal) == valueOrZero(ordinal) && row.Spent != nil && row.Spent.Slot == slot && row.Spent.TxHash == m.Spent.TxHash && row.Spent.Hash == m.Spent.Hash
		valid = valid && row.Spent != nil && row.Spent.InputIndex != nil && *row.Spent.InputIndex == inputIndexes[ref]
		u := row.UTxO()
		if u.Datum == nil && datum != nil {
			u.Datum = *datum
		}
		if redeemer, scriptInput := scriptRefs[ref]; scriptInput {
			profile, profileErr := cardano.MarketProfileForAddress(row.Address, e.Provider.Config.Public.Network)
			if profileErr != nil || profile.ID != "jpg-v2-swap" || row.Spent == nil || row.Spent.Redeemer != redeemer || !jpgV2Accept(row.Spent) {
				valid = false
			}
			resolvedScripts[ref] = true
		} else if _, addressErr := cardano.Address(row.Address, e.Provider.Config.Public.Network, true); addressErr != nil {
			valid = false
		}
		inputs = append(inputs, u)
	}
	if err = rows.Err(); err != nil {
		return "", nil, false, false, err
	}
	rows.Close()
	if len(requireFunding) > 0 && requireFunding[0] && valid && found && ordinal != nil {
		var full bool
		inputs, full, err = appendRetainedFunding(ctx, tx, refs, inputs, slot, *ordinal, e.Provider.Config.Public.Network)
		if err != nil {
			return "", nil, false, false, err
		}
		valid = valid && full
	}
	// The complete retained spend-redeemer map identifies every Plutus input.
	// The pinned successful JPG V2 program excludes foreign script hashes.
	// Unresolved non-redeemer refs are allowed as funding, without inferring
	// their address or treating them as NFT-source evidence.
	complete := valid && found && len(resolvedScripts) == len(scriptRefs) && len(inputs) <= 256
	if len(requireFunding) > 0 && requireFunding[0] {
		var mint map[string]string
		// Generic fungible attribution requires every original funding Value and
		// an authenticated empty mint. Missing retention is not an empty Value.
		complete = complete && len(inputs) == len(refs) && json.Unmarshal(mintJSON, &mint) == nil && mint != nil && len(mint) == 0
	}
	var actors []string
	actor := ""
	if len(actorJSON) <= 128 && json.Unmarshal(actorJSON, &actors) == nil && len(actors) == 1 && cardano.Policy.MatchString(actors[0]) && actors[0] == strings.ToLower(actors[0]) {
		actor = actors[0]
	}
	return actor, inputs, valid && found && actor != "", complete, nil
}

func canonicalJPGV2SpendingScripts(raw json.RawMessage, refs []string, source cardano.Ref) (map[string]string, bool) {
	var redeemers map[string]string
	if len(raw) > 4096 || json.Unmarshal(raw, &redeemers) != nil || len(redeemers) < 1 || len(redeemers) > 2 {
		return nil, false
	}
	scripts, found := map[string]string{}, false
	for key, redeemer := range redeemers {
		index, err := strconv.Atoi(key)
		if err != nil || strconv.Itoa(index) != key || index < 0 || index >= len(refs) || !jpgV2Accept(&provider.MatchSpend{Redeemer: redeemer}) {
			return nil, false
		}
		scripts[refs[index]] = redeemer
		found = found || refs[index] == source.String()
	}
	return scripts, found
}

func canonicalSpendingRefs(raw json.RawMessage, source cardano.Ref) ([]string, bool) {
	var refs []cardano.Ref
	if len(raw) > 40000 || json.Unmarshal(raw, &refs) != nil || len(refs) == 0 || len(refs) > 256 {
		return nil, false
	}
	names, found := make([]string, 0, len(refs)), false
	for index, ref := range refs {
		if !cardano.Hash.MatchString(ref.TxHash) || ref.TxHash != strings.ToLower(ref.TxHash) || ref.Index > 65535 {
			return nil, false
		}
		if index > 0 {
			previous := refs[index-1]
			if ref.TxHash < previous.TxHash || ref.TxHash == previous.TxHash && ref.Index <= previous.Index {
				return nil, false
			}
		}
		found = found || ref == source
		names = append(names, ref.String())
	}
	return names, found
}

func valueOrZero(value *int32) int32 {
	if value == nil {
		return 0
	}
	return *value
}

func jpgV2Accept(spent *provider.MatchSpend) bool {
	if spent == nil {
		return false
	}
	data, err := cardano.Datum(spent.Redeemer)
	branch, fields, ok := cardano.Constr(data)
	return err == nil && ok && branch == 1 && len(fields) == 0
}

func (e *Engine) jpgV2PairedEvidence(ctx context.Context, m provider.Match, order *cardano.ForeignOrder, produced []provider.Match) (SpendEvidence, bool, error) {
	none := SpendEvidence{}
	actor, inputs, valid, complete, err := e.jpgV2HistoricalInputs(ctx, m)
	scriptCount, hasOffer := 0, false
	for _, input := range inputs {
		if profile, profileErr := cardano.MarketProfileForAddress(input.Address, e.Provider.Config.Public.Network); profileErr == nil && profile.ID == "jpg-v2-swap" {
			scriptCount++
			if decoded, decodeErr := cardano.DecodeForeignOrder(input, e.Provider.Config.Public.Network); decodeErr == nil && decoded.Kind != "ask" {
				hasOffer = true
			}
		}
	}
	// Unknown source evidence never turns a paired ask into a wallet fill.
	// Ordinary single-ask purchases retain their exact-payout recognizer.
	handled := order.Kind != "ask" || scriptCount > 1 || hasOffer || actor == order.Owner || !valid || !complete
	if err != nil || !handled || !valid || !complete || scriptCount > 2 {
		return none, handled, err
	}
	outputs, ok := externalOutputMap(m, produced)
	if !ok {
		return none, true, nil
	}
	var ask *cardano.ForeignOrder
	var askInput *cardano.UTxO
	var offer *cardano.ForeignOrder
	var offerInput cardano.UTxO
	walletInputs := []cardano.UTxO{}
	for _, input := range inputs {
		if _, err := cardano.Address(input.Address, e.Provider.Config.Public.Network, true); err == nil {
			walletInputs = append(walletInputs, input)
			continue
		}
		decoded, err := cardano.DecodeForeignOrder(input, e.Provider.Config.Public.Network)
		if err != nil || decoded.Profile.ID != "jpg-v2-swap" {
			return none, true, nil
		}
		if decoded.Kind == "ask" {
			if ask != nil || decoded.Owner != actor {
				return none, true, nil
			}
			copy := input
			ask, askInput = decoded, &copy
		} else {
			if offer != nil {
				return none, true, nil
			}
			offer, offerInput = decoded, input
		}
	}
	if offer == nil || (scriptCount == 2 && ask == nil) {
		return none, true, nil
	}
	if ask != nil {
		for _, input := range walletInputs {
			if input.Quantity(ask.Policy+ask.Name).Sign() != 0 {
				return none, true, nil
			}
		}
	}
	proof := jpgV2OfferSettlement(offer, offerInput, actor, ask, askInput, outputs, e.Provider.Config.Public.Network)
	if proof.Action == "accept" && ask == nil {
		found := 0
		actorAddress, _ := cardano.FromKeys(actor, "", e.Provider.Config.Public.Network)
		for _, input := range walletInputs {
			if input.Quantity(proof.Unit).Sign() == 0 {
				continue
			}
			if input.Quantity(proof.Unit).Cmp(big.NewInt(1)) != 0 || cardano.Enterprise(input.Address) != actorAddress {
				return none, true, nil
			}
			for _, asset := range input.Assets {
				if strings.HasPrefix(asset.Unit, offer.Policy) && asset.Unit != proof.Unit {
					return none, true, nil
				}
			}
			found++
		}
		if found != 1 {
			return none, true, nil
		}
	}
	if proof.Action == "accept" && order.Kind == "ask" {
		return SpendEvidence{Action: "offer-source", Unit: proof.Unit}, true, nil
	}
	return proof, true, nil
}

func jpgV2OfferSettlement(offer *cardano.ForeignOrder, input cardano.UTxO, actor string, ask *cardano.ForeignOrder, askInput *cardano.UTxO, outputs map[uint32]cardano.UTxO, network string) SpendEvidence {
	none := SpendEvidence{}
	if len(outputs) > 256 {
		return none
	}
	actorAddress, err := cardano.FromKeys(actor, "", network)
	if err != nil || actor != strings.ToLower(actor) || actor == offer.Owner {
		return none
	}
	unit := ""
	for _, out := range outputs {
		if out.Address != offer.Seller {
			continue
		}
		for _, asset := range out.Assets {
			if len(asset.Unit) >= 56 && asset.Unit[:56] == offer.Policy && cardano.IsNFT(asset.Unit, asset.Quantity) && (offer.Kind != "asset" || asset.Unit == offer.Policy+offer.Name) {
				if unit != "" {
					return none
				}
				unit = asset.Unit
			}
		}
	}
	if unit == "" || (ask != nil && (askInput == nil || ask.Policy+ask.Name != unit || ask.Owner != actor || askInput.Quantity(unit).Cmp(big.NewInt(1)) != 0)) {
		return none
	}
	for _, out := range outputs {
		if q := out.Quantity(unit); q.Sign() != 0 && (q.Cmp(big.NewInt(1)) != 0 || out.Address != offer.Seller) {
			return none
		}
	}
	// The source deposit is a distinct refund, excluded from both fixed
	// obligations and seller proceeds. It cannot satisfy either role twice.
	refunds := []int64{-1}
	if ask != nil {
		refunds = nil
		for index, out := range outputs {
			if out.Address == ask.Seller && plainForeignADA(out) && coins(out).Cmp(coins(*askInput)) == 0 {
				refunds = append(refunds, int64(index))
			}
		}
	}
	required := legacyExpectedPayouts(offer)
	requested := new(big.Int)
	for _, payout := range offer.Payouts {
		requested.Add(requested, payout.Lovelace)
	}
	residual := new(big.Int).Sub(coins(input), requested)
	if residual.Sign() <= 0 {
		return none
	}
	// The marked form is available only to a complete listed pair. It carries
	// an exact versioned floor, never arbitrary wallet change or overpayment.
	markedIndex := int64(-1)
	if askInput != nil && residual.Cmp(big.NewInt(cardano.JPGV2PairSellerFloor)) < 0 {
		tag, err := cardano.JPGV2PairProceedsTag(askInput.Ref, input.Ref)
		if err != nil {
			return none
		}
		for index, out := range outputs {
			if out.DatumType != "inline" {
				continue
			}
			raw, err := cardano.AuthenticatedDatum(out)
			value, ok := raw.([]byte)
			if err == nil && ok && bytes.Equal(value, tag) {
				if markedIndex != -1 || out.Address != ask.Seller || len(out.Assets) != 0 || out.ReferenceScript != nil || coins(out).Cmp(big.NewInt(cardano.JPGV2PairSellerFloor)) != 0 {
					return none
				}
				markedIndex = int64(index)
			}
		}
	}
	for _, refund := range refunds {
		for sellerIndex, sellerOutput := range outputs {
			matches := SameWallet(sellerOutput.Address, actorAddress)
			if ask != nil {
				matches = sellerOutput.Address == ask.Seller
			}
			exactPlain := markedIndex == -1 && plainForeignADA(sellerOutput) && coins(sellerOutput).Cmp(residual) == 0
			exactMarked := markedIndex == int64(sellerIndex)
			if int64(sellerIndex) == refund || !matches || (!exactPlain && !exactMarked) {
				continue
			}
			if _, err := cardano.Address(sellerOutput.Address, network, true); err != nil {
				continue
			}
			available := map[uint32]cardano.UTxO{}
			for index, out := range outputs {
				if int64(index) != refund && index != sellerIndex {
					available[index] = out
				}
			}
			ada, assets := sumForeignOutputs(available)
			covered := true
			for address, expected := range required {
				covered = covered && ada[address] != nil && expected.Covers(ada[address], assets[address])
			}
			if covered {
				return SpendEvidence{Action: "accept", Unit: unit, PriceLovelace: offer.Price.String()}
			}
		}
	}
	return none
}

func plainForeignADA(out cardano.UTxO) bool {
	return len(out.Assets) == 0 && out.Datum == nil && out.DatumHash == "" && (out.DatumType == "" || out.DatumType == "none") && out.ReferenceScript == nil
}
