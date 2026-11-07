package indexer

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
	"math/big"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func (e *Engine) policyWindow(ctx context.Context, j *queue.Job, w Work) error {
	if e.historyEnabled() {
		return e.historyPolicyWindow(ctx, j, w)
	}
	if !cardano.Policy.MatchString(w.Policy) {
		return errors.New("invalid policy work")
	}
	collection, err := e.DB.Collection(ctx, w.Policy)
	if err != nil {
		return err
	}
	if collection == nil {
		return errors.New("missing collection")
	}
	epoch := store.Number(collection, "catalogEpoch")
	if w.Epoch != 0 && w.Epoch != epoch {
		return e.Queue.Commit(ctx, j, func(pgx.Tx) error { return nil })
	}
	if mapOf(collection["catalogWindow"]) != nil {
		return e.Queue.Commit(ctx, j, func(pgx.Tx) error { return nil })
	}
	snapshotCursor := store.Number(collection, "catalogCursorSlot")
	start := max(1, snapshotCursor)
	if w.Start > 0 {
		start = w.Start
	}
	tip, err := e.Provider.Tip(ctx)
	if err != nil {
		return err
	}
	point, err := e.Provider.IndexedPoint(ctx, []string{w.Policy + ".*"})
	if err != nil {
		return err
	}
	indexed := point.Slot
	end := min(start+WindowSpan, tip-StabilitySlots, indexed)
	if w.End > start {
		end = min(end, w.End)
	}
	if end <= start {
		if indexed < tip-StabilitySlots {
			return provider.ErrIndexBehind
		}
		live, err := e.livePolicyUnits(ctx, w.Policy, point)
		if err != nil {
			return err
		}
		lock := e.nativePolicyLock(ctx, w.Policy, tip)
		return e.Queue.Commit(ctx, j, func(tx pgx.Tx) error {
			current, err := policySnapshotCurrent(ctx, tx, w.Policy, epoch, snapshotCursor)
			if err != nil {
				return err
			}
			if !current {
				return nil
			}
			if _, err := tx.Exec(ctx, `DELETE FROM assets WHERE chain='cardano' AND policy_id=$1 AND NOT(unit=ANY($2::text[]))`, w.Policy, live); err != nil {
				return err
			}
			if lock != nil {
				if _, err := tx.Exec(ctx, `UPDATE collections SET policy_locked=$2,body=body||jsonb_build_object('policyLocked',$2::boolean) WHERE chain='cardano' AND policy_id=$1`, w.Policy, *lock); err != nil {
					return err
				}
			}
			if err := store.RefreshCollection(ctx, tx, w.Policy); err != nil {
				return err
			}
			result, err := tx.Exec(ctx, `UPDATE collections SET assets_complete=true,last_synced_at=$3,sync_status=CASE WHEN body->>'marketSyncStatus' IN ('queued','processing') THEN 'processing' ELSE NULL END,body=(body-ARRAY['syncStatus','catalogWindow'])||jsonb_build_object('assetsComplete',true,'lastSyncedAt',$3::text)||CASE WHEN body->>'marketSyncStatus' IN ('queued','processing') THEN '{"syncStatus":"processing"}'::jsonb ELSE '{}'::jsonb END WHERE chain='cardano' AND policy_id=$1 AND COALESCE(catalog_epoch,0)=$2 AND NOT EXISTS(SELECT FROM work_windows WHERE pipeline='chain' AND entity_key=$1 AND epoch=$2 AND completed_at IS NULL) AND NOT EXISTS(SELECT FROM index_sync_failures WHERE chain='cardano' AND policy_id=$1 AND retryable AND resolved_at IS NULL) AND COALESCE(catalog_gap_parked,false)=false`, w.Policy, epoch, time.Now().UTC().Format(time.RFC3339))
			if err != nil {
				return err
			}
			if result.RowsAffected() == 0 {
				return nil
			}
			return e.releasePolicy(ctx, tx, w.Policy)
		})
	}
	var rows []provider.Match
	for {
		rows, err = e.Provider.MatchesThrough(ctx, w.Policy+".*", url.Values{"created_after": {strconv.FormatInt(start, 10)}, "created_before": {strconv.FormatInt(end, 10)}}, end)
		if err == nil {
			break
		}
		if !errors.Is(err, provider.ErrMatchOverflow) {
			return err
		}
		narrow, ok := Narrow(start, end)
		if !ok {
			return e.Queue.Commit(ctx, j, func(tx pgx.Tx) error {
				current, err := policySnapshotCurrent(ctx, tx, w.Policy, epoch, snapshotCursor)
				if err != nil || !current {
					return err
				}
				id := windowID("gap", w.Policy, start, end, epoch)
				body := store.Document{"policyId": w.Policy, "pipeline": "chain", "entityType": "policy_window", "reason": "policy_window_parked", "retryable": true, "window": store.Document{"createdAfter": start, "createdBefore": end}, "epoch": epoch}
				_, err = tx.Exec(ctx, `INSERT INTO index_sync_failures(id,chain,pipeline,entity_type,entity_key,policy_id,retryable,reason,attempts,first_failed_at,last_failed_at,body) VALUES($1,'cardano','chain','policy_window',$1,$2,true,'policy_window_parked',1,$3,$3,$4::jsonb) ON CONFLICT(id) DO UPDATE SET attempts=index_sync_failures.attempts+1,last_failed_at=EXCLUDED.last_failed_at,body=EXCLUDED.body`, id, w.Policy, time.Now().UnixMilli(), store.JSON(body))
				if err != nil {
					return err
				}
				_, err = tx.Exec(ctx, `UPDATE collections SET catalog_gap_parked=true,assets_complete=false,body=body||jsonb_build_object('catalogGapParked',true,'assetsComplete',false) WHERE chain='cardano' AND policy_id=$1 AND COALESCE(catalog_epoch,0)=$2`, w.Policy, epoch)
				if err != nil {
					return err
				}
				return e.releasePolicy(ctx, tx, w.Policy)
			})
		}
		end = narrow
	}
	units := map[string]int64{}
	for _, m := range rows {
		for key := range m.Value.Assets {
			unit := strings.ReplaceAll(key, ".", "")
			if strings.HasPrefix(unit, w.Policy) && cardano.Unit.MatchString(unit) {
				slot := int64(0)
				if m.Created != nil {
					slot = m.Created.Slot
				}
				if units[unit] == 0 || slot < units[unit] {
					units[unit] = slot
				}
			}
		}
	}
	window := windowID("policy", w.Policy, start, end, epoch)
	return e.Queue.Commit(ctx, j, func(tx pgx.Tx) error {
		current, err := policySnapshotCurrent(ctx, tx, w.Policy, epoch, snapshotCursor)
		if err != nil {
			return err
		}
		if !current {
			return nil
		}
		body := Work{Kind: "policy-window", Policy: w.Policy, Epoch: epoch, Start: start, End: end, Window: window, GapID: w.GapID}
		_, err = tx.Exec(ctx, `INSERT INTO work_windows(id,pipeline,entity_key,epoch,start_slot,end_slot,pending,body,completed_at) VALUES($1,'chain',$2,$3,$4,$5,$6,$7::jsonb,CASE WHEN $6=0 THEN now() ELSE NULL END) ON CONFLICT DO NOTHING`, window, w.Policy, epoch, start, end, len(units), store.JSON(body))
		if err != nil {
			return err
		}
		if len(units) == 0 {
			return e.finishPolicyWindow(ctx, tx, body)
		}
		_, err = tx.Exec(ctx, `UPDATE collections SET catalog_window=$2::jsonb,sync_status='processing',body=body||jsonb_build_object('catalogWindow',$2::jsonb,'syncStatus','processing') WHERE chain='cardano' AND policy_id=$1`, w.Policy, store.JSON(store.Document{"id": window, "createdAfter": start, "createdBefore": end, "pending": len(units)}))
		if err != nil {
			return err
		}
		for unit, slot := range units {
			_, err = queue.Enqueue(ctx, tx, "chain-indexer-asset", Work{Kind: "sync-asset", Unit: unit, Policy: w.Policy, Epoch: epoch, Window: window, Item: unit, Slot: slot}, "window:"+window+":"+unit, 0)
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// Provider I/O is optimistic. Both window creation and tip pruning must still
// own the exact cursor snapshot after acquiring the collection lock.
func policySnapshotCurrent(ctx context.Context, tx pgx.Tx, policy string, epoch, cursor int64) (bool, error) {
	var current bool
	err := tx.QueryRow(ctx, `SELECT COALESCE(catalog_epoch,0)=$2 AND COALESCE(catalog_cursor_slot,0)=$3 AND catalog_window IS NULL FROM collections WHERE chain='cardano' AND policy_id=$1 FOR UPDATE`, policy, epoch, cursor).Scan(&current)
	return current, err
}
func (e *Engine) releasePolicy(ctx context.Context, tx pgx.Tx, policy string) error {
	_, err := tx.Exec(ctx, `UPDATE policy_shards SET current_policy=NULL,lease_until=0,idle_until=$2 WHERE chain='cardano' AND current_policy=$1`, policy, time.Now().Add(time.Minute).UnixMilli())
	return err
}
func (e *Engine) finishPolicyWindow(ctx context.Context, tx pgx.Tx, w Work) error {
	result, err := tx.Exec(ctx, `UPDATE collections SET catalog_cursor_slot=GREATEST(COALESCE(catalog_cursor_slot,0),$2),catalog_window=NULL,sync_status=CASE WHEN body->>'marketSyncStatus' IN ('queued','processing') THEN 'processing' ELSE NULL END,body=(body-ARRAY['catalogWindow','syncStatus'])||jsonb_build_object('catalogCursorSlot',GREATEST(COALESCE(catalog_cursor_slot,0),$2))||CASE WHEN body->>'marketSyncStatus' IN ('queued','processing') THEN '{"syncStatus":"processing"}'::jsonb ELSE '{}'::jsonb END WHERE chain='cardano' AND policy_id=$1 AND COALESCE(catalog_epoch,0)=$3`, w.Policy, w.End, w.Epoch)
	if err != nil {
		return err
	}
	if result.RowsAffected() == 0 {
		return nil
	}
	if w.GapID != "" {
		if _, err = tx.Exec(ctx, `UPDATE index_sync_failures SET resolved_at=$2,retryable=false WHERE id=$1`, w.GapID, time.Now().UnixMilli()); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE collections SET catalog_gap_parked=false,body=body||jsonb_build_object('catalogGapParked',false) WHERE policy_id=$1 AND NOT EXISTS(SELECT FROM index_sync_failures WHERE policy_id=$1 AND entity_type='policy_window' AND resolved_at IS NULL AND retryable)`, w.Policy); err != nil {
			return err
		}
	}
	if err = e.releasePolicy(ctx, tx, w.Policy); err != nil {
		return err
	}
	_, err = queue.Enqueue(ctx, tx, "chain-indexer-policy", Work{Kind: "policy-window", Policy: w.Policy, Epoch: w.Epoch}, "policy-next:"+w.Window, 0)
	return err
}
func (e *Engine) syncAsset(ctx context.Context, j *queue.Job, w Work) error {
	if e.historyEnabled() {
		return e.syncHistoryAsset(ctx, j, w)
	}
	if !cardano.Unit.MatchString(w.Unit) || w.Policy != w.Unit[:56] {
		return errors.New("invalid asset work")
	}
	collection, err := e.DB.Collection(ctx, w.Policy)
	if err != nil {
		return err
	}
	if collection == nil {
		return errors.New("missing collection")
	}
	stale := w.Epoch != store.Number(collection, "catalogEpoch")
	var asset store.Document
	if !stale {
		rows, err := e.Provider.ByUnit(ctx, w.Unit)
		if err != nil {
			return err
		}
		quantity := new(big.Int)
		for _, u := range rows {
			quantity.Add(quantity, u.Quantity(w.Unit))
		}
		metadata := store.Document{}
		if len(rows) > 0 {
			ref := w.Unit
			if strings.HasPrefix(w.Unit[56:], "000de140") || strings.HasPrefix(w.Unit[56:], "0014df10") || strings.HasPrefix(w.Unit[56:], "001bc280") {
				ref = w.Unit[:56] + "000643b0" + w.Unit[64:]
			}
			if ref != w.Unit || strings.HasPrefix(w.Unit[56:], "000643b0") {
				refs, err := e.Provider.ByUnit(ctx, ref)
				if err != nil {
					return err
				}
				if len(refs) != 1 || refs[0].Quantity(ref).String() != "1" {
					return errors.New("CIP-68 reference NFT is unavailable or nonunique")
				}
				datum := refs[0].Datum
				if datum == nil && refs[0].DatumHash != "" {
					datum, err = e.Provider.Datum(ctx, refs[0].DatumHash)
					if err != nil {
						return err
					}
				}
				metadata = CIP68(datum, w.Unit)
			}
			var koios []store.Document
			err = e.Provider.Request(ctx, "POST", strings.TrimRight(e.Provider.Config.KoiosURL, "/")+"/asset_info", "", store.Document{"_asset_list": [][]string{{w.Policy, w.Unit[56:]}}}, &koios, 2000000)
			if err == nil && len(koios) > 0 {
				row := koios[0]
				metadata = MergeMetadata(metadata, Metadata(row["cip68_metadata"]))
				metadata = MergeMetadata(metadata, CIP25(row["minting_tx_metadata"], w.Unit))
				if registry := mapOf(row["token_registry_metadata"]); registry != nil {
					metadata = MergeMetadata(metadata, Metadata(registry))
				}
				if total, ok := new(big.Int).SetString(JoinText(row["total_supply"]), 10); ok && total.Sign() >= 0 {
					quantity = total
				}
			}
			if err != nil || (len(metadata) == 0) {
				var bf store.Document
				bfErr := e.Provider.Blockfrost(ctx, "/assets/"+w.Unit, &bf)
				if bfErr == nil {
					metadata = MergeMetadata(metadata, Metadata(bf["onchain_metadata"]))
					metadata = MergeMetadata(metadata, Metadata(bf["metadata"]))
					if total, ok := new(big.Int).SetString(JoinText(bf["quantity"]), 10); ok && total.Sign() >= 0 {
						quantity = total
					}
				} else if err != nil {
					return errors.New("asset metadata providers are unavailable")
				}
			}
		}
		asset = metadata
		asset["unit"] = w.Unit
		asset["policyId"] = w.Policy
		asset["assetName"] = w.Unit[56:]
		asset["quantity"] = quantity.String()
		asset["chain"] = "cardano"
		asset["complete"] = true
		asset["createdAtSlot"] = w.Slot
		asset["fetchedAt"] = time.Now().UnixMilli()
		if store.String(asset, "name") == "" {
			asset["name"] = cardano.DisplayName(w.Unit[56:], w.Policy[:8])
		}
		if quantity.Cmp(big.NewInt(1)) <= 0 {
			delete(asset, "decimals")
		}
		if store.String(asset, "image") == "" {
			asset["image"] = ""
		}
	}
	return e.Queue.Commit(ctx, j, func(tx pgx.Tx) error {
		var current int64
		err := tx.QueryRow(ctx, `SELECT COALESCE(catalog_epoch,0) FROM collections WHERE chain='cardano' AND policy_id=$1 FOR UPDATE`, w.Policy).Scan(&current)
		if err != nil {
			return err
		}
		if !stale && current == w.Epoch {
			if err = store.UpsertAsset(ctx, tx, asset); err != nil {
				return err
			}
			if w.Window == "" {
				if err = store.RefreshCollection(ctx, tx, w.Policy); err != nil {
					return err
				}
			}
			_, err = tx.Exec(ctx, `UPDATE index_sync_failures SET resolved_at=$2,retryable=false WHERE chain='cardano' AND pipeline='chain' AND entity_key=$1`, w.Unit, time.Now().UnixMilli())
			if err != nil {
				return err
			}
		}
		if w.Window != "" {
			finished, err := queue.CompleteWindow(ctx, tx, w.Window, w.Item)
			if err != nil {
				return err
			}
			if finished {
				var raw []byte
				if err = tx.QueryRow(ctx, `SELECT body FROM work_windows WHERE id=$1`, w.Window).Scan(&raw); err != nil {
					return err
				}
				var parent Work
				if err = json.Unmarshal(raw, &parent); err != nil {
					return err
				}
				if current == w.Epoch {
					if err = store.RefreshCollection(ctx, tx, w.Policy); err != nil {
						return err
					}
					if parent.Kind == "policy-window" {
						if err = e.finishPolicyWindow(ctx, tx, parent); err != nil {
							return err
						}

					}
				}
			}
		}
		if stale || current != w.Epoch {
			return nil
		}
		_, err = tx.Exec(ctx, `UPDATE policy_shards SET lease_until=GREATEST(lease_until,$2) WHERE chain='cardano' AND current_policy=$1`, w.Policy, time.Now().Add(3*time.Minute).UnixMilli())
		return err
	})
}

// Partition large live sets by created slot if an upstream response exceeds the
// bound. No partial set is ever used to prune the catalog.
func (e *Engine) livePolicyUnits(ctx context.Context, policy string, point provider.Point) ([]string, error) {
	tip := point.Slot
	seen := map[string]bool{}
	var fetch func(int64, int64) error
	fetch = func(start, end int64) error {
		rows, err := e.Provider.MatchesAt(ctx, policy+".*", url.Values{"unspent": {""}, "created_after": {strconv.FormatInt(start, 10)}, "created_before": {strconv.FormatInt(end, 10)}}, point)
		if err != nil {
			if !errors.Is(err, provider.ErrMatchOverflow) || end-start <= 1 {
				return err
			}
			mid := start + (end-start)/2
			if err = fetch(start, mid); err != nil {
				return err
			}
			return fetch(mid, end)
		}
		for _, m := range rows {
			if m.Spent != nil {
				continue
			}
			for key, n := range m.Value.Assets {
				u := strings.ReplaceAll(key, ".", "")
				if strings.HasPrefix(u, policy) && positiveAmount(string(n)) {
					seen[u] = true
				}
			}
		}
		return nil
	}
	if err := fetch(0, tip); err != nil {
		return nil, err
	}
	out := []string{}
	for unit := range seen {
		out = append(out, unit)
	}
	return out, nil
}

// Optional display evidence only: unavailable or unsupported native scripts
// retain their previous/unknown state and cannot affect history coverage.
func (e *Engine) nativePolicyLock(ctx context.Context, policy string, tip int64) *bool {
	if e.Provider.Config.KoiosURL == "" {
		return nil
	}
	var scripts []store.Document
	if err := e.Provider.Request(ctx, "POST", strings.TrimRight(e.Provider.Config.KoiosURL, "/")+"/script_info", "", store.Document{"_script_hashes": []string{policy}}, &scripts, 2000000); err != nil {
		return nil
	}
	for _, row := range scripts {
		if strings.EqualFold(store.String(row, "script_hash"), policy) {
			if canMint := PolicyCanMint(row["value"], tip); canMint != nil {
				locked := !*canMint
				return &locked
			}
		}
	}
	return nil
}
