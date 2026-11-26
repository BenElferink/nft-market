package indexer

import (
	"context"
	"errors"
	"time"

	"github.com/benelferink/nft-market/backend/internal/evidence"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
)

func (e *Engine) sourceCheckpoint(ctx context.Context, j *queue.Job, height, slot int64, hash string) (provider.Checkpoint, error) {
	return e.sourceCheckpointFrom(ctx, e.DB.Pool, j, height, slot, hash)
}

func (e *Engine) sourceCheckpointFrom(ctx context.Context, q rowQuerier, j *queue.Job, height, slot int64, hash string) (provider.Checkpoint, error) {
	cp := provider.Checkpoint{Network: e.Provider.Config.Public.Network, WatchHash: e.historyWatchHash(), SchemaVersion: evidence.SchemaVersion, Height: height, Fence: provider.Fence{JobID: j.ID, Token: j.Token}}
	if height >= 0 {
		cp.Point = &provider.Point{Slot: slot, Hash: hash}
	}
	if e.historyEnabled() {
		if err := q.QueryRow(ctx, `SELECT COALESCE((SELECT covered_slot FROM chain_history_cursor WHERE chain='cardano'),0)`).Scan(&cp.CoveredSlot); err != nil {
			return cp, err
		}
	}
	return cp, nil
}

// Pulls close every upstream connection and admission lease before returning
// to SQL. The retained handle can only acknowledge the eventual durable commit.
func (e *Engine) pullChainSource(ctx context.Context, cp provider.Checkpoint, blocks []Block) (historyPull, provider.ChainStream, error) {
	return e.pullChainSourceBounded(ctx, cp, blocks, nativeDiscoveryUnits, nil)
}

// Metadata replay uses its own durable checkpoint and frozen endpoint. Ordinary
// discovery retains the same limits and behavior through the wrapper above.
func (e *Engine) pullChainSourceBounded(ctx context.Context, cp provider.Checkpoint, blocks []Block, unitLimit int, target *Block) (historyPull, provider.ChainStream, error) {
	return e.pullChainSourceTraced(ctx, cp, blocks, unitLimit, target, newHistoryPullTrace("native"), false)
}

// reuseProof is true only for ordinary discovery. Whatever the caller passes,
// the retained checkpoint proof is consumed and cleared here, so no later pull
// can reuse it after an intervening pull, error, fallback or metadata repair.
// The same holds for a parked native prefetch: every pull takes the slot, and
// only ordinary discovery may consume it, under the gate and only together
// with a reusable retained proof of the prefetch's exact start point.
func (e *Engine) pullChainSourceTraced(ctx context.Context, cp provider.Checkpoint, blocks []Block, unitLimit int, target *Block, tr *historyPullTrace, reuseProof bool) (historyPull, provider.ChainStream, error) {
	unlock, err := e.lockHistoryProof(ctx)
	if err != nil {
		return historyPull{}, nil, err
	}
	defer unlock()
	e.historyProof.generation++
	e.discardHistoryProof()
	retained := e.takeNativeCheckpoint()
	tr.checkpointProof = "proved"
	var s provider.ChainStream
	var pull historyPull
	proof, reusable := retained.reusable(cp, store.WorkerLeaseFromContext(ctx), e.checkpointNow())
	reusable = reusable && reuseProof
	if pf := e.takeNativePrefetch(); pf != nil {
		var reason string
		pull, s, reason = e.consumeNativePrefetch(ctx, pf, cp, blocks, unitLimit, target, proof, reusable, tr)
		tr.prefetch = reason
	}
	if s == nil {
		releaseTurn, err := e.takeSourceTurn(ctx)
		if err != nil {
			return historyPull{}, nil, err
		}
		if proven, can := e.ChainSource.(provider.ProvenChainSource); can && reusable {
			tr.checkpointProof = "reused"
			s, err = proven.OpenProven(ctx, cp, proof)
		} else {
			s, err = e.ChainSource.Open(ctx, cp)
		}
		tr.open = time.Since(tr.started)
		if err != nil {
			releaseTurn()
			tr.sessionWait = provider.OpenSessionWait(err)
			return historyPull{}, nil, err
		}
		if w, ok := s.(provider.SessionWaiter); ok {
			tr.sessionWait = w.SessionWait()
		}
		streamStart := time.Now()
		var pullErr error
		pull, pullErr = pullNativeHistoryBounded(ctx, s, cp, blocks, unitLimit, target)
		closeErr := s.Close()
		releaseTurn()
		tr.stream = time.Since(streamStart)
		tr.streamSQL = streamSQLTime(s)
		if err = errors.Join(pullErr, closeErr); err != nil {
			return historyPull{}, nil, err
		}
	}
	// A bootstrap, duplicate, Reset or EBB alone is not a new ordinary
	// candidate. In particular it cannot establish an empty covered interval.
	if len(pull.blocks) == 0 || pull.blocks[len(pull.blocks)-1].Height <= cp.Height {
		return historyPull{}, nil, provider.ErrChainSourceYield
	}
	// Ordinary discovery streams its successor while this candidate proves and
	// commits. Nothing from the prefetch is used unless the next pull finds
	// this exact endpoint durable, committed, acknowledged and retained.
	if reuseProof && len(blocks) == 0 && target == nil {
		tr.prefetchNext = e.startNativePrefetch(ctx, cp, pull, s)
	}
	last := pull.blocks[len(pull.blocks)-1]
	stabilityStart := time.Now()
	tip, err := e.Provider.VerifyChainStability(ctx, provider.Point{Slot: last.Slot, Hash: last.Hash})
	tr.stability = time.Since(stabilityStart)
	if err != nil {
		e.dropNativePrefetch("proof_failed")
		return historyPull{}, nil, err
	}
	pull, err = selectStableNative(pull, cp, tip)
	if err != nil {
		e.dropNativePrefetch("proof_failed")
		return historyPull{}, nil, err
	}
	pull.proofTip = tip
	e.observeIndependentTip(tip)
	e.WorkerStatus.observeChainTip(tip)
	return pull, s, nil
}

// retainImmutableCheckpoint records, after a committed and acknowledged native
// discovery pull, that this exact point was proved and is immutable, so the next
// discovery pull under the same source lease may skip its opening proof. It
// retains nothing unless every condition holds; a skipped record only costs the
// next pull one full proof.
func (e *Engine) retainImmutableCheckpoint(ctx context.Context, saved provider.Checkpoint, committed []Block, pull historyPull) {
	lease := store.WorkerLeaseFromContext(ctx)
	if lease == nil || saved.Point == nil || len(committed) == 0 || pull.rolledBack || pull.proofTip.Hash == "" {
		return
	}
	last := committed[len(committed)-1]
	if saved.Height != last.Height || saved.Point.Slot != last.Slot || saved.Point.Hash != last.Hash {
		return
	}
	if saved.Point.Slot > pull.proofTip.Slot-provider.ImmutableSlots {
		return
	}
	e.retainNativeCheckpoint(ctx, &nativeCheckpointProof{
		LeaseName: lease.Name, LeaseOwner: lease.Owner, LeaseToken: lease.Token,
		Network: saved.Network, WatchHash: saved.WatchHash, Height: saved.Height, Point: *saved.Point,
		ProvenTip: pull.proofTip, ProvenAt: e.checkpointNow(),
	})
}

// The endpoint of this contiguous batch has been authenticated against the
// independent node. Only its head bounds confirmations; a source action Tip
// may describe a historical cursor. A real ordinary successor beyond the
// cutoff is required to prove that no intervening blocks were skipped.
func selectStableNative(pull historyPull, cp provider.Checkpoint, tip provider.Point) (historyPull, error) {
	cutoff := tip.Slot - StabilitySlots
	if cutoff < cp.CoveredSlot || cp.Point != nil && cutoff < cp.Point.Slot {
		return historyPull{}, provider.ErrChainSourceEvidence
	}
	for i, b := range pull.blocks {
		if b.Slot > cutoff {
			pull.blocks = pull.blocks[:i]
			pull.atTip, pull.stableThrough, pull.stop = true, cutoff, "stable-tip"
			break
		}
	}
	return pull, nil
}

func pullNativeHistory(ctx context.Context, s provider.ChainStream, cp provider.Checkpoint, blocks []Block, unitLimit int) (historyPull, error) {
	return pullNativeHistoryBounded(ctx, s, cp, blocks, unitLimit, nil)
}

func pullNativeHistoryBounded(ctx context.Context, s provider.ChainStream, cp provider.Checkpoint, blocks []Block, unitLimit int, target *Block) (historyPull, error) {
	progress := chainProgress{Height: cp.Height, Slot: 0}
	if cp.Point != nil {
		progress.Slot, progress.Hash = cp.Point.Slot, cp.Point.Hash
	}
	initial := progress
	pull := historyPull{blocks: blocks, stop: "bound"}
	units := map[string]bool{}
	deadline := time.Now().Add(6 * time.Second)
	responses := 0
	for ; responses < 10000 && len(pull.blocks) < 5000 && time.Now().Before(deadline); responses++ {
		event, err := s.Next(ctx)
		if err != nil {
			// Candidate bytes are not yet stable. The caller closes this source
			// and independently authenticates the retained endpoint before SQL.
			if (errors.Is(err, provider.ErrChainSourceYield) || errors.Is(err, provider.ErrChainSourceUnavailable)) && len(pull.blocks) > 0 && pull.blocks[len(pull.blocks)-1].Height > cp.Height {
				pull.stop = "provider-yield"
				return pull, nil
			}
			return historyPull{}, err
		}
		if event.Tip.Slot <= 0 {
			return historyPull{}, errors.New("missing native chain tip")
		}
		if event.Direction == provider.ChainBackward {
			if event.Block != nil {
				return historyPull{}, provider.ErrChainSourceEvidence
			}
			retained := event.RollbackTo
			if retained == nil && cp.Height < 0 || retained != nil && cp.Point != nil && *retained == *cp.Point {
				// The normal stream start is a Reset to the intersection point with
				// nothing buffered. A Reset after anything is buffered (including a
				// bootstrap block) or after advancing is treated as an in-pull
				// rollback, so its point is not reused.
				if len(pull.blocks) > 0 || progress != initial {
					pull.rolledBack = true
				}
				pull.blocks = nil
				progress = initial
				units = map[string]bool{}
				pull.bytes = 0
				continue
			}
			found := -1
			if retained != nil {
				for i, b := range pull.blocks {
					if b.Slot == retained.Slot && b.Hash == retained.Hash {
						found = i
						break
					}
				}
			}
			if found < 0 {
				return historyPull{}, errHistoryRollback
			}
			pull.rolledBack = true
			pull.blocks = pull.blocks[:found+1]
			last := pull.blocks[found]
			progress = chainProgress{Height: last.Height, Slot: last.Slot, Hash: last.Hash}
			units = map[string]bool{}
			for _, b := range pull.blocks {
				m, err := MintUnits(b)
				if err != nil {
					return historyPull{}, err
				}
				for unit := range m {
					units[unit] = true
				}
			}
			continue
		}
		if event.Direction != provider.ChainForward || event.Block == nil {
			return historyPull{}, provider.ErrChainSourceEvidence
		}
		b, err := DecodeOriginalBlock(*event.Block, cp.Network)
		if err != nil {
			return historyPull{}, err
		}
		if cp.Point != nil && len(pull.blocks) == 0 && b.Height == cp.Height && b.Slot == cp.Point.Slot && b.Hash == cp.Point.Hash {
			continue
		}
		if !b.EpochBoundary && (cp.Point != nil || cp.CoveredSlot > 0) && b.Slot <= cp.CoveredSlot {
			return historyPull{}, provider.ErrChainCheckpointContradiction
		}
		if err = progress.accept(b); err != nil {
			return historyPull{}, err
		}
		if b.EpochBoundary {
			continue
		}
		if target != nil && (b.Height > target.Height || b.Slot > target.Slot || b.Height == target.Height && (b.Slot != target.Slot || b.Hash != target.Hash)) {
			return historyPull{}, provider.ErrChainSourceEvidence
		}
		if pull.bytes+len(event.Block.Original.CBOR) > HistoryPullBytes && len(pull.blocks) > 0 {
			pull.stop = "bytes"
			return pull, nil
		}
		pull.bytes += len(event.Block.Original.CBOR)
		pull.blocks = append(pull.blocks, b)
		m, err := MintUnits(b)
		if err != nil {
			return historyPull{}, err
		}
		for unit := range m {
			units[unit] = true
		}
		if target != nil && b.Height == target.Height {
			pull.stop = "target"
			return pull, nil
		}
		if len(units) >= unitLimit {
			pull.stop = "mint-units"
			return pull, nil
		}
	}
	switch {
	case responses >= 10000:
		pull.stop = "responses"
	case len(pull.blocks) >= 5000:
		pull.stop = "blocks"
	default:
		pull.stop = "deadline"
	}
	return pull, nil
}

func (e *Engine) pullOgmiosHistory(ctx context.Context, height, slot int64, hash string, bootstrap *Block, tr *historyPullTrace) (historyPull, error) {
	s, closeStream, err := e.connectHistoryStream(ctx)
	if err != nil {
		return historyPull{}, err
	}
	defer closeStream()
	var point any = "origin"
	if height >= 0 {
		point = store.Document{"slot": slot, "id": hash}
	}
	r, err := s.Call(ctx, "findIntersection", store.Document{"points": []any{point}})
	if err != nil {
		return historyPull{}, err
	}
	if r["intersection"] == nil {
		return historyPull{}, errors.New("saved chain intersection is unavailable")
	}
	if height >= 0 {
		p := mapOf(r["intersection"])
		if store.Number(p, "slot") != slot || store.String(p, "id") != hash {
			return historyPull{}, errors.New("saved chain intersection changed")
		}
	} else if r["intersection"] != "origin" {
		return historyPull{}, errors.New("origin intersection changed")
	}
	blocks := []Block{}
	if bootstrap != nil {
		blocks = append(blocks, *bootstrap)
	}
	tr.open = time.Since(tr.started)
	streamStart := time.Now()
	pull, err := pullHistoryBlocks(ctx, s, height, slot, hash, blocks, discoveryUnits)
	tr.stream = time.Since(streamStart)
	return pull, err
}
