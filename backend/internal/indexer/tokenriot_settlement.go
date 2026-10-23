package indexer

import (
	"context"
	"errors"
	"strings"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

// Retain possible configurations before interpreting their datum. A malformed
// configuration, wrong NFT quantity or wrong address must remain distinguishable
// from an absent historical reference, and must never authenticate a sale.
func tokenRiotConfigurationOutput(m provider.Match, network string) bool {
	if network != "mainnet" {
		return false
	}
	if cardano.TokenRiotAddressMatches(m.Address, cardano.TokenRiotConfigHash, network) {
		return true
	}
	for unit := range m.Value.Assets {
		if strings.ReplaceAll(unit, ".", "") == cardano.TokenRiotConfigUnit {
			return true
		}
	}
	return false
}

func historyPositionBefore(slot int64, ordinal int32, nextSlot int64, nextOrdinal int32) bool {
	return slot < nextSlot || (slot == nextSlot && ordinal < nextOrdinal)
}

// Only the retained successful spending transaction can name its configuration.
// One repeatable snapshot and one batched output lookup cover all references;
// today's configuration and live-UTxO providers are never consulted.
func (e *Engine) tokenRiotHistoricalConfiguration(ctx context.Context, m provider.Match) (*cardano.UTxO, *provider.Match, error) {
	if !e.historyEnabled() || e.DB == nil || m.Spent == nil || !cardano.Hash.MatchString(m.Spent.TxHash) || m.Spent.Slot <= 0 {
		return nil, nil, nil
	}
	tx, err := e.DB.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SET LOCAL statement_timeout='20s'"); err != nil {
		return nil, nil, err
	}
	var slot int64
	var ordinal *int32
	var successful bool
	var references []cardano.Ref
	var source provider.Match
	err = tx.QueryRow(ctx, `SELECT t.slot,t.transaction_index,t.spends_inputs,t.reference_inputs,o.body
 FROM chain_history_transactions t JOIN chain_history_outputs o ON o.outref=$2
 AND o.spend_tx=t.transaction_id AND o.spent_slot=t.slot AND o.spent_tx_index=t.transaction_index
 AND o.created_tx_index IS NOT NULL AND (o.created_slot,o.created_tx_index)<(t.slot,t.transaction_index)
 WHERE t.transaction_id=$1`, m.Spent.TxHash, m.UTxO().Ref.String()).Scan(&slot, &ordinal, &successful, &references, &source)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if !successful || ordinal == nil || slot != m.Spent.Slot || references == nil || len(references) == 0 || len(references) > 65535 || len(store.JSON(references)) > 8000000 || source.Spent == nil || source.Spent.TxHash != m.Spent.TxHash || source.Spent.Slot != slot || source.Spent.Redeemer != m.Spent.Redeemer || source.UTxO().Ref != m.UTxO().Ref {
		return nil, nil, nil
	}
	refs, seen := make([]string, 0, len(references)), map[string]bool{}
	for _, ref := range references {
		if !cardano.Hash.MatchString(ref.TxHash) || ref.TxHash != strings.ToLower(ref.TxHash) || ref.Index > 65535 || ref.TxHash == m.Spent.TxHash || seen[ref.String()] || ref == source.UTxO().Ref {
			return nil, nil, nil
		}
		seen[ref.String()] = true
		refs = append(refs, ref.String())
	}
	rows, err := tx.Query(ctx, `SELECT outref,body,created_slot,created_tx_index,spent_slot,spent_tx_index
 FROM chain_history_outputs WHERE outref=ANY($1::text[]) ORDER BY outref LIMIT 65536`, refs)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var configuration *cardano.UTxO
	size := 0
	for rows.Next() {
		var outref string
		var row provider.Match
		var created int64
		var createdOrdinal, spentOrdinal *int32
		var spent *int64
		if err = rows.Scan(&outref, &row, &created, &createdOrdinal, &spent, &spentOrdinal); err != nil {
			return nil, nil, err
		}
		size += len(store.JSON(row))
		if size > 8000000 {
			return nil, nil, provider.ErrMatchOverflow
		}
		if !tokenRiotConfigurationOutput(row, e.Provider.Config.Public.Network) {
			continue
		}
		if configuration != nil || !seen[outref] || row.UTxO().Ref.String() != outref || row.Created == nil || row.Created.Slot != created || createdOrdinal == nil || !historyPositionBefore(created, *createdOrdinal, slot, *ordinal) || (spent != nil && (spentOrdinal == nil || !historyPositionBefore(slot, *ordinal, *spent, *spentOrdinal))) {
			return nil, nil, nil
		}
		u := row.UTxO()
		if _, err := cardano.AuthenticateTokenRiotConfig(u, e.Provider.Config.Public.Network); err != nil {
			return nil, nil, nil
		}
		configuration = &u
	}
	if err = rows.Err(); err != nil {
		return nil, nil, err
	}
	return configuration, &source, nil
}

func tokenRiotPaidOutputs(source provider.Match, produced []provider.Match, plan *cardano.TokenRiotPlan, buyer, unit string) bool {
	outputs, valid := externalOutputMap(source, produced)
	if !valid {
		return false
	}
	moved := false
	for _, output := range outputs {
		if output.Quantity(unit).Sign() <= 0 {
			continue
		}
		if moved || output.Address != buyer || output.Quantity(unit).String() != "1" {
			return false
		}
		moved = true
	}
	if !moved {
		return false
	}
	for _, wanted := range plan.Outputs {
		paid := false
		for _, actual := range outputs {
			if actual.Address != wanted.Address || coins(actual).Cmp(wanted.Lovelace) < 0 || wanted.ExactLovelace && coins(actual).Cmp(wanted.Lovelace) != 0 {
				continue
			}
			covers := len(wanted.Assets) > 0 || len(actual.Assets) == 0
			for _, asset := range wanted.Assets {
				if actual.Quantity(asset.Unit).String() != asset.Quantity {
					covers = false
				}
			}
			if covers {
				paid = true
				break
			}
		}
		if !paid {
			return false
		}
	}
	return true
}
func (e *Engine) tokenRiotSaleEvidence(ctx context.Context, m provider.Match, produced []provider.Match) (SpendEvidence, error) {
	none := SpendEvidence{}
	configuration, source, err := e.tokenRiotHistoricalConfiguration(ctx, m)
	if err != nil || configuration == nil || source == nil {
		return none, err
	}
	if proof, handled, err := e.tokenRiotCompleteHistoricalEvidence(ctx, *source, *configuration, produced); handled || err != nil {
		return proof, err
	}
	redeemer, err := cardano.ParseTokenRiotRedeemer(source.Spent.Redeemer)
	if err != nil {
		return none, nil
	}
	if redeemer.Kind == "acceptOffer" || redeemer.Kind == "completeOffer" {
		ask, offer, err := e.tokenRiotHistoricalPair(ctx, *source)
		if err != nil || ask == nil || offer == nil {
			return none, err
		}
		auth, err := cardano.AuthenticateTokenRiotOrder(*ask, e.Provider.Config.Public.Network)
		if err != nil {
			return none, nil
		}
		actor, err := cardano.TokenRiotPayToAddress(auth.Datum.Owner, e.Provider.Config.Public.Network)
		if err != nil {
			return none, nil
		}
		plan, err := cardano.TokenRiotValueOfferSettlement(*ask, *offer, *configuration, actor, e.Provider.Config.Public.Network)
		if err != nil || len(ask.Assets) != 1 {
			return none, nil
		}
		buyer, err := cardano.AuthenticateTokenRiotOrder(*offer, e.Provider.Config.Public.Network)
		if err != nil {
			return none, nil
		}
		address, err := cardano.TokenRiotPayToAddress(buyer.Datum.Owner, e.Provider.Config.Public.Network)
		if err != nil {
			return none, nil
		}
		unit := ask.Assets[0].Unit
		if !tokenRiotPaidOutputs(*source, produced, plan.TokenRiotPlan, address, unit) {
			return none, nil
		}
		if source.UTxO().Ref == ask.Ref {
			return SpendEvidence{Action: "offer-source", Unit: unit}, nil
		}
		return SpendEvidence{Action: "accept", Unit: unit, PriceLovelace: plan.Price.String(), PriceAssets: plan.PriceAssets}, nil
	}
	if redeemer.Kind != "buy" || redeemer.Buyer == nil {
		return none, nil
	}
	buyer, err := cardano.TokenRiotPayToAddress(*redeemer.Buyer, e.Provider.Config.Public.Network)
	if err != nil {
		return none, nil
	}
	input := source.UTxO()
	auth, err := cardano.AuthenticateTokenRiotOrder(input, e.Provider.Config.Public.Network)
	if err != nil || auth.Datum.Kind != "ask" || len(input.Assets) != 1 {
		return none, nil
	}
	var plan *cardano.TokenRiotPlan
	var priceAssets []cardano.Asset
	if auth.Datum.Payment.PolicyID != "" {
		native, err := cardano.TokenRiotTokenBuySettlement(input, *configuration, buyer, auth.Datum.Payment.PolicyID+redeemer.SpecificToken, e.Provider.Config.Public.Network)
		if err != nil {
			return none, nil
		}
		plan = native.TokenRiotPlan
		priceAssets = native.PriceAssets
	} else {
		if redeemer.SpecificToken != "" {
			return none, nil
		}
		plan, err = cardano.TokenRiotBuySettlement(input, *configuration, buyer, e.Provider.Config.Public.Network)
		if err != nil {
			return none, nil
		}
	}
	unit := input.Assets[0].Unit
	if !tokenRiotPaidOutputs(*source, produced, plan, buyer, unit) {
		return none, nil
	}
	return SpendEvidence{Action: "buy", Unit: unit, PriceLovelace: plan.Price.String(), PriceAssets: priceAssets}, nil
}
