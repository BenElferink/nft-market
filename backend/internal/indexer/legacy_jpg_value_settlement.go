package indexer

import (
	"context"
	"encoding/json"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/registry"
	"github.com/jackc/pgx/v5"
)

// V1 has exactly one body signer and datum-bearing source. It may additionally
// mint one canonical native fee receipt; that exception must be authenticated
// from the retained mint and original source, never inferred from output assets.
func (e *Engine) legacyJPGValueHistoricalInputs(ctx context.Context, match provider.Match, namedProfile ...string) (string, []cardano.UTxO, string, bool, error) {
	if !e.historyEnabled() || e.DB == nil || match.Spent == nil || !cardano.Hash.MatchString(match.Spent.TxHash) || match.Spent.Slot <= 0 {
		return "", nil, "", false, nil
	}
	releaseArchive, pinErr := e.PinHistoryDatums(ctx, match.Spent.TxHash, match.DatumHash)
	if pinErr != nil {
		return "", nil, "", false, pinErr
	}
	defer releaseArchive()
	tx, err := e.DB.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return "", nil, "", false, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SET LOCAL statement_timeout='20s'"); err != nil {
		return "", nil, "", false, err
	}
	var slot int64
	var ordinal *int32
	var successful bool
	var refsJSON, redeemerJSON, mintJSON, signerJSON json.RawMessage
	err = tx.QueryRow(ctx, `SELECT slot,transaction_index,spends_inputs,spending_inputs,spending_redeemers,transaction_mint,required_extra_signatories FROM chain_history_transactions WHERE transaction_id=$1`, match.Spent.TxHash).Scan(&slot, &ordinal, &successful, &refsJSON, &redeemerJSON, &mintJSON, &signerJSON)
	if err == pgx.ErrNoRows {
		return "", nil, "", false, nil
	}
	if err != nil {
		return "", nil, "", false, err
	}
	refs, valid := canonicalSpendingRefs(refsJSON, match.UTxO().Ref)
	var mint map[string]string
	var redeemers map[string]string
	var actors []string
	if !valid || !successful || ordinal == nil || slot != match.Spent.Slot || len(mintJSON) > 1024 || json.Unmarshal(mintJSON, &mint) != nil || mint == nil || len(mint) > 1 || len(redeemerJSON) > 4096 || json.Unmarshal(redeemerJSON, &redeemers) != nil || len(redeemers) != 1 || len(signerJSON) > 128 || json.Unmarshal(signerJSON, &actors) != nil || len(actors) != 1 || !cardano.Policy.MatchString(actors[0]) || actors[0] != strings.ToLower(actors[0]) {
		return "", nil, "", false, nil
	}
	indexes := map[string]uint32{}
	sourceIndex := -1
	for i, ref := range refs {
		indexes[ref] = uint32(i)
		if ref == match.UTxO().Ref.String() {
			sourceIndex = i
		}
	}
	if sourceIndex < 0 || redeemers[strconv.Itoa(sourceIndex)] != match.Spent.Redeemer {
		return "", nil, "", false, nil
	}
	rows, err := tx.Query(ctx, `SELECT o.outref,o.body,o.created_slot,o.created_tx_index,o.spent_tx_index,d.cbor FROM chain_history_outputs o LEFT JOIN chain_history_datums d ON d.hash=o.body->>'datum_hash' WHERE o.outref=ANY($1::text[]) ORDER BY o.outref LIMIT 257`, refs)
	if err != nil {
		return "", nil, "", false, err
	}
	defer rows.Close()
	inputs, seen, size := []cardano.UTxO{}, map[string]bool{}, 0
	var source *cardano.UTxO
	for rows.Next() {
		var ref string
		var row provider.Match
		var created int64
		var createdOrdinal, spentOrdinal *int32
		var datum *string
		if err = rows.Scan(&ref, &row, &created, &createdOrdinal, &spentOrdinal, &datum); err != nil {
			return "", nil, "", false, err
		}
		size += len(store.JSON(row))
		if size > 8000000 {
			return "", nil, "", false, provider.ErrMatchOverflow
		}
		index, known := indexes[ref]
		if !known || seen[ref] || ref != row.UTxO().Ref.String() || row.Created == nil || row.Created.Slot != created || createdOrdinal == nil || !historyPositionBefore(created, *createdOrdinal, slot, *ordinal) || spentOrdinal == nil || *spentOrdinal != *ordinal || row.Spent == nil || row.Spent.TxHash != match.Spent.TxHash || row.Spent.Slot != slot || row.Spent.Hash != match.Spent.Hash || row.Spent.InputIndex == nil || *row.Spent.InputIndex != index {
			return "", nil, "", false, nil
		}
		seen[ref] = true
		in := row.UTxO()
		if in.Datum == nil && datum != nil {
			in.Datum = *datum
		}
		if int(index) == sourceIndex {
			if string(store.JSON(row)) != string(store.JSON(match)) {
				return "", nil, "", false, nil
			}
			if len(namedProfile) == 0 {
				if _, err := cardano.ParseLegacyJPGValueOrder(in, e.Provider.Config.Public.Network); err != nil {
					return "", nil, "", false, nil
				}
			} else if order, err := cardano.DecodeForeignOrder(in, e.Provider.Config.Public.Network); err != nil || order.Profile.ID != namedProfile[0] || (order.LegacyNamedValue == nil && !(namedProfile[0] == "jab-legacy" && !order.RecoveryOnly && order.Legacy != nil && order.Legacy.Sale != nil)) {
				return "", nil, "", false, nil
			}
			copy := in
			source = &copy
		}
		inputs = append(inputs, in)
	}
	if err = rows.Err(); err != nil {
		return "", nil, "", false, err
	}
	rows.Close()
	if source == nil {
		return "", nil, "", false, nil
	}
	inputs, full, err := appendRetainedFunding(ctx, tx, refs, inputs, slot, *ordinal, e.Provider.Config.Public.Network)
	if err != nil || !full {
		return "", nil, "", false, err
	}
	for _, in := range inputs {
		if !fliprNativeValidOutputValue(in) {
			return "", nil, "", false, nil
		}
		if in.Ref != source.Ref {
			if _, err := cardano.Address(in.Address, "mainnet", true); err != nil || !ordinaryValueOutput(in) {
				return "", nil, "", false, nil
			}
		}
	}
	receipt, valid := e.legacyJPGValueReceipt(*source, mint)
	return actors[0], inputs, receipt, valid, nil
}

func (e *Engine) legacyJPGValueReceipt(source cardano.UTxO, mint map[string]string) (string, bool) {
	if mint == nil || len(mint) > 1 {
		return "", false
	}
	if len(mint) == 0 {
		return "", true
	}
	if len(source.Assets) == 0 {
		return "", false
	}
	keys := registry.FeeAuthorizationKeys(e.Provider.Config.Public.Network)
	if r := e.Provider.Config.Public.Release; r != nil && r.Network == "mainnet" && r.ServiceFeeVersion == "holder-v1" {
		keys = append(keys, r.FeeAuthorizationKeyHash)
	}
	for _, key := range keys {
		if receipt, err := cardano.NewLegacyFeeReceipt(key, source.Ref); err == nil && mint[receipt.Unit] == "1" {
			return receipt.Unit, true
		}
	}
	return "", false
}

func (e *Engine) legacyJPGValueHistoricalEvidence(ctx context.Context, match provider.Match, branch uint64, fields int, produced []provider.Match) (SpendEvidence, error) {
	actor, inputs, receipt, complete, err := e.legacyJPGValueHistoricalInputs(ctx, match)
	if err != nil || !complete {
		return SpendEvidence{}, err
	}
	outputs, valid := externalOutputMap(match, produced)
	if !valid {
		return SpendEvidence{}, nil
	}
	var fee *big.Int
	if len(match.UTxO().Assets) == 0 {
		fee, err = e.marketHistoricalFee(ctx, match)
		if err != nil {
			return SpendEvidence{}, err
		}
	}
	for _, source := range inputs {
		if source.Ref == match.UTxO().Ref {
			return e.legacyJPGValueSaleEvidence(source, branch, fields, outputs, inputs, actor, receipt, fee), nil
		}
	}
	return SpendEvidence{}, nil
}

func (e *Engine) legacyJPGValueSaleEvidence(source cardano.UTxO, branch uint64, fields int, outputs map[uint32]cardano.UTxO, inputs []cardano.UTxO, actor, receipt string, fee *big.Int) SpendEvidence {
	none := SpendEvidence{}
	order, err := cardano.ParseLegacyJPGValueOrder(source, e.Provider.Config.Public.Network)
	if err != nil || branch != 1 || fields != 0 || !cardano.Policy.MatchString(actor) || actor != strings.ToLower(actor) || actor == order.Manifest.MakerAuthority {
		return none
	}
	manifest := order.Manifest
	if len(inputs) == 0 || len(inputs) > 256 || len(outputs) == 0 || len(outputs) > 256 {
		return none
	}
	seenInputs, foundSource := map[cardano.Ref]bool{}, false
	for _, in := range inputs {
		if seenInputs[in.Ref] || !fliprNativeValidOutputValue(in) {
			return none
		}
		seenInputs[in.Ref] = true
		if in.Ref == source.Ref {
			foundSource = true
			continue
		}
		a, err := cardano.Address(in.Address, "mainnet", true)
		if err != nil || a.PaymentKeyHash().String() != actor || !ordinaryValueOutput(in) {
			return none
		}
	}
	if !foundSource {
		return none
	}
	// The optional receipt is already authenticated by the retained mint. Its
	// single newly minted unit is removed only for ordinary native conservation.
	filtered := make(map[uint32]cardano.UTxO, len(outputs))
	minted, receiptKey := new(big.Int), ""
	for index, out := range outputs {
		if !fliprNativeValidOutputValue(out) {
			return none
		}
		copy := out
		copy.Assets = nil
		for _, asset := range out.Assets {
			if receipt != "" && asset.Unit == receipt {
				if !ordinaryValueOutput(out) {
					return none
				}
				a, err := cardano.Address(out.Address, "mainnet", true)
				if err != nil || receiptKey != "" {
					return none
				}
				receiptKey = a.PaymentKeyHash().String()
				minted.Add(minted, out.Quantity(receipt))
			} else {
				copy.Assets = append(copy.Assets, asset)
			}
		}
		filtered[index] = copy
	}
	if receipt != "" && (order.Kind != "ask" || minted.Cmp(big.NewInt(1)) != 0 || receiptKey != actor) {
		return none
	}
	for _, in := range inputs {
		if receipt != "" && in.Quantity(receipt).Sign() != 0 {
			return none
		}
	}
	wanted, paid, wildcards := map[string]map[string]*big.Int{}, map[string]map[string]*big.Int{}, map[string]map[string]*big.Int{}
	recipients := map[string]bool{manifest.MakerAuthority: true}
	add := func(into map[string]map[string]*big.Int, address, unit string, q *big.Int) {
		if into[address] == nil {
			into[address] = map[string]*big.Int{}
		}
		if into[address][unit] == nil {
			into[address][unit] = new(big.Int)
		}
		into[address][unit].Add(into[address][unit], q)
	}
	for _, row := range manifest.Obligations {
		if a, err := cardano.Address(row.Address, "mainnet", true); err == nil {
			key := a.PaymentKeyHash().String()
			if key == actor {
				return none
			}
			recipients[key] = true
		}
		add(wanted, row.Address, "", mustMarketQuantity(row.Exact.Lovelace))
		for _, asset := range row.Exact.Assets {
			if e.isFeeReceiptPolicy(asset.Unit[:56]) {
				return none
			}
			add(wanted, row.Address, asset.Unit, mustMarketQuantity(asset.Quantity))
		}
		for _, wildcard := range row.Wildcards {
			if e.isFeeReceiptPolicy(wildcard.PolicyID) {
				return none
			}
			add(wildcards, row.Address, wildcard.PolicyID, mustMarketQuantity(wildcard.Quantity))
		}
	}
	if order.Kind == "ask" {
		add(wanted, manifest.RefundAddress, "", source.Quantity("lovelace"))
	}
	for _, out := range filtered {
		if wanted[out.Address] == nil || !ordinaryValueOutput(out) {
			continue
		}
		add(paid, out.Address, "", out.Quantity("lovelace"))
		for _, asset := range out.Assets {
			add(paid, out.Address, asset.Unit, out.Quantity(asset.Unit))
		}
	}
	traded := map[string]*big.Int{}
	for address, value := range wanted {
		for unit, q := range value {
			if q.Sign() > 0 && (paid[address][unit] == nil || paid[address][unit].Cmp(q) < 0) {
				return none
			}
			if unit != "" {
				if traded[unit] == nil {
					traded[unit] = new(big.Int)
				}
				traded[unit].Add(traded[unit], q)
			}
		}
		for policy, wildcard := range wildcards[address] {
			residual := new(big.Int)
			for unit, q := range paid[address] {
				if len(unit) < 56 || unit[:56] != policy {
					continue
				}
				remaining := new(big.Int).Set(q)
				if exact := value[unit]; exact != nil {
					remaining.Sub(remaining, exact)
				}
				if remaining.Sign() < 0 {
					return none
				}
				residual.Add(residual, remaining)
				if traded[unit] == nil {
					traded[unit] = new(big.Int)
				}
				traded[unit].Add(traded[unit], remaining)
			}
			if residual.Cmp(wildcard) != 0 {
				return none
			}
		}
	}
	assets := []cardano.Asset{}
	for unit, q := range traded {
		if q.Sign() > 0 {
			assets = append(assets, cardano.Asset{Unit: unit, Quantity: q.String()})
		}
	}
	sort.Slice(assets, func(i, j int) bool { return assets[i].Unit < assets[j].Unit })
	if order.Kind == "ask" {
		for _, asset := range manifest.Offered {
			if e.isFeeReceiptPolicy(asset.Unit[:56]) {
				return none
			}
		}
		buyer, valid := marketOrderNetBuyer(source, inputs, filtered, manifest.Offered, assets, recipients)
		if !valid || buyer != actor || order.Price.Sign() == 0 && !validNativeConsideration(assets) {
			return none
		}
		return SpendEvidence{Action: "buy", Unit: manifest.Offered[0].Unit, OrderID: manifest.OrderID, Members: append([]cardano.Asset{}, manifest.Offered...), PriceLovelace: order.Price.String(), PriceAssets: assets}
	}
	if len(assets) == 0 || !validNativeConsideration(assets) || !marketOrderNetADA(source, inputs, filtered, actor, fee, order.Residual) {
		return none
	}
	// A single taker supplies all targets. Unknown co-funding or maker-owned
	// holdings cannot establish a sale merely by returning those assets.
	for _, in := range inputs {
		if in.Ref == source.Ref {
			continue
		}
		a, err := cardano.Address(in.Address, "mainnet", true)
		if err != nil || a.PaymentKeyHash().String() != actor || !ordinaryValueOutput(in) {
			return none
		}
	}
	// Empty native mint, an ADA-only source, complete taker inputs, and exact
	// native conservation prove that recipient targets came from this taker.
	if !legacyJPGValueNativeConserved(inputs, filtered) {
		return none
	}
	return SpendEvidence{Action: "accept", Unit: assets[0].Unit, OrderID: manifest.OrderID, Members: assets, PriceLovelace: order.Price.String()}
}

func legacyJPGValueNativeConserved(inputs []cardano.UTxO, outputs map[uint32]cardano.UTxO) bool {
	total := map[string]*big.Int{}
	add := func(value cardano.UTxO, sign int64) {
		for _, asset := range value.Assets {
			if total[asset.Unit] == nil {
				total[asset.Unit] = new(big.Int)
			}
			total[asset.Unit].Add(total[asset.Unit], new(big.Int).Mul(value.Quantity(asset.Unit), big.NewInt(sign)))
		}
	}
	for _, in := range inputs {
		if !fliprNativeValidOutputValue(in) {
			return false
		}
		add(in, 1)
	}
	for _, out := range outputs {
		add(out, -1)
	}
	for _, q := range total {
		if q.Sign() != 0 {
			return false
		}
	}
	return true
}
