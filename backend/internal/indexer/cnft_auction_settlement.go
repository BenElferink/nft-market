package indexer

import (
	"context"
	"math/big"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

// All script sources and ordinary funding come from this canonical retained
// transaction snapshot. No live lookup may fill a historical input gap.
func cnftRetainedInputs(ctx context.Context, tx pgx.Tx, refs []string, scripts map[int]string, source provider.Match, slot int64, ordinal int32) ([]cardano.UTxO, bool, error) {
	rows, err := tx.Query(ctx, `SELECT o.outref,o.body,o.created_slot,o.created_tx_index,o.spent_tx_index,d.cbor FROM chain_history_outputs o LEFT JOIN chain_history_datums d ON d.hash=o.body->>'datum_hash' WHERE o.outref=ANY($1::text[]) ORDER BY o.outref LIMIT 257`, refs)
	if err != nil {
		return nil, false, err
	}
	inputs := []cardano.UTxO{}
	seen := map[string]bool{}
	indexes := map[string]int{}
	for i, r := range refs {
		indexes[r] = i
	}
	size := 0
	valid := true
	for rows.Next() {
		var ref string
		var m provider.Match
		var created int64
		var createdOrdinal, spentOrdinal *int32
		var original *string
		if err = rows.Scan(&ref, &m, &created, &createdOrdinal, &spentOrdinal, &original); err != nil {
			rows.Close()
			return nil, false, err
		}
		size += len(store.JSON(m))
		if size > 8000000 {
			rows.Close()
			return nil, false, provider.ErrMatchOverflow
		}
		index, known := indexes[ref]
		valid = valid && known && !seen[ref] && ref == m.UTxO().Ref.String() && m.Created != nil && m.Created.Slot == created && createdOrdinal != nil && historyPositionBefore(created, valueOrZero(createdOrdinal), slot, ordinal) && spentOrdinal != nil && *spentOrdinal == ordinal && m.Spent != nil && m.Spent.Slot == slot && m.Spent.TxHash == source.Spent.TxHash && m.Spent.Hash == source.Spent.Hash && m.Spent.InputIndex != nil && *m.Spent.InputIndex == uint32(index)
		seen[ref] = true
		u := m.UTxO()
		if original != nil {
			u.Datum = *original
		}
		if redeemer, script := scripts[index]; script {
			valid = valid && m.Spent != nil && m.Spent.Redeemer == redeemer
			if _, e := cardano.AuthenticatedDatum(u); e != nil {
				valid = false
			}
		} else if _, e := cardano.Address(u.Address, "mainnet", true); e != nil || u.DatumType == "inline" || u.DatumHash != "" || u.Datum != nil && u.Datum != "" || u.ReferenceScript != nil {
			valid = false
		}
		inputs = append(inputs, u)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, false, err
	}
	for index := range scripts {
		if !seen[refs[index]] {
			valid = false
		}
	}
	if !valid {
		return inputs, false, nil
	}
	return appendRetainedFunding(ctx, tx, refs, inputs, slot, ordinal, "mainnet")
}
func (e *Engine) cnftAuctionHistoricalEvidence(ctx context.Context, m provider.Match, produced []provider.Match) (SpendEvidence, bool, error) {
	none := SpendEvidence{}
	profile, err := cardano.MarketProfileForAddress(m.Address, e.Provider.Config.Public.Network)
	if err != nil || profile.ID != "cnft-v3-auction" && profile.ID != "cnft-v3-escrow" {
		return none, false, nil
	}
	h, err := e.cnftHistoricalEvidence(ctx, m, produced, true)
	if err != nil || h == nil {
		return none, true, err
	}
	if profile.ID == "cnft-v3-escrow" {
		if _, err = cardano.ParseCNFTBoundAuctionBid(h.Source, "mainnet"); err != nil {
			return none, false, nil
		}
	}
	return e.cnftAuctionProof(h), true, nil
}
func (e *Engine) cnftAuctionProof(h *cnftHistoryEvidence) SpendEvidence {
	none := SpendEvidence{}
	if h == nil || len(h.Inputs) == 0 || len(h.Refs) != len(h.Inputs) || len(h.Scripts) < 1 || len(h.Scripts) > 17 {
		return none
	}
	byRef := map[string]cardano.UTxO{}
	for _, u := range h.Inputs {
		byRef[u.Ref.String()] = u
	}
	var auction *cardano.UTxO
	bids := []cardano.UTxO{}
	auctionIndex := -1
	for index := range h.Scripts {
		if index < 0 || index >= len(h.Refs) {
			return none
		}
		u, ok := byRef[h.Refs[index]]
		if !ok {
			return none
		}
		if _, err := cardano.ParseCNFTAuction(u, "mainnet"); err == nil {
			if auction != nil {
				return none
			}
			copy := u
			auction = &copy
			auctionIndex = index
		} else {
			if _, err = cardano.ParseCNFTBoundAuctionBid(u, "mainnet"); err != nil {
				return none
			}
			bids = append(bids, u)
		}
	}
	if auction == nil {
		return none
	}
	raw, err := cardano.Datum(h.Scripts[auctionIndex])
	branch, fields, ok := cardano.Constr(raw)
	if err != nil || !ok || len(fields) != 0 || branch > 2 {
		return none
	}
	action := []string{"collect-bids", "close", "emergency-close"}[branch]
	actor, err := cardano.FromKeys(h.Actor, "", "mainnet")
	if err != nil {
		return none
	}
	p, err := cardano.PlanCNFTAuction(*auction, bids, "mainnet", actor, action, cnftSlotMilliseconds(h.Validity.InvalidBefore), cnftSlotMilliseconds(h.Validity.InvalidAfter))
	if err != nil {
		return none
	}
	if len(p.Spends) != len(h.Scripts) || len(p.Mint) != len(h.Mints) || len(p.Mint) != len(h.MintRedeemers) {
		return none
	}
	for _, s := range p.Spends {
		index := -1
		for i, r := range h.Refs {
			if r == s.Source.Ref.String() {
				index = i
				break
			}
		}
		got, err := cardano.Datum(h.Scripts[index])
		if index < 0 || err != nil || !cnftSameData(got, s.Redeemer) {
			return none
		}
	}
	for _, m := range p.Mint {
		if !cnftMintAction(h, m) {
			return none
		}
	}
	if !cnftAuctionPaid(h, p) {
		return none
	}
	m, err := cardano.CNFTAuctionManifest(*auction, p.Auction)
	if err != nil {
		return none
	}
	if h.Source.Ref != auction.Ref {
		bid, err := cardano.ParseCNFTBoundAuctionBid(h.Source, "mainnet")
		if err != nil {
			return none
		}
		manifest, err := cardano.CNFTAuctionBidManifest(h.Source, bid)
		if err != nil {
			return none
		}
		return SpendEvidence{Action: "offer-source", OrderID: manifest.OrderID}
	}
	if action == "collect-bids" {
		return SpendEvidence{Action: "update-auction", OrderID: m.OrderID}
	}
	if p.EconomicPrice.Sign() == 0 {
		return SpendEvidence{Action: "unlist", OrderID: m.OrderID}
	}
	if len(m.Offered) == 0 {
		return none
	}
	for _, a := range m.Offered {
		if e.isFeeReceiptPolicy(a.Unit[:56]) {
			return none
		}
	}
	return SpendEvidence{Action: "buy", OrderID: m.OrderID, Members: m.Offered, Unit: m.Offered[0].Unit, PriceLovelace: p.EconomicPrice.String()}
}

// The exact source-derived output prefix includes every recipient, refund,
// continuation and authenticated Activity escrow. Extra outputs may only return
// ordinary actor change. Native conservation includes mint/burn explicitly.
func cnftAuctionPaid(h *cnftHistoryEvidence, p *cardano.CNFTAuctionPlan) bool {
	if len(h.Outputs) < len(p.Outputs) || len(h.Outputs) > 256 || len(h.Inputs) > 256 {
		return false
	}
	in, out := cardano.CNFTValue{}, cardano.CNFTValue{}
	for _, u := range h.Inputs {
		v, err := cardano.CNFTSourceValue(u)
		if err != nil {
			return false
		}
		cnftAddValue(in, v)
	}
	for unit, q := range h.Mints {
		if in[unit] == nil {
			in[unit] = new(big.Int)
		}
		in[unit].Add(in[unit], q)
		if in[unit].Sign() < 0 {
			return false
		}
	}
	for i, u := range h.Outputs {
		actual, err := cardano.CNFTSourceValue(u)
		if err != nil || u.ReferenceScript != nil {
			return false
		}
		cnftAddValue(out, actual)
		if i >= len(p.Outputs) {
			if cnftKey(u.Address) != p.Actor || u.DatumHash != "" || u.Datum != nil || u.DatumType == "inline" {
				return false
			}
			continue
		}
		wanted := p.Outputs[i]
		wantCoins := wanted.Value[""]
		if wantCoins == nil {
			wantCoins = new(big.Int)
		}
		if u.Address != wanted.Address || u.Quantity("lovelace").Cmp(wantCoins) < 0 || u.DatumHash != wanted.DatumHash || len(u.Assets) != len(cnftNativeValue(wanted.Value)) {
			return false
		}
		for unit, q := range wanted.Value {
			if unit != "" && u.Quantity(unit).Cmp(q) != 0 {
				return false
			}
		}
		if wanted.DatumCBOR != "" {
			_, err := cardano.AuthenticatedDatum(u)
			original, exact := u.Datum.(string)
			if err != nil || !exact || original != wanted.DatumCBOR {
				return false
			}
		} else if u.Datum != nil || u.DatumType == "inline" {
			return false
		}
	}
	for unit, q := range in {
		if unit != "" && q.Sign() != 0 && (out[unit] == nil || out[unit].Cmp(q) != 0) {
			return false
		}
	}
	for unit, q := range out {
		if unit != "" && q.Sign() != 0 && (in[unit] == nil || in[unit].Cmp(q) != 0) {
			return false
		}
	}
	return true
}
func cnftNativeValue(v cardano.CNFTValue) []cardano.Asset {
	_, assets := cardano.CNFTValueAssets(v)
	return assets
}
