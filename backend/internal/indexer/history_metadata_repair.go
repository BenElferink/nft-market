package indexer

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/evidence"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

func historyMintMetadata(t historyTransaction, unit string) store.Document {
	metadata := CIP25(t.Metadata, unit)
	if t.MetadataUnsupported {
		metadata["complete"] = false
	} else if len(metadata) > 0 && metadata["complete"] != false {
		metadata["complete"] = true
	}
	return metadata
}

// Both live ingestion and the old-prefix repair order each display field and
// interpretation verdict independently. Burns and absent metadata do not advance
// a version. A newer partial name cannot prevent recovery of an older image.
func (e *Engine) mergeHistoryMetadata(ctx context.Context, tx pgx.Tx, unit string, incoming store.Document, slot int64, ordinal int) error {
	return e.mergePositionedHistoryMetadata(ctx, tx, unit, incoming, slot, ordinal, false)
}

// Only authenticated old-prefix replay may reinterpret an existing source position.
// Newer field positions always win; snapshots replace a whole field, never merge it.
func (e *Engine) mergePositionedHistoryMetadata(ctx context.Context, tx pgx.Tx, unit string, incoming store.Document, slot int64, ordinal int, reinterpret bool) error {
	if len(incoming) == 0 {
		return nil
	}
	var metadata, positions store.Document
	err := tx.QueryRow(ctx, `SELECT metadata,metadata_positions FROM chain_history_assets WHERE unit=$1 FOR UPDATE`, unit).Scan(store.ScanDocument(&metadata), &positions)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	for key, value := range incoming {
		previous, present := positions[key]
		point := mapOf(previous)
		if present && (store.Number(point, "slot") > slot || (store.Number(point, "slot") == slot && (store.Number(point, "ordinal") > int64(ordinal) || (!reinterpret && store.Number(point, "ordinal") == int64(ordinal))))) {
			continue
		}
		metadata[key] = value
		positions[key] = store.Document{"slot": slot, "ordinal": ordinal}
	}
	_, err = tx.Exec(ctx, `UPDATE chain_history_assets SET metadata=$2::jsonb,metadata_positions=$3::jsonb WHERE unit=$1`, unit, store.JSON(metadata), store.JSON(positions))
	return err
}

type metadataRepair struct {
	TargetHeight, TargetSlot   int64
	TargetHash, Watch          string
	Height, Slot               int64
	Hash, State, ProjectedUnit string
}

// Metadata repair only merges display fields and updates existing assets. It
// does not enqueue the per-asset ledger work that limits Ogmios discovery to 48
// units (native discovery uses nativeDiscoveryUnits).
// Match the final projection page's budget to amortize authenticated handshakes
// in dense mint segments. Whole blocks remain indivisible, so the last block
// may cross this threshold; the byte, block and pull-time caps still apply.
const metadataRepairUnits = 250

func readMetadataRepair(ctx context.Context, q store.Querier, lock bool) (*metadataRepair, error) {
	r := &metadataRepair{}
	sql := `SELECT target_height,target_slot,target_hash,watch_hash,height,slot,block_hash,state,projected_unit FROM chain_metadata_repair WHERE chain='cardano'`
	if lock {
		sql += " FOR UPDATE"
	}
	err := q.QueryRow(ctx, sql).Scan(&r.TargetHeight, &r.TargetSlot, &r.TargetHash, &r.Watch, &r.Height, &r.Slot, &r.Hash, &r.State, &r.ProjectedUnit)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return r, err
}

const metadataRepairLiveSQL = `SELECT EXISTS(SELECT FROM chain_metadata_repair WHERE state<>'complete') AND NOT EXISTS(SELECT FROM queue_failures WHERE queue='chain-indexer-discover' AND payload->>'kind'='chain-metadata-repair' AND resolved_at IS NULL),EXISTS(SELECT FROM ` + liveDiscoverJobsSQL + ` WHERE payload->>'kind'='chain-metadata-repair' AND id::text<>$1)`

func (e *Engine) enqueueMetadataRepair(ctx context.Context, tx pgx.Tx, current string) error {
	if !e.historyEnabled() {
		return nil
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(714903519)"); err != nil {
		return err
	}
	var needed, active bool
	if err := tx.QueryRow(ctx, metadataRepairLiveSQL, current).Scan(&needed, &active); err != nil {
		return err
	}
	// Unresolved and parked receipts must use Queue.Recover's bounded handoff;
	// recurring kicks cannot reset a failed repair to recovery generation zero.
	if !needed || active {
		return nil
	}
	_, err := queue.Enqueue(ctx, tx, "chain-indexer-discover", Work{Kind: "chain-metadata-repair"}, "metadata-repair:"+current, 0)
	return err
}

// Callers serialize scheduling and cursor commits with the discovery fence.
func (e *Engine) metadataRepairPending(ctx context.Context, q store.Querier) (bool, error) {
	if !e.historyEnabled() {
		return false, nil
	}
	var pending bool
	err := q.QueryRow(ctx, `SELECT EXISTS(SELECT FROM chain_metadata_repair WHERE chain='cardano' AND state<>'complete')`).Scan(&pending)
	return pending, err
}

func exactMetadataIntersection(ctx context.Context, s *provider.Session, slot int64, hash string) error {
	r, err := s.Call(ctx, "findIntersection", store.Document{"points": []any{store.Document{"slot": slot, "id": hash}}})
	if err != nil {
		return err
	}
	point := mapOf(r["intersection"])
	if store.Number(point, "slot") != slot || store.String(point, "id") != hash {
		return errors.New("metadata repair intersection changed; operator review required")
	}
	return nil
}
func (e *Engine) validateMetadataRepair(ctx context.Context, q store.Querier, r *metadataRepair) error {
	if r.TargetHeight < 0 || r.TargetSlot < 0 || !cardano.Hash.MatchString(r.TargetHash) || r.Watch != e.historyWatchHash() {
		return errors.New("invalid metadata repair target or watch set")
	}
	var height, slot int64
	var watch string
	if err := q.QueryRow(ctx, `SELECT height,slot,watch_hash FROM chain_history_cursor WHERE chain='cardano'`).Scan(&height, &slot, &watch); err != nil {
		return err
	}
	if height < r.TargetHeight || slot < r.TargetSlot || watch != r.Watch {
		return errors.New("primary history does not cover metadata repair target")
	}
	return nil
}

// Shares the discovery queue's single worker and bounded provider pull rather
// than opening a new concurrent replay pipeline. The immutable target and every
// resume point are authenticated on the same connection before any data writes.
func (e *Engine) repairHistoryMetadata(ctx context.Context, j *queue.Job) error {
	if !e.historyEnabled() {
		return errors.New("metadata repair requires retained chain history")
	}
	saved, err := readMetadataRepair(ctx, e.DB.Pool, false)
	if err != nil {
		return err
	}
	if saved == nil || saved.State == "complete" {
		return e.Queue.Commit(ctx, j, func(pgx.Tx) error { return nil })
	}
	if err = e.validateMetadataRepair(ctx, e.DB.Pool, saved); err != nil {
		return err
	}
	s, closeStream, err := e.connectHistoryStream(ctx)
	if err != nil {
		return err
	}
	defer closeStream()
	if err = exactMetadataIntersection(ctx, s, saved.TargetSlot, saved.TargetHash); err != nil {
		return err
	}
	if saved.State == "projecting" {
		closeStream()
		return e.projectMetadataRepair(ctx, j, saved)
	}
	height, slot, hash := saved.Height, saved.Slot, saved.Hash
	if height < 0 {
		if start := e.mintStart; start != nil && start.Height <= saved.TargetHeight {
			height, slot, hash = start.Height, start.Slot, start.Hash
		}
	}
	if height >= 0 {
		if !cardano.Hash.MatchString(hash) {
			return errors.New("invalid metadata repair resume point")
		}
		if err = exactMetadataIntersection(ctx, s, slot, hash); err != nil {
			return err
		}
	} else {
		r, err := s.Call(ctx, "findIntersection", store.Document{"points": []any{"origin"}})
		if err != nil {
			return err
		}
		if r["intersection"] != "origin" {
			return errors.New("metadata repair origin unavailable")
		}
	}
	var blocks []Block
	var native provider.ChainStream
	var checkpoint provider.Checkpoint
	reached := height == saved.TargetHeight && slot == saved.TargetSlot && hash == saved.TargetHash
	if e.Provider.Config.HistorySource == "adder" && !reached {
		// Release the proof gate/socket before native Open acquires the same
		// capacity. Open still performs its own full qualification/node proof.
		closeStream()
		if e.ChainSource == nil {
			return errors.New("Adder metadata repair source is not configured")
		}
		checkpoint = provider.Checkpoint{Network: e.Provider.Config.Public.Network, WatchHash: saved.Watch, SchemaVersion: evidence.SchemaVersion, Height: height, Fence: provider.Fence{JobID: j.ID, Token: j.Token}}
		if height >= 0 {
			checkpoint.Point = &provider.Point{Slot: slot, Hash: hash}
			checkpoint.CoveredSlot = slot // never the later primary covered_slot
		}
		target := &Block{Height: saved.TargetHeight, Slot: saved.TargetSlot, Hash: saved.TargetHash}
		var pull historyPull
		pull, native, err = e.pullChainSourceBounded(ctx, checkpoint, nil, metadataRepairUnits, target)
		if err != nil {
			return err
		}
		blocks = pull.blocks
		if len(blocks) == 0 {
			return provider.ErrChainSourceYield
		}
		last := blocks[len(blocks)-1]
		reached = last.Height == target.Height && last.Slot == target.Slot && last.Hash == target.Hash
	} else {
		blocks, reached, err = pullMetadataRepair(ctx, s, height, slot, hash, saved)
		if err != nil {
			return err
		}
	}
	// No further chain responses are needed; the checkpoint/lease fences below
	// protect the buffered batch without retaining an unused provider socket.
	closeStream()
	var committed metadataRepair
	err = e.Queue.Commit(ctx, j, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(714903519)"); err != nil {
			return err
		}
		current, err := readMetadataRepair(ctx, tx, true)
		if err != nil {
			return err
		}
		if current == nil || *current != *saved {
			return errors.New("metadata repair checkpoint changed during pull")
		}
		if err = e.validateMetadataRepair(ctx, tx, current); err != nil {
			return err
		}
		changed := map[string]bool{}
		for _, b := range blocks {
			for ordinal, raw := range b.Transactions {
				decoded, err := decodeRepairTransaction(raw, b, e.Provider.Config.Public.Network)
				if err != nil {
					return err
				}
				for unit, quantity := range decoded.Mints {
					if quantity.Sign() <= 0 {
						continue
					}
					metadata := historyMintMetadata(decoded, unit)
					if len(metadata) == 0 {
						continue
					}
					if err = e.mergePositionedHistoryMetadata(ctx, tx, unit, metadata, b.Slot, ordinal, true); err != nil {
						return err
					}
					changed[unit] = true
				}
			}
			current.Height, current.Slot, current.Hash = b.Height, b.Slot, b.Hash
		}
		if reached {
			current.Height, current.Slot, current.Hash = saved.TargetHeight, saved.TargetSlot, saved.TargetHash
			current.State = "projecting"
		}
		if _, err = tx.Exec(ctx, `UPDATE chain_metadata_repair SET height=$1,slot=$2,block_hash=$3,state=$4,updated_at=clock_timestamp() WHERE chain='cardano'`, current.Height, current.Slot, current.Hash, current.State); err != nil {
			return err
		}
		sorted := []string{}
		for unit := range changed {
			sorted = append(sorted, unit)
		}
		sort.Strings(sorted)
		if err = e.updateRepairedAssets(ctx, tx, sorted); err != nil {
			return err
		}
		committed = *current
		return e.enqueueMetadataRepair(ctx, tx, j.ID)
	})
	if err != nil {
		return err
	}
	if native != nil {
		// ACK is local to the closed stream and only follows a successful fenced
		// transaction. Any error leaves the durable repair row authoritative.
		checkpoint.Height, checkpoint.CoveredSlot = committed.Height, committed.Slot
		checkpoint.Point = &provider.Point{Slot: committed.Slot, Hash: committed.Hash}
		return native.Acknowledge(ctx, checkpoint)
	}
	return nil
}

// Both the immutable target and resume were authenticated before this bounded pull.
// Only whole blocks with validated ancestry enter the durable repair checkpoint.
func pullMetadataRepair(ctx context.Context, s historyBlockStream, height, slot int64, hash string, target *metadataRepair) ([]Block, bool, error) {
	progress := chainProgress{Height: height, Slot: slot, Hash: hash}
	blocks := []Block{}
	units := map[string]bool{}
	buffered := 0
	sawForward := false
	reached := height == target.TargetHeight && slot == target.TargetSlot && hash == target.TargetHash
	deadline := time.Now().Add(90 * time.Second)
	if admitted, ok := s.(interface{ AdmissionDeadline() time.Time }); ok {
		if d := admitted.AdmissionDeadline(); !d.IsZero() && d.Add(-500*time.Millisecond).Before(deadline) {
			deadline = d.Add(-500 * time.Millisecond)
		}
	}
	pullCtx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	for responses := 0; !reached && responses < 10000 && len(blocks) < 5000 && time.Now().Before(deadline); responses++ {
		r, size, err := s.CallSized(pullCtx, "nextBlock", store.Document{})
		if err != nil {
			// Only our deliberate earlier deadline yields a fully validated prefix.
			// Admission loss, caller cancellation and arbitrary I/O failures abort.
			if ctx.Err() == nil && pullCtx.Err() == context.DeadlineExceeded && errors.Is(err, context.DeadlineExceeded) && len(blocks) > 0 {
				break
			}
			return nil, false, err
		}
		if store.String(r, "direction") == "backward" {
			p := mapOf(r["point"])
			if !sawForward && ((height < 0 && r["point"] == "origin") || (height >= 0 && store.Number(p, "slot") == slot && store.String(p, "id") == hash)) {
				continue
			}
			return nil, false, errors.New("metadata repair rollback; operator review required")
		}
		if store.String(r, "direction") != "forward" {
			return nil, false, errors.New("invalid metadata repair direction")
		}
		sawForward = true
		b, err := ParseBlock(mapOf(r["block"]))
		if err != nil {
			return nil, false, err
		}
		if err = progress.accept(b); err != nil {
			return nil, false, err
		}
		if b.EpochBoundary {
			continue
		}
		if b.Height > target.TargetHeight || b.Slot > target.TargetSlot {
			return nil, false, errors.New("metadata repair passed its exact target")
		}
		if b.Height == target.TargetHeight && (b.Hash != target.TargetHash || b.Slot != target.TargetSlot) {
			return nil, false, errors.New("metadata repair target hash mismatch")
		}
		if buffered+size > HistoryPullBytes && len(blocks) > 0 {
			break
		}
		buffered += size
		minted, err := MintUnits(b)
		if err != nil {
			return nil, false, err
		}
		for unit := range minted {
			units[unit] = true
		}
		blocks = append(blocks, b)
		reached = b.Height == target.TargetHeight
		if len(units) >= metadataRepairUnits {
			break
		}
	}
	if len(blocks) == 0 && !reached {
		return nil, false, errors.New("metadata repair made no bounded progress")
	}
	return blocks, reached, nil
}

// UPDATE only: retain asset membership, exact quantity, owners, CMS/media,
// collection membership/CMS, outputs, books, sales and the primary cursor. Source
// completeness is independent of the temporary projection gate.
// Lock existing collections before asset updates, then refresh each once per
// bounded page. Missing collections/membership are never created by repair.
func (e *Engine) updateRepairedAssets(ctx context.Context, tx pgx.Tx, units []string) error {
	rows, err := tx.Query(ctx, `SELECT policy_id FROM collections WHERE chain='cardano' AND policy_id IN (SELECT policy_id FROM assets WHERE chain='cardano' AND unit=ANY($1::text[])) ORDER BY policy_id FOR UPDATE`, units)
	if err != nil {
		return err
	}
	policies := []string{}
	for rows.Next() {
		var policy string
		if err = rows.Scan(&policy); err != nil {
			rows.Close()
			return err
		}
		policies = append(policies, policy)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, unit := range units {
		if err = e.updateRepairedAsset(ctx, tx, unit); err != nil {
			return err
		}
	}
	for _, policy := range policies {
		// The global history lock is held: facets go to the refresh job.
		if err = store.RefreshLockedCollectionWithoutFacets(ctx, tx, policy); err != nil {
			return err
		}
		if err = e.scheduleCollectionRefresh(ctx, tx, policy); err != nil {
			return err
		}
	}
	return nil
}

func (e *Engine) updateRepairedAsset(ctx context.Context, tx pgx.Tx, unit string) error {
	d, err := e.historyAssetDocument(ctx, tx, unit)
	if err != nil || d == nil {
		return err
	}
	// The same guard as UpsertAssetInserted: this UPDATE bypasses it (#289).
	store.SwapGatewayMedia(d)
	display := store.Document{}
	for _, key := range []string{"name", "description", "image", "files", "traits", "metadata", "decimals", "complete"} {
		if value, present := d[key]; present {
			display[key] = value
		}
	}
	_, err = tx.Exec(ctx, `UPDATE assets SET name=$2,image=$3,complete=$4,collection_stem=$5,body=(body-ARRAY['name','description','image','files','traits','metadata','decimals','complete'])||$6::jsonb WHERE chain='cardano' AND unit=$1`, unit, d["name"], d["image"], d["complete"], store.AssetStem(store.String(d, "name")), store.JSON(display))
	return err
}
func (e *Engine) projectMetadataRepair(ctx context.Context, j *queue.Job, saved *metadataRepair) error {
	return e.Queue.Commit(ctx, j, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(714903519)"); err != nil {
			return err
		}
		current, err := readMetadataRepair(ctx, tx, true)
		if err != nil {
			return err
		}
		if current == nil || *current != *saved {
			return errors.New("metadata projection checkpoint changed")
		}
		if err = e.validateMetadataRepair(ctx, tx, current); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT unit FROM chain_history_assets WHERE unit>$1 ORDER BY unit LIMIT 251`, current.ProjectedUnit)
		if err != nil {
			return err
		}
		units := []string{}
		for rows.Next() {
			var unit string
			if err = rows.Scan(&unit); err != nil {
				rows.Close()
				return err
			}
			units = append(units, unit)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		more := len(units) > 250
		if more {
			units = units[:250]
		}
		if err = e.updateRepairedAssets(ctx, tx, units); err != nil {
			return err
		}
		if len(units) > 0 {
			current.ProjectedUnit = units[len(units)-1]
		}
		if !more {
			current.State = "complete"
		}
		if _, err = tx.Exec(ctx, `UPDATE chain_metadata_repair SET state=$1,projected_unit=$2,updated_at=clock_timestamp(),completed_at=CASE WHEN $1='complete' THEN clock_timestamp() ELSE NULL END WHERE chain='cardano'`, current.State, current.ProjectedUnit); err != nil {
			return err
		}
		return e.enqueueMetadataRepair(ctx, tx, j.ID)
	})
}

// decodeRepairTransaction names the transaction and block in decode failures,
// as history_projection.go does. The id may be absent from malformed input.
func decodeRepairTransaction(raw store.Document, b Block, network string) (historyTransaction, error) {
	transaction, err := decodeHistoryTransaction(raw, b, network)
	if err != nil {
		id := store.String(raw, "id")
		if !cardano.Hash.MatchString(id) {
			id = "<unknown>"
		}
		return historyTransaction{}, fmt.Errorf("invalid history transaction %s in block %d/%s: %w", id, b.Slot, b.Hash, err)
	}
	return transaction, nil
}
