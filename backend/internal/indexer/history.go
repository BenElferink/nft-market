package indexer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/benelferink/nft-market/backend/internal/archive"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/loyalty"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

// A dedicated chain-sync session avoids a new upstream handshake for every
// local query. Every call still proves its freshly read exact cursor; successful
// intersections are never cached. The gate is cancellation-aware for workers
// waiting behind another proof.
type historyProof struct {
	once       sync.Once
	gate       chan struct{}
	session    *provider.Session
	idle       *time.Timer
	generation uint64
	// nativeCheckpoint is the single in-memory proof reusable by the next native
	// discovery pull. Guarded by the gate; see nativeCheckpointProof.
	nativeCheckpoint *nativeCheckpointProof
}

// nativeCheckpointReuseTTL bounds how long a retained proof may be reused.
const nativeCheckpointReuseTTL = 60 * time.Second

// nativeCheckpointProof records that one native discovery pull proved and
// committed exactly this point under this source lease, and that the point lay
// at least provider.ImmutableSlots behind ProvenTip, the independent head of
// that pull's final stability proof. It lives per Engine in memory only, is
// consumed and cleared by the next pull whatever its outcome, and is cleared by
// Close. It never survives a restart.
type nativeCheckpointProof struct {
	LeaseName  string
	LeaseOwner string
	LeaseToken int64
	Network    string
	WatchHash  string
	Height     int64
	Point      provider.Point
	ProvenTip  provider.Point
	ProvenAt   time.Time
}

func (e *Engine) checkpointNow() time.Time {
	if e.checkpointClock != nil {
		return e.checkpointClock()
	}
	return time.Now()
}

// takeNativeCheckpoint consumes the retained proof. The caller holds the gate.
func (e *Engine) takeNativeCheckpoint() *nativeCheckpointProof {
	p := e.historyProof.nativeCheckpoint
	e.historyProof.nativeCheckpoint = nil
	return p
}

// reusable reports whether this proof matches the freshly read checkpoint and
// the current source lease exactly, and is still fresh.
func (p *nativeCheckpointProof) reusable(cp provider.Checkpoint, lease *store.WorkerLease, now time.Time) (provider.CheckpointProof, bool) {
	if p == nil || lease == nil || cp.Point == nil {
		return provider.CheckpointProof{}, false
	}
	age := now.Sub(p.ProvenAt)
	if p.LeaseName != lease.Name || p.LeaseOwner != lease.Owner || p.LeaseToken != lease.Token ||
		p.Network != cp.Network || p.WatchHash != cp.WatchHash || p.Height != cp.Height || p.Point != *cp.Point ||
		age < 0 || age > nativeCheckpointReuseTTL {
		return provider.CheckpointProof{}, false
	}
	return provider.CheckpointProof{Point: p.Point, Height: p.Height, Tip: p.ProvenTip}, true
}

// retainNativeCheckpoint stores the proof for the next discovery pull. It
// never blocks a finished pull: a canceled context simply retains nothing.
func (e *Engine) retainNativeCheckpoint(ctx context.Context, p *nativeCheckpointProof) {
	unlock, err := e.lockHistoryProof(ctx)
	if err != nil {
		return
	}
	defer unlock()
	e.historyProof.nativeCheckpoint = p
}

func (e *Engine) lockHistoryProof(ctx context.Context) (func(), error) {
	e.historyProof.once.Do(func() { e.historyProof.gate = make(chan struct{}, 1) })
	select {
	case e.historyProof.gate <- struct{}{}:
		return func() { <-e.historyProof.gate }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Close releases the dedicated proof connection after Engine work has stopped.
// Run closes it automatically; callers invoking Process directly own its lifetime.
func (e *Engine) Close() {
	e.awaitNativePrefetchDiscard("close")
	unlock, _ := e.lockHistoryProof(context.Background())
	defer unlock()
	e.historyProof.generation++
	e.historyProof.nativeCheckpoint = nil
	e.discardHistoryProof()
}
func (e *Engine) discardHistoryProof() {
	if e.historyProof.idle != nil {
		e.historyProof.idle.Stop()
		e.historyProof.idle = nil
	}
	if e.historyProof.session != nil {
		e.historyProof.session.Close()
		e.historyProof.session = nil
	}
}

// A pull shares capacity with this Engine's exact-point proofs. Retire the
// retained proof before opening a stream, and keep proofs from reopening it
// until the bounded pull closes. The caller releases both socket and gate
// before waiting for database commits; cancellation never consumes a socket.
func (e *Engine) connectHistoryStream(ctx context.Context) (*provider.Session, func(), error) {
	unlock := func() {}
	if e.historyEnabled() {
		var err error
		unlock, err = e.lockHistoryProof(ctx)
		if err != nil {
			return nil, nil, err
		}
		e.historyProof.generation++
		e.discardHistoryProof()
		// Another pull takes the gate: a parked native prefetch can no longer be
		// the next ordinary discovery pull's input.
		e.dropNativePrefetch("ogmios_pull")
	}
	s, err := e.Provider.Connect(provider.WithAdmissionClass(ctx, provider.AdmissionIngestion))
	if err != nil {
		unlock()
		return nil, nil, err
	}
	var once sync.Once
	closeStream := func() {
		once.Do(func() {
			s.Close()
			unlock()
		})
	}
	return s, closeStream, nil
}

// Busy queries reuse one socket, while idle proof sockets release scarce
// managed-provider capacity for fresh network verification and public work.
// A callback already waiting for the gate cannot close a newer proof session.
func (e *Engine) armHistoryProofIdle(delay time.Duration) {
	if e.historyProof.idle != nil {
		e.historyProof.idle.Stop()
		e.historyProof.idle = nil
	}
	if e.historyProof.session == nil {
		return
	}
	e.historyProof.generation++
	generation := e.historyProof.generation
	e.historyProof.idle = time.AfterFunc(delay, func() {
		unlock, _ := e.lockHistoryProof(context.Background())
		defer unlock()
		if e.historyProof.generation == generation {
			e.discardHistoryProof()
		}
	})
}
func (e *Engine) historyQueueReady(ctx context.Context, name string) (bool, error) {
	if !e.historyEnabled() || name == "chain-indexer-discover" {
		return true, nil
	}
	var ready bool
	err := e.DB.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM chain_history_cursor WHERE chain='cardano')`).Scan(&ready)
	return ready, err
}

func (e *Engine) historyEnabled() bool {
	return e.Provider.Config.HistorySource == "ogmios" || e.Provider.Config.HistorySource == "adder"
}
func (e *Engine) historyWatchHash() string {
	return e.historyWatchHashFor(int(e.activeStage.Load()))
}

// ValidateGated rejects a gated registry entry without a stage, which would
// otherwise never be watched.
func ValidateGated(gated []GatedVenue) error {
	for _, v := range gated {
		if v.Stage < 1 || v.Venue == "" || v.Address == "" {
			return fmt.Errorf("gated venue %q needs a venue, address and stage >= 1", v.Address)
		}
	}
	return nil
}

// gatedThrough returns the gated venues of stages 1..stage.
func (e *Engine) gatedThrough(stage int) []Venue {
	out := []Venue{}
	for _, v := range e.Gated {
		if v.Stage >= 1 && v.Stage <= stage {
			out = append(out, Venue{v.Venue, v.Address})
		}
	}
	return out
}

// gatedStages is the highest configured stage; stages are 1..gatedStages.
func (e *Engine) gatedStages() int {
	top := 0
	for _, v := range e.Gated {
		top = max(top, v.Stage)
	}
	return top
}

// historyWatchHashFor is the fingerprint of the base watch set plus gated
// stages 1..stage (0 is the base set). Retention changes invalidate old
// coverage: an installed cursor cannot authenticate references, ordinals or
// body signers acquired after this version. Gated venues are covered only
// through their stage's activation.
func (e *Engine) historyWatchHashFor(stage int) string {
	keys := []string{e.Provider.Config.Public.Network, "historical-references-and-body-signers-v2"}
	venues := append(append([]Venue{}, e.Venues...), e.gatedThrough(stage)...)
	if r := e.Provider.Config.Public.Release; r != nil {
		for _, name := range []string{"ask", "bid", "registry"} {
			venues = append(venues, Venue{"aggro", r.Scripts[name].Address})
		}
	}
	for _, v := range venues {
		keys = append(keys, v.Venue+":"+v.Address)
	}
	sort.Strings(keys)
	sum := sha256.Sum256([]byte(strings.Join(keys, "\n")))
	return hex.EncodeToString(sum[:])
}

// syncWatchActivation adopts the watch set the installed cursor names: the
// base set, or base plus the gated stages activated so far. Any other
// fingerprint is a changed watch set and stays fatal.
func (e *Engine) syncWatchActivation(watch string) bool {
	for stage := 0; stage <= e.gatedStages(); stage++ {
		if watch == e.historyWatchHashFor(stage) {
			e.activeStage.Store(int32(stage))
			return true
		}
	}
	return false
}

// RefreshWatchActivation syncs a long-lived consumer (the API) with the
// installed watch set before it reads Watch().
func (e *Engine) RefreshWatchActivation(ctx context.Context) error {
	if e.DB == nil {
		return nil
	}
	return e.refreshWatchActivation(ctx, e.DB.Pool)
}

// refreshWatchActivation reads the installed cursor's fingerprint. Without a
// cursor (or without history) the base set applies.
func (e *Engine) refreshWatchActivation(ctx context.Context, q store.Querier) error {
	if !e.historyEnabled() || len(e.Gated) == 0 || q == nil {
		return nil
	}
	var watch string
	err := q.QueryRow(ctx, `SELECT watch_hash FROM chain_history_cursor WHERE chain='cardano'`).Scan(&watch)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if !e.syncWatchActivation(watch) {
		return errors.New("history watch set changed; isolated replay required")
	}
	return nil
}
func (e *Engine) historyPoint(ctx context.Context) (provider.Point, error) {
	var p provider.Point
	unlock, err := e.lockHistoryProof(ctx)
	if err != nil {
		return p, err
	}
	e.historyProof.generation++
	if e.historyProof.idle != nil {
		e.historyProof.idle.Stop()
	}
	defer func() {
		e.armHistoryProofIdle(5 * time.Second)
		unlock()
	}()
	var watch string
	err = e.DB.Pool.QueryRow(ctx, `SELECT slot,block_hash,watch_hash FROM chain_history_cursor WHERE chain='cardano'`).Scan(&p.Slot, &p.Hash, &watch)
	if err != nil {
		return p, err
	}
	if !e.syncWatchActivation(watch) {
		e.discardHistoryProof()
		return p, errors.New("history watch set changed; isolated replay required")
	}
	if e.Provider.Remote != nil {
		canonical, err := e.Provider.CanonicalPoint(ctx, p)
		if err != nil {
			return p, err
		}
		if !canonical {
			suspensionErr := loyalty.Suspend(ctx, e.DB, e.Provider.Config.Public.Network)
			return p, errors.Join(errors.New("history point is no longer on the verified chain; isolated replay required"), suspensionErr)
		}
		return p, nil
	}
	if e.historyProof.session == nil {
		e.historyProof.session, err = e.Provider.Connect(ctx)
		if err != nil {
			return p, err
		}
	}
	r, err := e.historyProof.session.Call(ctx, "findIntersection", store.Document{"points": []any{store.Document{"slot": p.Slot, "id": p.Hash}}})
	if err != nil {
		e.discardHistoryProof()
		return p, err
	}
	intersection := mapOf(r["intersection"])
	if store.Number(intersection, "slot") != p.Slot || store.String(intersection, "id") != p.Hash {
		e.discardHistoryProof()
		suspensionErr := loyalty.Suspend(ctx, e.DB, e.Provider.Config.Public.Network)
		return p, errors.Join(errors.New("history point is no longer on the verified chain; isolated replay required"), suspensionErr)
	}
	return p, nil
}

// historyDatumInsertSQL keeps only preimages referenced by retained outputs.
// ON CONFLICT DO UPDATE locks an existing row even when its WHERE is false.
const historyDatumInsertSQL = `INSERT INTO chain_history_datums(hash,cbor) SELECT $1,$2 WHERE EXISTS(SELECT FROM chain_history_outputs WHERE body->>'datum_hash'=$1) ON CONFLICT(hash) DO UPDATE SET cbor=EXCLUDED.cbor WHERE chain_history_datums.cbor IS NULL RETURNING hash`

// lockHistoryDatums takes, in hash order, every existing datum row the pull's
// commit may write, before any block is reduced. The blocks reveal datums in
// ledger order, so writing them one by one would otherwise lock rows in an
// order the archive's datum selection does not share (#273).
func lockHistoryDatums(ctx context.Context, tx pgx.Tx, plans []decodedHistoryBlock) error {
	hashes := []string{}
	for _, plan := range plans {
		for _, t := range plan.transactions {
			for hash := range t.Datums {
				hashes = append(hashes, hash)
			}
		}
	}
	return store.LockDatumRows(ctx, tx, hashes)
}

// Called inside the same lease-fenced commit as the independent history cursor.
// No output, mint, datum or queue item survives a crash without its chain point.
// reduceHistoryBlock applies an already decoded ordered block. Only retained
// dependencies are resolved under the transaction locks; provider and codec work
// has finished before the queue fence is acquired.
func (e *Engine) reduceHistoryBlock(ctx context.Context, tx pgx.Tx, plan decodedHistoryBlock, refreshPolicies map[string]*policyMediaState) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	b, transactions, refs := plan.block, plan.transactions, plan.references
	if err := loyalty.ObserveStable(ctx, tx, e.Provider.Config.Public.Network, b.Slot, b.Hash, plan.successful, plan.failed); err != nil {
		return err
	}
	watch := map[string]bool{}
	for _, v := range e.Watch() {
		watch[v.Address] = true
	}
	knownOutputs := map[string]provider.Match{}
	if len(refs) > 0 {
		sort.Strings(refs)
		rows, err := tx.Query(ctx, `SELECT body FROM chain_history_outputs WHERE outref=ANY($1::text[]) ORDER BY outref FOR UPDATE`, refs)
		if err != nil {
			return err
		}
		for rows.Next() {
			var m provider.Match
			if err = rows.Scan(&m); err != nil {
				rows.Close()
				return err
			}
			knownOutputs[m.UTxO().Ref.String()] = m
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
	}
	changed := map[string]bool{}
	for ordinal, t := range transactions {
		var err error
		relevant := false
		// Reference availability is checked before this transaction's own spends:
		// a reference that overlaps an input would otherwise see Spent != nil.
		for _, ref := range t.References {
			if m, known := knownOutputs[ref.String()]; known && (m.Spent != nil || m.Created == nil || m.Created.Slot > b.Slot) {
				return errors.New("history reference output unavailable at transaction")
			}
		}
		for index, ref := range t.Inputs {
			m, ok := knownOutputs[ref.String()]
			if !ok {
				continue
			}
			if m.Spent != nil {
				return errors.New("history output consumed twice")
			}
			relevant = true
			inputIndex := uint32(index)
			m.Spent = &provider.MatchSpend{Point: provider.Point{Slot: b.Slot, Hash: b.Hash}, TxHash: t.ID, InputIndex: &inputIndex, Redeemer: t.Redeemers[index]}
			knownOutputs[ref.String()] = m
			if _, err = tx.Exec(ctx, `UPDATE chain_history_outputs SET spent_slot=$2,spend_tx=$3,body=$4::jsonb,spent_tx_index=$5 WHERE outref=$1`, ref.String(), b.Slot, t.ID, store.JSON(m), ordinal); err != nil {
				return err
			}
			if watch[m.Address] {
				if _, err = tx.Exec(ctx, `INSERT INTO spent_market_outputs(outref,spend_tx,spent_slot) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, ref.String(), t.ID, b.Slot); err != nil {
					return err
				}
			}
			for unit := range m.Value.Assets {
				if referenceUnit(unit) {
					changed[unit] = true
				}
			}
		}
		for _, m := range t.Outputs {
			units := []string{}
			keep := watch[m.Address] || tokenRiotConfigurationOutput(m, e.Provider.Config.Public.Network) || cnftHistoricalDependencyOutput(m, e.Provider.Config.Public.Network)
			for unit := range m.Value.Assets {
				units = append(units, unit)
				if referenceUnit(unit) {
					keep = true
					changed[unit] = true
				}
			}
			if !keep {
				continue
			}
			relevant = true
			sort.Strings(units)
			if _, err = tx.Exec(ctx, `INSERT INTO chain_history_outputs(outref,transaction_id,output_index,address,created_slot,units,body,created_tx_index) VALUES($1,$2,$3,$4,$5,$6,$7::jsonb,$8)`, m.UTxO().Ref.String(), m.TxHash, m.Index, m.Address, b.Slot, units, store.JSON(m), ordinal); err != nil {
				return err
			}
			knownOutputs[m.UTxO().Ref.String()] = m
		}
		if relevant {
			// Retain only components of transactions selected by the existing
			// history rules. The outbox, projection and cursor share this commit;
			// no complete chain archive is introduced by the native source.
			for _, payload := range b.OriginalEvidence[t.ID] {
				if _, err = store.CaptureEvidence(ctx, tx, payload, archive.Context{Reason: "history", BlockSlot: b.Slot, TransactionID: t.ID, ObservedAt: time.Now()}); err != nil {
					return err
				}
			}
			var bodySignatories any
			var spendingInputs any
			var spendingRedeemers any
			var minted, mintingRedeemers, validity any
			if t.RequiredExtraSignatories != nil {
				bodySignatories = store.JSON(t.RequiredExtraSignatories)
			}
			if t.Successful {
				refs := append([]cardano.Ref{}, t.Inputs...)
				spendingInputs = store.JSON(refs)
				spendingRedeemers = store.JSON(t.Redeemers)
				minted = store.JSON(historyMintStrings(t.Mints))
				mintingRedeemers = store.JSON(t.MintingRedeemers)
				validity = store.JSON(t.ValidityInterval)
			}
			if _, err = tx.Exec(ctx, `INSERT INTO chain_history_transactions(transaction_id,slot,outputs,reference_inputs,transaction_index,spends_inputs,required_extra_signatories,spending_inputs,spending_redeemers,transaction_mint,minting_redeemers,validity_interval,transaction_fee) VALUES($1,$2,$3::jsonb,$4::jsonb,$5,$6,$7::jsonb,$8::jsonb,$9::jsonb,$10::jsonb,$11::jsonb,$12::jsonb,$13)`, t.ID, b.Slot, store.JSON(t.Outputs), store.JSON(t.References), ordinal, t.Successful, bodySignatories, spendingInputs, spendingRedeemers, minted, mintingRedeemers, validity, t.Fee); err != nil {
				return err
			}
		}
		// A later, otherwise unrelated transaction can reveal a datum used by
		// an earlier watched output. Keep only preimages referenced by retained
		// outputs, then wake their pending market repairs with this block commit.
		for hash, datum := range t.Datums {
			if err = validateHistoryDatum(hash, datum); err != nil {
				return err
			}
			var inserted string
			// lockHistoryDatums already holds every existing row this can lock.
			err = tx.QueryRow(ctx, historyDatumInsertSQL, hash, datum).Scan(&inserted)
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			if err = wakeMarketDatumJobs(ctx, tx, inserted); err != nil {
				return err
			}
			if err = enqueueDatumMetadata(ctx, tx, Work{TxHash: inserted}); err != nil {
				return err
			}
		}
		// Verify one immutable script per minted policy. Persist display facts in
		// the same fenced commit, without retaining every mint transaction.
		mintPolicies := make(map[string]bool)
		for unit := range t.Mints {
			mintPolicies[unit[:56]] = true
		}
		for policy, wire := range t.PolicyScripts {
			if !mintPolicies[policy] {
				continue
			}
			if status := policyStatus(policy, wire, e.Provider.Config.Public.Network, time.Now()); status != nil {
				if err := store.EnsureCollection(ctx, tx, policy); err != nil {
					return err
				}
				if err := savePolicyStatus(ctx, tx, policy, status); err != nil {
					return err
				}
			}
		}
		units := []string{}
		for unit := range t.Mints {
			units = append(units, unit)
		}
		sort.Strings(units)
		for _, unit := range units {
			if err = store.EnsureCollection(ctx, tx, unit[:56]); err != nil {
				return err
			}
			result, updateErr := tx.Exec(ctx, `UPDATE chain_history_assets SET quantity=quantity+$2::numeric,updated_slot=$3 WHERE unit=$1`, unit, t.Mints[unit].String(), b.Slot)
			if updateErr != nil {
				return updateErr
			}
			if result.RowsAffected() == 0 {
				if t.Mints[unit].Sign() < 0 {
					return errors.New("burn precedes complete mint history")
				}
				if _, err = tx.Exec(ctx, `INSERT INTO chain_history_assets(unit,policy_id,quantity,first_slot,updated_slot) VALUES($1,$2,$3::numeric,$4,$4)`, unit, unit[:56], t.Mints[unit].String(), b.Slot); err != nil {
					return err
				}
			}
			if t.Mints[unit].Sign() > 0 {
				if err = e.mergeHistoryMetadata(ctx, tx, unit, historyMintMetadata(t, unit), b.Slot, ordinal); err != nil {
					return err
				}
			}
			changed[unit] = true
		}
	}
	// Refresh exact supply/metadata in the same transaction. No current-provider
	// supply can overwrite a historical chain prefix or resurrect a burned NFT.
	units := []string{}
	for unit := range changed {
		units = append(units, unit)
	}
	sort.Strings(units)
	projectUnits := make([]string, 0, len(units))
	for _, unit := range units {
		projectUnits = append(projectUnits, unit)
		if referenceUnit(unit) {
			suffix := unit[64:]
			for _, label := range []string{"000de140", "0014df10", "001bc280"} {
				projectUnits = append(projectUnits, unit[:56]+label+suffix)
			}
		}
	}
	// Policies whose latest-mint media was skipped earlier in this pull are
	// brought up to date before a block that could change the answer mutates
	// assets. The policy row is already locked, so the pre-check is race-free.
	if refreshPolicies != nil {
		if err := e.flushPendingMedia(ctx, tx, refreshPolicies, projectUnits); err != nil {
			return err
		}
	}
	policies := map[string]bool{}
	additive := map[string]bool{}
	for _, unit := range projectUnits {
		result, err := e.projectHistoryAssetResult(ctx, tx, unit)
		if err != nil {
			return err
		}
		policy := unit[:56]
		if _, seen := additive[policy]; !seen {
			additive[policy] = true
		}
		if !result.additive(unit) {
			additive[policy] = false
		}
		policies[policy] = true
	}
	ids := []string{}
	for policy := range policies {
		ids = append(ids, policy)
	}
	sort.Strings(ids)
	for _, policy := range ids {
		if refreshPolicies == nil {
			// Single-block pull: lock the row, keep artwork exact now and defer
			// the whole-collection aggregation like the multi-block path.
			if err := store.EnsureCollection(ctx, tx, policy); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `SELECT policy_id FROM collections WHERE chain='cardano' AND policy_id=$1 FOR UPDATE`, policy); err != nil {
				return err
			}
			if err := store.RefreshLockedCollectionMedia(ctx, tx, policy, true); err != nil {
				return err
			}
			if err := e.scheduleCollectionRefresh(ctx, tx, policy); err != nil {
				return err
			}
			continue
		}
		// Reference-only changes may precede any retained mint for this policy.
		// Ensure the row once per pull before relying on its transaction lock.
		state := refreshPolicies[policy]
		if state == nil {
			if err := store.EnsureCollection(ctx, tx, policy); err != nil {
				return err
			}
			// Read artwork only after any concurrent owner update commits.
			// This lock remains held for later blocks and final aggregation.
			if _, err := tx.Exec(ctx, `SELECT policy_id FROM collections WHERE chain='cardano' AND policy_id=$1 FOR UPDATE`, policy); err != nil {
				return err
			}
			state = &policyMediaState{}
			refreshPolicies[policy] = state
		}
		// Across blocks that only add new, non-/media/ rows the candidate set
		// only grows, so the latest-mint choice composes: evaluating once after
		// the last such block gives the per-block result. The first evaluation
		// still runs so a /media/ artwork frozen by it is observed exactly; the
		// final RefreshLockedCollection applies the same media expression.
		if state.evaluated && additive[policy] {
			state.pending = true
			continue
		}
		if err := refreshPolicyMedia(ctx, tx, policy, state); err != nil {
			return err
		}
	}
	return nil
}

// policyMediaState tracks one policy's latest-mint media across a multi-block pull.
type policyMediaState struct {
	evaluated    bool // an evaluation ran, so the policy row is locked and media is exact as of then
	pending      bool // additive blocks since the last evaluation were skipped
	mediaQueries int  // executions of the media statement, for tracing and tests
}

func countMediaQueries(policies map[string]*policyMediaState) int {
	total := 0
	for _, state := range policies {
		total += state.mediaQueries
	}
	return total
}

// refreshPolicyMedia applies the latest-mint artwork rule to the locked policy row.
// RefreshCollection retains the previous image when all imaged assets
// disappear. That per-block fallback is preserved without repeating totals.
func refreshPolicyMedia(ctx context.Context, tx pgx.Tx, policy string, state *policyMediaState) error {
	state.mediaQueries++
	state.evaluated, state.pending = true, false
	return store.RefreshLockedCollectionMedia(ctx, tx, policy, true)
}

// flushPendingMedia evaluates pending policies that this block would change in
// a non-additive way, observing the state after the previous block.
func (e *Engine) flushPendingMedia(ctx context.Context, tx pgx.Tx, states map[string]*policyMediaState, units []string) error {
	byPolicy := map[string][]string{}
	for _, unit := range units {
		if state := states[unit[:56]]; state != nil && state.pending {
			byPolicy[unit[:56]] = append(byPolicy[unit[:56]], unit)
		}
	}
	if len(byPolicy) == 0 {
		return nil
	}
	all := []string{}
	for _, list := range byPolicy {
		all = append(all, list...)
	}
	existing := map[string]bool{}
	rows, err := tx.Query(ctx, `SELECT unit FROM assets WHERE chain='cardano' AND unit=ANY($1)`, all)
	if err != nil {
		return err
	}
	for rows.Next() {
		var unit string
		if err = rows.Scan(&unit); err != nil {
			rows.Close()
			return err
		}
		existing[unit] = true
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	policies := make([]string, 0, len(byPolicy))
	for policy := range byPolicy {
		policies = append(policies, policy)
	}
	sort.Strings(policies)
	for _, policy := range policies {
		additive := true
		for _, unit := range byPolicy[policy] {
			if referenceUnit(unit) || existing[unit] {
				additive = false
				break
			}
			metadata, err := e.historyAssetDocument(ctx, tx, unit)
			if err != nil {
				return err
			}
			if metadata == nil || store.String(metadata, "quantity") == "0" || mediaImage(metadata) {
				additive = false
				break
			}
		}
		if !additive {
			if err = refreshPolicyMedia(ctx, tx, policy, states[policy]); err != nil {
				return err
			}
		}
	}
	return nil
}

func mediaImage(metadata store.Document) bool {
	image, _ := metadata["image"].(string)
	return strings.Contains(image, "/media/")
}

// assetProjection reports what one projectHistoryAsset call did to assets.
type assetProjection struct{ inserted, media bool }

// additive reports whether the write can only add a non-/media/ candidate for
// the latest-mint artwork choice.
func (a assetProjection) additive(unit string) bool {
	return a.inserted && !a.media && !referenceUnit(unit)
}

// refreshHistoryCollections finishes each discovery policy once after its final
// visible state. A policy with skipped additive blocks gets its artwork brought
// up to date here (policies that evaluated on their last block are already
// exact), so logo, banner, latestMintImage and latestMintUnit are current at
// commit; the whole-collection aggregation is deferred to a debounced
// collection-refresh job.
func (e *Engine) refreshHistoryCollections(ctx context.Context, tx pgx.Tx, policies map[string]*policyMediaState) error {
	for _, policy := range sortedPolicies(policies) {
		if state := policies[policy]; state.pending {
			if err := refreshPolicyMedia(ctx, tx, policy, state); err != nil {
				return err
			}
		}
		if err := e.scheduleCollectionRefresh(ctx, tx, policy); err != nil {
			return err
		}
	}
	return nil
}

// refreshLockedPolicyArtwork keeps artwork exact in the commit of a path that
// did not evaluate it (datum-metadata repair, retained per-asset receipts) and
// then defers the aggregation. Those paths never cleared assets_complete, so it
// is left alone. The collection row must be locked by the caller.
func (e *Engine) refreshLockedPolicyArtwork(ctx context.Context, tx pgx.Tx, policy string) error {
	if err := store.RefreshLockedCollectionMedia(ctx, tx, policy, false); err != nil {
		return err
	}
	return e.scheduleCollectionRefresh(ctx, tx, policy)
}
func referenceUnit(unit string) bool { return len(unit) >= 64 && unit[56:64] == "000643b0" }

func (e *Engine) historyAssetDocument(ctx context.Context, q store.Querier, unit string) (store.Document, error) {
	var quantity string
	var first int64
	var metadata store.Document
	err := q.QueryRow(ctx, `SELECT quantity::text,first_slot,metadata FROM chain_history_assets WHERE unit=$1`, unit).Scan(&quantity, &first, store.ScanDocument(&metadata))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if quantity == "0" {
		return nil, nil
	}
	name := unit[56:]
	if referenceUnit(unit) || strings.HasPrefix(name, "000de140") || strings.HasPrefix(name, "0014df10") || strings.HasPrefix(name, "001bc280") {
		ref := unit[:56] + "000643b0" + unit[64:]
		rows, err := q.Query(ctx, `SELECT body FROM chain_history_outputs WHERE spent_slot IS NULL AND units @> ARRAY[$1]::text[] LIMIT 2`, ref)
		if err != nil {
			return nil, err
		}
		refs := []provider.Match{}
		for rows.Next() {
			var m provider.Match
			if err = rows.Scan(&m); err != nil {
				rows.Close()
				return nil, err
			}
			refs = append(refs, m)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
		if len(refs) == 1 && refs[0].UTxO().Quantity(ref).String() == "1" {
			datum := refs[0].Datum
			if datum == nil && refs[0].DatumHash != "" {
				var cbor string
				if err = q.QueryRow(ctx, `SELECT cbor FROM chain_history_datums WHERE hash=$1`, refs[0].DatumHash).Scan(&cbor); err == nil {
					datum = cbor
				} else if !errors.Is(err, pgx.ErrNoRows) {
					return nil, err
				}
			}
			interpreted, supported := cip68Metadata(datum, unit)
			if supported {
				// A valid reference update can repair earlier unsupported metadata.
				delete(metadata, "complete")
				metadata = MergeMetadata(interpreted, metadata)
			} else {
				metadata["complete"] = false
			}
		} else {
			metadata["complete"] = false
		}
	}
	var gated bool
	if err = q.QueryRow(ctx, `SELECT EXISTS(SELECT FROM chain_metadata_repair WHERE chain='cardano' AND state='scanning')`).Scan(&gated); err != nil {
		return nil, err
	}
	complete := metadata["complete"] != false && !gated
	metadata["unit"], metadata["policyId"], metadata["assetName"], metadata["quantity"] = unit, unit[:56], name, quantity
	metadata["chain"], metadata["complete"], metadata["createdAtSlot"], metadata["fetchedAt"] = "cardano", complete, first, time.Now().UnixMilli()
	if store.String(metadata, "name") == "" {
		metadata["name"] = cardano.DisplayName(name, unit[:8])
	}
	if quantity == "1" {
		delete(metadata, "decimals")
	}
	if metadata["image"] == nil {
		metadata["image"] = ""
	}
	canonicalizeAssetMedia(metadata)
	return metadata, nil
}

func (e *Engine) projectHistoryAsset(ctx context.Context, q store.Querier, unit string) error {
	_, err := e.projectHistoryAssetResult(ctx, q, unit)
	return err
}

func (e *Engine) projectHistoryAssetResult(ctx context.Context, q store.Querier, unit string) (assetProjection, error) {
	var result assetProjection
	metadata, err := e.historyAssetDocument(ctx, q, unit)
	if err != nil {
		return result, err
	}
	if metadata == nil {
		// A missing ledger row is not a proof of zero supply.
		var burned bool
		if err = q.QueryRow(ctx, `SELECT EXISTS(SELECT FROM chain_history_assets WHERE unit=$1 AND quantity=0)`, unit).Scan(&burned); err != nil {
			return result, err
		}
		if !burned {
			return result, nil
		}
		if _, err = q.Exec(ctx, `DELETE FROM assets WHERE chain='cardano' AND unit=$1`, unit); err != nil {
			return result, err
		}
		return result, e.resolveHistoryAssetFailure(ctx, q, unit)
	}
	result.inserted, err = store.UpsertAssetInserted(ctx, q, metadata)
	if err != nil {
		return result, err
	}
	result.media = mediaImage(metadata)
	if metadata["complete"] == true {
		return result, e.resolveHistoryAssetFailure(ctx, q, unit)
	}
	return result, nil
}

func (e *Engine) historyCursor(ctx context.Context) (height, slot int64, hash string, err error) {
	return e.historyCursorFrom(ctx, e.DB.Pool)
}

// rowQuerier is satisfied by the pool and by a transaction.
type rowQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func (e *Engine) historyCursorFrom(ctx context.Context, q rowQuerier) (height, slot int64, hash string, err error) {
	height = -1
	var watch string
	err = q.QueryRow(ctx, `SELECT height,slot,block_hash,watch_hash FROM chain_history_cursor WHERE chain='cardano'`).Scan(&height, &slot, &hash, &watch)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
		return
	}
	if err == nil && !e.syncWatchActivation(watch) {
		err = fmt.Errorf("history watch set changed; isolated replay required")
	}
	return
}

// HistoryPoint proves the retained stable cursor is still on the canonical
// chain before external consumers rely on its accounting watermark.
func (e *Engine) HistoryPoint(ctx context.Context) (provider.Point, error) {
	if !e.historyEnabled() {
		return provider.Point{}, errors.New("stable history is disabled")
	}
	return e.historyPoint(ctx)
}
