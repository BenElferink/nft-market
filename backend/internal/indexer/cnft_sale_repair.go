package indexer

import (
	"context"
	"log/slog"
	"math/big"
	"net/url"
	"strings"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

const cnftSaleRepairBatch = 200

// RepairCNFTSales reclassifies legacy cnft.io buys that were recorded as
// unlists before #413. It reads retained history only, changes a spend only
// when its unlist row exists and the buy is now proven, and is safe to rerun.
func (e *Engine) RepairCNFTSales(ctx context.Context) (int, error) {
	if !e.historyEnabled() {
		return 0, nil
	}
	repaired := 0
	for _, venue := range e.Watch() {
		profile, err := cardano.MarketProfileForAddress(venue.Address, e.Provider.Config.Public.Network)
		if venue.Venue != "cnftio" || err != nil || profile.ID != "cnft-v1" && profile.ID != "cnft-v2" {
			continue
		}
		slot, ref := int64(0), ""
		for {
			rows, err := e.DB.Pool.Query(ctx, `SELECT spent_slot,outref,spend_tx FROM chain_history_outputs WHERE address=$1 AND spent_slot IS NOT NULL AND spend_tx IS NOT NULL AND (spent_slot,outref)>($2,$3) ORDER BY spent_slot,outref LIMIT $4`, venue.Address, slot, ref, cnftSaleRepairBatch)
			if err != nil {
				return repaired, err
			}
			type spend struct {
				slot int64
				tx   string
			}
			batch, count := []spend{}, 0
			for rows.Next() {
				var s spend
				if err = rows.Scan(&s.slot, &ref, &s.tx); err != nil {
					rows.Close()
					return repaired, err
				}
				slot, count = s.slot, count+1
				if len(batch) == 0 || batch[len(batch)-1] != s {
					batch = append(batch, s)
				}
			}
			rows.Close()
			if err = rows.Err(); err != nil {
				return repaired, err
			}
			for _, s := range batch {
				// One unprovable spend must not stop the rest.
				n, err := e.repairCNFTSpend(ctx, venue, s.tx, s.slot)
				if ctx.Err() != nil {
					return repaired, ctx.Err()
				}
				if err != nil {
					slog.Warn("cnft sale repair skipped a spend", "tx", s.tx, "error", err)
				}
				repaired += n
			}
			if count < cnftSaleRepairBatch {
				break
			}
			slog.Info("cnft sale repair progress", "profile", profile.ID, "slot", slot, "sales", repaired)
		}
	}
	return repaired, nil
}

func (e *Engine) repairCNFTSpend(ctx context.Context, venue Venue, txHash string, slot int64) (int, error) {
	var unlisted bool
	at := SlotTime(slot, e.Provider.Config.Public.Network)
	// An event carries its block time, which is indexed. Event-id ranges would
	// depend on the database collation.
	if err := e.DB.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM activity WHERE chain='cardano' AND at_ms=$1 AND kind='unlist' AND body->>'txHash'=$2)`, at.UnixMilli(), txHash).Scan(&unlisted); err != nil || !unlisted {
		return 0, err
	}
	spent, err := e.spentMatches(ctx, venue.Address, slot, txHash)
	if err != nil {
		return 0, err
	}
	produced, err := e.matches(ctx, "*@"+txHash, url.Values{})
	if err != nil {
		return 0, err
	}
	listings, proofs := []store.Document{}, map[string]SpendEvidence{}
	for _, m := range spent {
		if m.Spent == nil || m.Spent.TxHash != txHash {
			continue
		}
		proof, err := e.spendEvidence(ctx, m, venue.Venue, produced)
		if err != nil {
			return 0, err
		}
		if proof.Action != "buy" {
			continue
		}
		listing, _, err := e.decoded(ctx, m, venue.Venue)
		if err != nil {
			return 0, err
		}
		if listing != nil {
			listing["postedAt"] = listing["listedAt"]
			listings = append(listings, listing)
			proofs[store.String(listing, "id")] = proof
		}
	}
	outputs := []TxOutput{}
	for _, m := range produced {
		u := m.UTxO()
		coins, ok := new(big.Int).SetString(u.Lovelace, 10)
		if !ok {
			return 0, nil
		}
		units := []string{}
		for _, a := range u.Assets {
			if positiveAmount(a.Quantity) {
				units = append(units, a.Unit)
			}
		}
		outputs = append(outputs, TxOutput{u.Address, coins, units})
	}
	events := EventsFromSpend(txHash, at, listings, nil, nil, nil, outputs, e.Watch(), proofs)
	repaired := 0
	err = e.DB.WithTx(ctx, func(tx pgx.Tx) error {
		repaired = 0
		policies := map[string]bool{}
		for _, event := range events {
			suffix, sold := strings.CutPrefix(store.String(event, "id"), "sale:")
			if !sold || event["kind"] != "sale" {
				continue
			}
			tag, err := tx.Exec(ctx, `DELETE FROM activity WHERE chain='cardano' AND id=$1 AND kind='unlist'`, "unlist:"+suffix)
			if err != nil || tag.RowsAffected() == 0 {
				if err != nil {
					return err
				}
				continue
			}
			if err = PersistEvent(ctx, tx, event); err != nil {
				return err
			}
			sale := saleFromEvent(txHash, at, event)
			if sale == nil {
				continue
			}
			if err = store.UpsertSale(ctx, tx, sale); err != nil {
				return err
			}
			for _, policy := range store.MarketDocumentPolicies(sale) {
				policies[policy] = true
			}
			repaired++
		}
		for policy := range policies {
			if policy != "" {
				if err := store.RefreshMarketCollection(ctx, tx, policy); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return repaired, nil
}

// RunCNFTSaleRepair makes one pass after startup. It never stops the service:
// a failed pass is logged and the next start continues it.
func RunCNFTSaleRepair(ctx context.Context, e *Engine) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(time.Minute):
	}
	n, err := e.RepairCNFTSales(ctx)
	if err != nil {
		slog.Warn("cnft sale repair stopped", "sales", n, "error", err)
		return
	}
	slog.Info("cnft sale repair finished", "sales", n)
}
