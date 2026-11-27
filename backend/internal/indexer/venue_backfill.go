package indexer

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"slices"
	"sort"
	"strconv"
	"time"

	"github.com/benelferink/nft-market/backend/internal/archive"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/evidence"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

// The venue backfill (#338) retains history for gated venues over an already
// covered range. It shares the discovery queue's single worker, lease and
// fence with the primary walk, which yields while it is live. Each page is one
// fenced commit carrying the next continuation, so a failure resumes from the
// last committed block. It writes only gated-address outputs, their spends,
// their transactions and referenced datums; rows already retained stay as they
// are. Its final commit checks the observed sale counts and only then moves the
// cursor to the extended watch fingerprint, in the same transaction.
const venueBackfillKind = "venue-backfill"

// venueBackfillUnits bounds native pulls by bytes/blocks/time, not mint units.
const venueBackfillUnits = 1 << 30

// venueBackfillOutageDelay is how long a page waits after the native source
// was unavailable. The wait doesn't spend a retry attempt, so an outage never
// finishes the job and the primary keeps yielding (#338).
const venueBackfillOutageDelay = 45 * time.Second

// sourceOutage marks a backfill pull that failed only because the native
// source was unavailable; the worker defers it instead of failing it.
type sourceOutage struct{ err error }

func (o sourceOutage) Error() string { return o.err.Error() }
func (o sourceOutage) Unwrap() error { return o.err }

// jobRetryDelay reports a dependency failure the worker defers without
// spending an attempt: provider admission, or a venue-backfill source outage.
func jobRetryDelay(err error) (time.Duration, bool) {
	if delay, ok := provider.AdmissionRetryDelay(err); ok {
		return delay, true
	}
	var outage sourceOutage
	if errors.As(err, &outage) {
		return venueBackfillOutageDelay, true
	}
	return 0, false
}

type BackfillPoint struct {
	Height int64  `json:"height"`
	Slot   int64  `json:"slot"`
	Hash   string `json:"hash"`
}

type VenueBackfill struct {
	Venue  string        `json:"venue"`
	Stage  int           `json:"stage"`  // the gated stage this run retains and activates
	Watch  string        `json:"watch"`  // the previous stage's fingerprint at arming
	Target BackfillPoint `json:"target"` // primary cursor at arming; fixed while live
	Resume BackfillPoint `json:"resume"` // last committed block
	// Observed while re-reading; candidates are Buy/Sell spends priced from
	// their source datum. Market projection proves sales after activation.
	Outputs       int64  `json:"outputs"`
	Spends        int64  `json:"spends"`
	Transactions  int64  `json:"transactions"`
	Datums        int64  `json:"datums"`
	Sales         int64  `json:"sales"`
	SalesLovelace string `json:"salesLovelace"`
	// Activation bounds: outside them the cursor keeps the previous stage's fingerprint.
	MinSales    int64  `json:"minSales"`
	MaxSales    int64  `json:"maxSales"`
	MinLovelace string `json:"minLovelace"`
	MaxLovelace string `json:"maxLovelace"`
	State       string `json:"state,omitempty"` // "", "activated" or "held"
	// Addresses is the stage's gated address set at arming. A resumed run must
	// gate the same set, or the rows kept before the halt miss an address.
	Addresses []string `json:"addresses,omitempty"`
	// ResumedFrom is the job whose committed state a resume continued, and
	// ResumedError that job's last error (operator output only).
	ResumedFrom  string `json:"-"`
	ResumedError string `json:"-"`
}

// SpaceBudzBackfillStart is the canonical block before the first transaction
// at either SpaceBudz.io script (a596578f… in block 6352818, 10 Oct 2021).
var SpaceBudzBackfillStart = BackfillPoint{Height: 6352817, Slot: 42297234, Hash: "0ae022816ff764b53e470bdb15f6f23aea7a133448042acdaa3178f99731b0d2"}

// Like historyDatumInsertSQL, but only for preimages a retained gated output
// references: other venues' datum repair stays with the primary walk.
const venueBackfillDatumSQL = `INSERT INTO chain_history_datums(hash,cbor) SELECT $1,$2 WHERE EXISTS(SELECT FROM chain_history_outputs WHERE body->>'datum_hash'=$1 AND address=ANY($3::text[])) ON CONFLICT(hash) DO UPDATE SET cbor=EXCLUDED.cbor WHERE chain_history_datums.cbor IS NULL RETURNING hash`

const venueBackfillLiveSQL = `SELECT EXISTS(SELECT FROM ` + liveDiscoverJobsSQL + ` WHERE payload->>'kind'='` + venueBackfillKind + `' AND id::text<>$1)`

// venueBackfillPending reports a live backfill other than `current`. Callers
// serialize with the discovery fence (advisory lock 714903519).
func venueBackfillPending(ctx context.Context, q store.Querier, current string) (bool, error) {
	var pending bool
	err := q.QueryRow(ctx, venueBackfillLiveSQL, current).Scan(&pending)
	return pending, err
}

func (b *VenueBackfill) validate() error {
	points := []BackfillPoint{b.Target, b.Resume}
	for _, p := range points {
		if p.Height < 0 || p.Slot < 0 || !cardano.Hash.MatchString(p.Hash) {
			return errors.New("invalid venue backfill point")
		}
	}
	lovelace := []string{b.SalesLovelace, b.MinLovelace, b.MaxLovelace}
	for _, n := range lovelace {
		if _, ok := new(big.Int).SetString(n, 10); !ok || !cardano.Decimal.MatchString(n) {
			return errors.New("invalid venue backfill amount")
		}
	}
	if b.Venue != "spacebudz" || b.Stage < 1 || !cardano.Hash.MatchString(b.Watch) || b.Resume.Height > b.Target.Height || b.Resume.Slot > b.Target.Slot || b.MinSales < 0 || b.MaxSales < b.MinSales {
		return errors.New("invalid venue backfill")
	}
	return nil
}

// gatedAddresses are the venue's gated addresses in exactly that stage.
func (e *Engine) gatedAddresses(venue string, stage int) []string {
	out := []string{}
	for _, v := range e.Gated {
		if v.Venue == venue && v.Stage == stage {
			out = append(out, v.Address)
		}
	}
	sort.Strings(out)
	return out
}

// ArmVenueBackfill validates the installed cursor and enqueues the first page.
// The target is the current primary cursor; the primary yields from now on.
func (e *Engine) ArmVenueBackfill(ctx context.Context, b VenueBackfill) (VenueBackfill, error) {
	return e.armVenueBackfill(ctx, b, false)
}

// ResumeVenueBackfill re-arms a halted run of the venue's stage from its last
// committed page, keeping that page's counts, so the bounds apply to the whole
// run. The target is the current primary cursor, so blocks the primary walked
// with the previous stage's watch set since the halt are read again too (#338).
func (e *Engine) ResumeVenueBackfill(ctx context.Context, b VenueBackfill) (VenueBackfill, error) {
	return e.armVenueBackfill(ctx, b, true)
}

// venueBackfillLastSQL picks the furthest page of the venue stage's runs. Each
// page's payload is the state committed by the page before it.
const venueBackfillLastSQL = `SELECT j.id::text,j.payload->'backfill',j.finished_at IS NOT NULL AND NOT EXISTS(SELECT FROM queue_failures f WHERE f.job_id=j.id),COALESCE(j.last_error,'') FROM indexer_jobs j WHERE queue='chain-indexer-discover' AND payload->>'kind'='` + venueBackfillKind + `' AND payload->'backfill'->>'venue'=$1 AND payload->'backfill'->>'stage'=$2 ORDER BY (payload->'backfill'->'resume'->>'height')::bigint DESC,created_at DESC,id DESC LIMIT 1`

const venueBackfillSupersedeSQL = `UPDATE queue_failures SET resolved_at=now() WHERE queue='chain-indexer-discover' AND resolved_at IS NULL AND payload->>'kind'='` + venueBackfillKind + `' AND payload->'backfill'->>'venue'=$1 AND payload->'backfill'->>'stage'=$2`

func (e *Engine) armVenueBackfill(ctx context.Context, b VenueBackfill, resume bool) (VenueBackfill, error) {
	if !e.historyEnabled() || b.Stage < 1 || len(e.gatedAddresses(b.Venue, b.Stage)) == 0 {
		return b, errors.New("venue backfill requires retained history and a gated venue stage")
	}
	err := e.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(714903519)"); err != nil {
			return err
		}
		var watch string
		if err := tx.QueryRow(ctx, `SELECT height,slot,block_hash,watch_hash FROM chain_history_cursor WHERE chain='cardano' FOR UPDATE`).Scan(&b.Target.Height, &b.Target.Slot, &b.Target.Hash, &watch); err != nil {
			return err
		}
		// Stages activate in order: stage N arms only from stages 1..N-1.
		if watch != e.historyWatchHashFor(b.Stage-1) {
			return errors.New("venue backfill requires the watch set of the previous stage")
		}
		if pending, err := e.metadataRepairPending(ctx, tx); err != nil || pending {
			return errors.Join(err, errors.New("finish the metadata repair before a venue backfill"))
		}
		// Before the live check, so a page the queue recovers concurrently is seen
		// live and refused. Earlier runs' failed pages are superseded: the queue must not recover
		// them, or each copy would pause the walk and then fail on the cursor.
		if _, err := tx.Exec(ctx, venueBackfillSupersedeSQL, b.Venue, strconv.Itoa(b.Stage)); err != nil {
			return err
		}
		if pending, err := venueBackfillPending(ctx, tx, ""); err != nil || pending {
			return errors.Join(err, errors.New("a venue backfill is already live"))
		}
		b.SalesLovelace = "0"
		b.Addresses = e.gatedAddresses(b.Venue, b.Stage)
		if resume {
			var last VenueBackfill
			var finishedClean bool
			err := tx.QueryRow(ctx, venueBackfillLastSQL, b.Venue, strconv.Itoa(b.Stage)).Scan(&b.ResumedFrom, &last, &finishedClean, &b.ResumedError)
			if errors.Is(err, pgx.ErrNoRows) || err == nil && last.Venue == "" {
				return errors.New("no committed venue backfill point to resume")
			}
			if err != nil {
				return err
			}
			// A final page that finished cleanly ended its run (held): re-arm instead.
			if finishedClean {
				return errors.New("the last venue backfill run finished; arm a new run instead")
			}
			if last.Venue != b.Venue || last.Stage != b.Stage || last.Watch != watch {
				return errors.New("the last venue backfill was armed on another watch set")
			}
			// Runs armed before addresses were recorded (#338's first stage-1 run)
			// gated the two SpaceBudz.io V1 instances.
			armedWith := last.Addresses
			if len(armedWith) == 0 && b.Venue == "spacebudz" && b.Stage == 1 {
				armedWith = []string{cardano.SpaceBudzLaunchAddress, cardano.SpaceBudzV1Address}
				sort.Strings(armedWith)
			}
			if !slices.Equal(armedWith, b.Addresses) {
				return errors.New("the stage's gated addresses changed since the halted run; arm a new run instead")
			}
			if err := last.validate(); err != nil {
				return err
			}
			b.Resume = last.Resume
			b.Outputs, b.Spends, b.Transactions, b.Datums = last.Outputs, last.Spends, last.Transactions, last.Datums
			b.Sales, b.SalesLovelace = last.Sales, last.SalesLovelace
		}
		if b.Target.Height < b.Resume.Height || b.Target.Slot < b.Resume.Slot {
			return errors.New("venue backfill start is ahead of the history cursor")
		}
		b.Watch, b.State = watch, ""
		if err := b.validate(); err != nil {
			return err
		}
		_, err := queue.Enqueue(ctx, tx, "chain-indexer-discover", Work{Kind: venueBackfillKind, Backfill: &b}, venueBackfillKey(b), 0)
		return err
	})
	return b, err
}

func venueBackfillKey(b VenueBackfill) string {
	return fmt.Sprintf("venue-backfill:%s:%d:%d", b.Venue, b.Target.Height, b.Resume.Height)
}

func (e *Engine) validateVenueBackfillCursor(ctx context.Context, q store.Querier, b *VenueBackfill) error {
	var height, slot int64
	var hash, watch string
	if err := q.QueryRow(ctx, `SELECT height,slot,block_hash,watch_hash FROM chain_history_cursor WHERE chain='cardano'`).Scan(&height, &slot, &hash, &watch); err != nil {
		return err
	}
	if height != b.Target.Height || slot != b.Target.Slot || hash != b.Target.Hash || watch != b.Watch || watch != e.historyWatchHashFor(b.Stage-1) {
		return errors.New("history cursor moved during the venue backfill; operator review required")
	}
	return nil
}

func (e *Engine) venueBackfill(ctx context.Context, j *queue.Job, w Work) error {
	if !e.historyEnabled() || w.Backfill == nil {
		return errors.New("venue backfill requires retained chain history")
	}
	saved := *w.Backfill
	if err := saved.validate(); err != nil {
		return err
	}
	if err := e.validateVenueBackfillCursor(ctx, e.DB.Pool, &saved); err != nil {
		return err
	}
	addresses := e.gatedAddresses(saved.Venue, saved.Stage)
	if len(addresses) == 0 {
		return errors.New("venue backfill has no gated addresses")
	}
	var blocks []Block
	var native provider.ChainStream
	var checkpoint provider.Checkpoint
	reached := saved.Resume == saved.Target
	if !reached {
		s, closeStream, err := e.connectHistoryStream(ctx)
		if err != nil {
			return err
		}
		defer closeStream()
		if err = exactMetadataIntersection(ctx, s, saved.Target.Slot, saved.Target.Hash); err != nil {
			return err
		}
		if err = exactMetadataIntersection(ctx, s, saved.Resume.Slot, saved.Resume.Hash); err != nil {
			return err
		}
		target := &Block{Height: saved.Target.Height, Slot: saved.Target.Slot, Hash: saved.Target.Hash}
		if e.Provider.Config.HistorySource == "adder" {
			closeStream()
			if e.ChainSource == nil {
				return errors.New("Adder venue backfill source is not configured")
			}
			blocks, native, checkpoint, err = e.venueBackfillNativePull(ctx, j, saved, target)
			if err != nil {
				return err
			}
		} else {
			repair := &metadataRepair{TargetHeight: saved.Target.Height, TargetSlot: saved.Target.Slot, TargetHash: saved.Target.Hash}
			blocks, _, err = pullMetadataRepair(ctx, s, saved.Resume.Height, saved.Resume.Slot, saved.Resume.Hash, repair)
			if err != nil {
				return err
			}
		}
		closeStream()
		if len(blocks) == 0 {
			return provider.ErrChainSourceYield
		}
		last := blocks[len(blocks)-1]
		reached = last.Height == target.Height && last.Slot == target.Slot && last.Hash == target.Hash
	}
	return e.commitVenueBackfill(ctx, j, saved, blocks, reached, native, checkpoint)
}

// venueBackfillNativePull reads one page from the native source. An outage
// commits nothing and comes back as sourceOutage, so the page waits and
// retries from the same point.
func (e *Engine) venueBackfillNativePull(ctx context.Context, j *queue.Job, saved VenueBackfill, target *Block) ([]Block, provider.ChainStream, provider.Checkpoint, error) {
	checkpoint := provider.Checkpoint{Network: e.Provider.Config.Public.Network, WatchHash: saved.Watch, SchemaVersion: evidence.SchemaVersion, Height: saved.Resume.Height, Fence: provider.Fence{JobID: j.ID, Token: j.Token}}
	checkpoint.Point = &provider.Point{Slot: saved.Resume.Slot, Hash: saved.Resume.Hash}
	checkpoint.CoveredSlot = saved.Resume.Slot
	pull, native, err := e.pullChainSourceBounded(ctx, checkpoint, nil, venueBackfillUnits, target)
	if errors.Is(err, provider.ErrChainSourceUnavailable) {
		slog.Warn("venue backfill source unavailable; page deferred", "venue", saved.Venue, "stage", saved.Stage, "job", j.ID, "height", saved.Resume.Height, "retry_after_s", int(venueBackfillOutageDelay.Seconds()), "error", err)
		return nil, nil, checkpoint, sourceOutage{err}
	}
	if err != nil {
		return nil, nil, checkpoint, err
	}
	return pull.blocks, native, checkpoint, nil
}

func (e *Engine) commitVenueBackfill(ctx context.Context, j *queue.Job, saved VenueBackfill, blocks []Block, reached bool, native provider.ChainStream, checkpoint provider.Checkpoint) error {
	addresses := e.gatedAddresses(saved.Venue, saved.Stage)
	network := e.Provider.Config.Public.Network
	// Codec work happens before the global discovery fence, as in the primary.
	plans := make([]decodedHistoryBlock, 0, len(blocks))
	for _, b := range blocks {
		plan := decodedHistoryBlock{block: b}
		for _, raw := range b.Transactions {
			t, err := decodeHistoryTransaction(raw, b, network)
			if err != nil {
				return err
			}
			plan.transactions = append(plan.transactions, t)
		}
		plans = append(plans, plan)
	}
	next := saved
	activated := false
	err := e.Queue.Commit(ctx, j, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(714903519)"); err != nil {
			return err
		}
		if err := e.validateVenueBackfillCursor(ctx, tx, &saved); err != nil {
			return err
		}
		next = saved
		hashes := []string{}
		for _, plan := range plans {
			for _, t := range plan.transactions {
				for hash := range t.Datums {
					hashes = append(hashes, hash)
				}
			}
		}
		// The primary's #273 order: existing datum rows locked in hash order first.
		if err := store.LockDatumRows(ctx, tx, hashes); err != nil {
			return err
		}
		for _, plan := range plans {
			b := plan.block
			if b.Height <= next.Resume.Height {
				return errors.New("venue backfill page does not follow its resume point")
			}
			if err := e.reduceVenueBackfillBlock(ctx, tx, plan, addresses, &next); err != nil {
				return err
			}
			next.Resume = BackfillPoint{Height: b.Height, Slot: b.Slot, Hash: b.Hash}
		}
		if !reached {
			_, err := queue.Enqueue(ctx, tx, "chain-indexer-discover", Work{Kind: venueBackfillKind, Backfill: &next}, venueBackfillKey(next), 0)
			return err
		}
		next.Resume = next.Target
		next.State = "held"
		repair, err := e.metadataRepairPending(ctx, tx)
		if err != nil {
			return err
		}
		// A pending repair is bound to the base fingerprint; activating would strand it.
		if next.withinBounds() && !repair {
			tag, err := tx.Exec(ctx, `UPDATE chain_history_cursor SET watch_hash=$1 WHERE chain='cardano' AND watch_hash=$2 AND height=$3 AND slot=$4 AND block_hash=$5`, e.historyWatchHashFor(next.Stage), next.Watch, next.Target.Height, next.Target.Slot, next.Target.Hash)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return errors.New("venue backfill activation lost its cursor")
			}
			next.State, activated = "activated", true
		}
		return e.enqueueDiscover(ctx, tx, "venue-backfill-done:"+j.ID, j.ID)
	})
	if err != nil {
		return err
	}
	level := slog.LevelInfo
	if next.State == "held" {
		// Counts outside the armed bounds: the venue stays inactive (#338).
		level = slog.LevelWarn
	}
	slog.Log(ctx, level, "venue backfill", "venue", next.Venue, "stage", next.Stage, "state", next.State, "slot", next.Resume.Slot, "height", next.Resume.Height, "target_slot", next.Target.Slot, "outputs", next.Outputs, "spends", next.Spends, "transactions", next.Transactions, "datums", next.Datums, "sales", next.Sales, "sales_lovelace", next.SalesLovelace)
	if activated {
		e.activeStage.Store(int32(next.Stage))
	}
	if native != nil && len(blocks) > 0 {
		checkpoint.Height, checkpoint.CoveredSlot = next.Resume.Height, next.Resume.Slot
		checkpoint.Point = &provider.Point{Slot: next.Resume.Slot, Hash: next.Resume.Hash}
		return native.Acknowledge(ctx, checkpoint)
	}
	return nil
}

func (b VenueBackfill) withinBounds() bool {
	amount, _ := new(big.Int).SetString(b.SalesLovelace, 10)
	low, _ := new(big.Int).SetString(b.MinLovelace, 10)
	high, _ := new(big.Int).SetString(b.MaxLovelace, 10)
	return amount != nil && low != nil && high != nil && b.Sales >= b.MinSales && b.Sales <= b.MaxSales && amount.Cmp(low) >= 0 && amount.Cmp(high) <= 0
}

// reduceVenueBackfillBlock applies one block to gated-address history only,
// mirroring reduceHistoryBlock's retention, ordering and spend evidence.
// Re-applying a committed block writes no rows; pages never re-apply, so the
// observed counters stay exact.
func (e *Engine) reduceVenueBackfillBlock(ctx context.Context, tx pgx.Tx, plan decodedHistoryBlock, addresses []string, state *VenueBackfill) error {
	gated := map[string]bool{}
	for _, a := range addresses {
		gated[a] = true
	}
	b := plan.block
	for ordinal, t := range plan.transactions {
		var err error
		relevant := false
		refs := make([]string, 0, len(t.Inputs))
		for _, ref := range t.Inputs {
			refs = append(refs, ref.String())
		}
		known := map[string]provider.Match{}
		if len(refs) > 0 {
			rows, err := tx.Query(ctx, `SELECT body FROM chain_history_outputs WHERE outref=ANY($1::text[]) AND address=ANY($2::text[]) ORDER BY outref FOR UPDATE`, refs, addresses)
			if err != nil {
				return err
			}
			for rows.Next() {
				var m provider.Match
				if err = rows.Scan(&m); err != nil {
					rows.Close()
					return err
				}
				known[m.UTxO().Ref.String()] = m
			}
			rows.Close()
			if err = rows.Err(); err != nil {
				return err
			}
		}
		for index, ref := range t.Inputs {
			m, ok := known[ref.String()]
			if !ok {
				continue
			}
			relevant = true
			if m.Spent != nil {
				// The primary already applied this spend (an output retained by an
				// earlier held or failed run); it records no market guard row for an
				// unwatched address, so add it and count the spend here.
				if m.Spent.TxHash != t.ID || m.Spent.Slot != b.Slot {
					return errors.New("venue backfill output consumed twice")
				}
			} else {
				inputIndex := uint32(index)
				m.Spent = &provider.MatchSpend{Point: provider.Point{Slot: b.Slot, Hash: b.Hash}, TxHash: t.ID, InputIndex: &inputIndex, Redeemer: t.Redeemers[index]}
				if _, err = tx.Exec(ctx, `UPDATE chain_history_outputs SET spent_slot=$2,spend_tx=$3,body=$4::jsonb,spent_tx_index=$5 WHERE outref=$1`, ref.String(), b.Slot, t.ID, store.JSON(m), ordinal); err != nil {
					return err
				}
			}
			if _, err = tx.Exec(ctx, `INSERT INTO spent_market_outputs(outref,spend_tx,spent_slot) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, ref.String(), t.ID, b.Slot); err != nil {
				return err
			}
			state.Spends++
			if price := e.backfillSalePrice(ctx, tx, m, t); price != nil {
				state.Sales++
				total, _ := new(big.Int).SetString(state.SalesLovelace, 10)
				state.SalesLovelace = total.Add(total, price).String()
			}
		}
		for _, m := range t.Outputs {
			if !gated[m.Address] {
				continue
			}
			relevant = true
			units := []string{}
			for unit := range m.Value.Assets {
				units = append(units, unit)
			}
			sort.Strings(units)
			tag, err := tx.Exec(ctx, `INSERT INTO chain_history_outputs(outref,transaction_id,output_index,address,created_slot,units,body,created_tx_index) VALUES($1,$2,$3,$4,$5,$6,$7::jsonb,$8) ON CONFLICT(outref) DO NOTHING`, m.UTxO().Ref.String(), m.TxHash, m.Index, m.Address, b.Slot, units, store.JSON(m), ordinal)
			if err != nil {
				return err
			}
			state.Outputs += tag.RowsAffected()
		}
		for hash, datum := range t.Datums {
			if err = validateHistoryDatum(hash, datum); err != nil {
				return err
			}
			var inserted string
			err = tx.QueryRow(ctx, venueBackfillDatumSQL, hash, datum, addresses).Scan(&inserted)
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			state.Datums++
		}
		if !relevant {
			continue
		}
		var bodySignatories, spendingInputs, spendingRedeemers, minted, mintingRedeemers, validity any
		if t.RequiredExtraSignatories != nil {
			bodySignatories = store.JSON(t.RequiredExtraSignatories)
		}
		if t.Successful {
			spendingInputs = store.JSON(append([]cardano.Ref{}, t.Inputs...))
			spendingRedeemers = store.JSON(t.Redeemers)
			minted = store.JSON(historyMintStrings(t.Mints))
			mintingRedeemers = store.JSON(t.MintingRedeemers)
			validity = store.JSON(t.ValidityInterval)
		}
		tag, err := tx.Exec(ctx, `INSERT INTO chain_history_transactions(transaction_id,slot,outputs,reference_inputs,transaction_index,spends_inputs,required_extra_signatories,spending_inputs,spending_redeemers,transaction_mint,minting_redeemers,validity_interval,transaction_fee) VALUES($1,$2,$3::jsonb,$4::jsonb,$5,$6,$7::jsonb,$8::jsonb,$9::jsonb,$10::jsonb,$11::jsonb,$12::jsonb,$13) ON CONFLICT(transaction_id) DO NOTHING`, t.ID, b.Slot, store.JSON(t.Outputs), store.JSON(t.References), ordinal, t.Successful, bodySignatories, spendingInputs, spendingRedeemers, minted, mintingRedeemers, validity, t.Fee)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 1 {
			state.Transactions++
			for _, payload := range b.OriginalEvidence[t.ID] {
				if _, err = store.CaptureEvidence(ctx, tx, payload, archive.Context{Reason: "history", BlockSlot: b.Slot, TransactionID: t.ID, ObservedAt: time.Now()}); err != nil {
					return err
				}
			}
		}

	}
	return nil
}

// backfillSalePrice prices a Buy/Sell spend from its source datum for the
// activation sanity check only; recorded sales still need the full proof.
func (e *Engine) backfillSalePrice(ctx context.Context, tx pgx.Tx, m provider.Match, t historyTransaction) *big.Int {
	if m.Spent == nil || m.Spent.Redeemer == "" {
		return nil
	}
	data, err := cardano.Datum(m.Spent.Redeemer)
	if err != nil {
		return nil
	}
	branch, fields, ok := cardano.Constr(data)
	if !ok || len(fields) != 0 || branch != cardano.SpaceBudzBuy && branch != cardano.SpaceBudzSell {
		return nil
	}
	raw := t.Datums[m.DatumHash]
	if raw == "" {
		if err := tx.QueryRow(ctx, `SELECT cbor FROM chain_history_datums WHERE hash=$1 AND cbor IS NOT NULL`, m.DatumHash).Scan(&raw); err != nil {
			return nil
		}
	}
	d, err := cardano.ParseSpaceBudzDatum(raw)
	if err != nil {
		return nil
	}
	if branch == cardano.SpaceBudzBuy && d.Kind == "offer" {
		return d.Requested
	}
	if branch == cardano.SpaceBudzSell && d.Kind == "bid" {
		locked, ok := new(big.Int).SetString(string(m.Value.Coins), 10)
		if ok {
			return locked
		}
	}
	return nil
}
