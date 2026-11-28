// Package indexer owns independent catalog and market pipelines.
package indexer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/evidence"
	"github.com/benelferink/nft-market/backend/internal/loyalty"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"log/slog"
	"math/big"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const StabilitySlots int64 = 2160
const WindowSpan int64 = 1000000
const MinimumWindowSpan int64 = 16000
const MaximumMarketSpan int64 = 8000000

type Venue struct {
	Venue   string `json:"venue"`
	Address string `json:"address"`
}

// GatedVenue is a watch address that joins the watch set at its stage (>=1).
type GatedVenue struct {
	Venue   string `json:"venue"`
	Address string `json:"address"`
	Stage   int    `json:"stage"`
}

type Engine struct {
	mintStart    *Block
	historyProof historyProof
	prefetch     prefetchState
	DB           *store.DB
	Provider     *provider.Client
	ChainSource  provider.ChainSource
	Evidence     evidence.Reader
	Queue        queue.Queue
	Venues       []Venue
	// Gated venues join Watch() by stage, only after an activation moved the
	// cursor to the fingerprint of the base set plus stages 1..N.
	Gated              []GatedVenue
	activeStage        atomic.Int32
	ProcessID          string
	WorkerStatus       *WorkerStatus
	ArchiveMaintenance func(context.Context) error
	continuousWorker   bool
	// Test hooks; zero values use production behavior.
	processOverride            func(context.Context, *queue.Job) error
	dispositionTimeoutOverride time.Duration
	checkpointClock            func() time.Time // nil means time.Now
	// syncCollectionRefresh aggregates collections inline instead of queuing a
	// collection-refresh job. Tests use it as the differential baseline.
	syncCollectionRefresh bool
}
type Work struct {
	Kind      string          `json:"kind"`
	Source    string          `json:"source,omitempty"`
	Continue  bool            `json:"continue,omitempty"`
	Policy    string          `json:"policy,omitempty"`
	Unit      string          `json:"unit,omitempty"`
	Address   string          `json:"address,omitempty"`
	Venue     string          `json:"venue,omitempty"`
	Stream    string          `json:"stream,omitempty"`
	Window    string          `json:"window,omitempty"`
	Item      string          `json:"item,omitempty"`
	Epoch     int64           `json:"epoch,omitempty"`
	Start     int64           `json:"start,omitempty"`
	End       int64           `json:"end,omitempty"`
	Slot      int64           `json:"slot,omitempty"`
	Match     *provider.Match `json:"match,omitempty"`
	Metadata  store.Document  `json:"metadata,omitempty"`
	GapID     string          `json:"gapId,omitempty"`
	TxHash    string          `json:"txHash,omitempty"`
	Backfill  *VenueBackfill  `json:"backfill,omitempty"`
	querySpan int64
	queryGap  string
}

func (e *Engine) ProofAddresses() []string {
	out := []string{}
	// Recent JPG v3 addresses precede historical v2 deployments. The provider
	// probes at most three bounded windows, so obsolete addresses must not
	// consume that entire proof budget before current external venues.
	for _, name := range []string{"jpg-v3", "jpg-v2"} {
		for _, v := range e.Venues {
			if v.Venue == name {
				out = append(out, v.Address)
			}
		}
	}
	return out
}
func (e *Engine) Watch() []Venue {
	out := append([]Venue{}, e.Venues...)
	out = append(out, e.gatedThrough(int(e.activeStage.Load()))...)
	if r := e.Provider.Config.Public.Release; r != nil {
		for _, name := range []string{"ask", "bid", "registry"} {
			out = append(out, Venue{"aggro", r.Scripts[name].Address})
		}
	}
	return out
}
func (e *Engine) Kick(ctx context.Context, pipeline string) error {
	if pipeline != "chain" && pipeline != "market" {
		return errors.New("pipeline must be chain or market")
	}
	if e.Provider != nil && e.Provider.Config.Runtime.Workload == "operator" {
		_, err := e.DB.Pool.Exec(ctx, `SELECT operations.operator_queue_kick($1)`, pipeline)
		return err
	}
	name := "chain-indexer-discover"
	if pipeline == "market" {
		name = "market-indexer"
	}
	_, err := queue.Enqueue(ctx, e.DB.Pool, name, Work{Kind: pipeline + "-start"}, pipeline+"-start", 0)
	return err
}

// Native history uses retained SQL, so startup proves its node network rather
// than a live venue index. The market engine intentionally has no ChainSource.
func (e *Engine) verifyStartup(ctx context.Context) error {
	if e.Provider.Config.HistorySource == "adder" {
		return e.Provider.VerifyNativeStartup(ctx)
	}
	return e.Provider.Verify(provider.WithAdmissionClass(ctx, provider.AdmissionStartup), e.ProofAddresses())
}

// startupLogEvery throttles the startup wait warning; a variable for tests.
var startupLogEvery = 10

// Continuous workers must survive temporary shared admission contention during
// a rolling deploy. Keep the existing proof and its per-attempt limits; wait
// without marking readiness or starting queues until that proof succeeds.
func (e *Engine) awaitStartup(ctx context.Context, pipeline string) error {
	for attempt := 1; ctx.Err() == nil; attempt++ {
		err := e.verifyStartup(ctx)
		if err == nil {
			if attempt > 1 {
				slog.Info("startup proof succeeded after retry", "pipeline", pipeline, "attempt", attempt)
			}
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		delay, retryable := provider.AdmissionRetryDelay(err)
		if !e.continuousWorker || !retryable {
			return err
		}
		wait := max(30*time.Second, delay)
		// A stuck startup leaves the pipeline unready and the source lease
		// unowned; say so on the first failure and every tenth after (#334).
		if (attempt-1)%startupLogEvery == 0 {
			slog.Warn("startup proof waiting for provider admission", "pipeline", pipeline, "attempt", attempt, "error_class", historyErrorClass(err), "retry_after_ms", delay.Milliseconds(), "next_attempt_ms", wait.Milliseconds())
		}
		if !pause(ctx, wait) {
			return ctx.Err()
		}
	}
	return ctx.Err()
}

func (e *Engine) Run(ctx context.Context, pipeline string) error {
	if pipeline != "chain" && pipeline != "market" {
		return errors.New("unknown pipeline")
	}
	if e.ProcessID == "" {
		var err error
		e.ProcessID, err = NewProcessID()
		if err != nil {
			return err
		}
	}
	if !e.Queue.SourceLeaseRequired {
		e.Queue.SourceLeaseRequired = true
	}
	defer e.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if err := cardano.VerifyRelease(e.Provider.Config.Public.Release); err != nil {
		return err
	}
	if err := e.awaitStartup(ctx, pipeline); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	if pipeline == "chain" {
		e.mintStart = nativeAssetStart(e.Provider.Config.Public.Network)
	}
	if err := e.Kick(ctx, pipeline); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return err
	}
	if e.WorkerStatus != nil {
		e.WorkerStatus.setReady(pipeline, true)
		defer e.WorkerStatus.setReady(pipeline, false)
	}
	// Preserve the standalone deployment profile. The combined allocation uses
	// one worker per queue to bound in-flight payloads and shared resources,
	// except market items (continuousItemWorkers).
	counts := map[string]int{}
	if pipeline == "chain" {
		counts = map[string]int{"chain-indexer-discover": 1, "chain-indexer-policy": 2, "chain-indexer-asset": 4}
	} else if pipeline == "market" {
		counts = map[string]int{"market-indexer": 2, "market-indexer-item": 4}
	}
	if e.continuousWorker {
		for name := range counts {
			counts[name] = 1
		}
		if _, ok := counts["market-indexer-item"]; ok {
			counts["market-indexer-item"] = continuousItemWorkers(e.DB.Pool.Config().MaxConns)
		}
	}
	total := 0
	for _, n := range counts {
		total += n
	}
	var wg sync.WaitGroup
	// One slot per worker: each sends exactly once, and a blocked send would
	// keep the deferred wg.Wait from returning.
	results := make(chan error, total)
	for name, n := range counts {
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if name == "chain-indexer-discover" {
					results <- e.sourceWorker(ctx, name)
				} else {
					results <- e.worker(provider.WithAdmissionClass(ctx, provider.AdmissionBatch), name)
				}
			}()
		}
	}
	defer wg.Wait()
	defer cancel()
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-results:
			if err == nil && ctx.Err() == nil {
				err = errors.New("indexer queue stopped unexpectedly")
			}
			return err
		case <-ticker.C:
			if err := e.Kick(ctx, pipeline); err != nil {
				return fmt.Errorf("%s recurring kick: %w", pipeline, err)
			}
		}
	}
}

// sqlContention reports a job transaction aborted only because it lost to a
// concurrent one: deadlock_detected (40P01) or serialization_failure (40001).
// The whole transaction rolled back, so the job is returned to its queue
// without spending a bad-data attempt and retried at once. Concurrent market
// items can deadlock on collection and volume rows they lock in event order.
func sqlContention(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && (pe.Code == "40P01" || pe.Code == "40001")
}

// continuousItemWorkers sizes the combined broker's market item workers from
// its shared SQL pool: half the pool, at least one. Item jobs are mostly
// provider-bound (datum, liveness and history reads around one short commit),
// and each holds at most one shared connection at a time plus its claim
// renewal, so a second worker overlaps provider latency and keeps a slow
// settlement item from blocking the cheap ones behind it. The other half stays
// free for discovery, policy, asset and dispatch, which run one worker each
// and must not queue behind item work (#335). Queue claims, per-item window
// completion and receipts already admit concurrent item workers: the
// standalone profile runs four.
func continuousItemWorkers(poolMax int32) int {
	return max(1, int(poolMax)/2)
}

func (e *Engine) worker(ctx context.Context, name string) error {
	nextRecovery := time.Time{}
	idle := idleBackoff{}
	for ctx.Err() == nil {
		// Maintenance is independent of idle polling, bounded to once per worker
		// every 30 seconds. Recovery keeps final-claim crashes durable.
		if time.Now().After(nextRecovery) {
			nextRecovery = time.Now().Add(30 * time.Second)
			if err := e.Queue.Recover(ctx, name); err != nil {
				return fmt.Errorf("%s recovery: %w", name, err)
			}
			if err := e.Queue.PruneHistory(ctx, name); err != nil {
				return fmt.Errorf("%s history retention: %w", name, err)
			}
		}
		ready, err := e.historyQueueReady(ctx, name)
		if err != nil {
			return fmt.Errorf("%s history readiness: %w", name, err)
		}
		if !ready {
			if !pause(ctx, idle.next()) {
				return nil
			}
			continue
		}
		j, err := e.Queue.Claim(ctx, name)
		if err != nil {
			return fmt.Errorf("%s claim: %w", name, err)
		}
		if j == nil {
			if !pause(ctx, idle.next()) {
				return nil
			}
			continue
		}
		idle.reset()
		started := time.Now()
		jobCtx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		renewErrors := make(chan error, 1)
		go func() {
			defer close(done)
			ticker := time.NewTicker(30 * time.Second)
			defer ticker.Stop()
			if err := renewJobClaim(jobCtx, ticker.C, func(ctx context.Context) error { return e.Queue.Renew(ctx, j) }); err != nil {
				renewErrors <- err
				cancel()
			}
		}()
		err = e.runProcess(jobCtx, j)
		cancel()
		<-done
		select {
		case renewErr := <-renewErrors:
			if !errors.Is(renewErr, queue.ErrLostClaim) && ctx.Err() == nil {
				// renewJobClaim already cancelled the job context. A transient
				// renewal failure only ends this attempt; the claim expires.
				if !transientDispositionError(renewErr) {
					return fmt.Errorf("%s claim renewal: %w", name, renewErr)
				}
				slog.Warn("queue claim renewal failed; claim will expire", "queue", name, "job", j.ID, "error", renewErr)
			}
		default:
		}
		if err == nil {
			e.WorkerStatus.recordJob(name, j.Payload, jobDone, time.Since(started))
		}
		if err != nil {
			failureCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), e.dispositionTimeout())
			yielded := errors.Is(err, provider.ErrAdmissionLeaseLost) || errors.Is(err, provider.ErrChainSourceYield)
			contended := sqlContention(err)
			if ctx.Err() != nil || yielded || contended || errors.Is(err, store.ErrWorkerLeaseLost) || errors.Is(err, queue.ErrLostClaim) {
				abandonErr := e.Queue.Abandon(failureCtx, j)
				stop()
				e.WorkerStatus.recordJob(name, j.Payload, jobAbandoned, time.Since(started))
				if stopErr := dispositionFailed(name, j, "abandon", abandonErr, err); stopErr != nil {
					return stopErr
				}
				if ctx.Err() != nil {
					return nil
				}
				if errors.Is(err, store.ErrWorkerLeaseLost) {
					return err
				}
				if yielded && !pause(ctx, 100*time.Millisecond) {
					return nil
				}
				// Let the transaction that won the deadlock commit first.
				if contended && !pause(ctx, 250*time.Millisecond) {
					return nil
				}
				continue
			}
			if delay, retryable := jobRetryDelay(err); retryable {
				deferred := e.Queue.DeferProvider(failureCtx, j, delay)
				stop()
				e.WorkerStatus.recordJob(name, j.Payload, jobDeferred, time.Since(started))
				if stopErr := dispositionFailed(name, j, "defer", deferred, err); stopErr != nil {
					return fmt.Errorf("%s provider deferral: %w", name, stopErr)
				}
				continue
			}
			var missing *missingDatum
			var deferred *deferredDatum
			if name == "market-indexer-item" && (errors.As(err, &missing) || errors.As(err, &deferred)) {
				var rescheduleErr error
				if missing != nil {
					rescheduleErr = e.rescheduleMissingDatum(failureCtx, j, missing)
				} else {
					delay := datumOutageCheck
					if deferred.outref != "" {
						delay = 0 // admission is gated by the recorded entry, not a timer
					}
					rescheduleErr = e.rescheduleDatumEntry(failureCtx, j, deferred.hash, deferred.outref, delay, deferred.cause)
				}
				if rescheduleErr == nil {
					stop()
					e.WorkerStatus.recordJob(name, j.Payload, jobRescheduled, time.Since(started))
					continue
				}
				if transientDispositionError(rescheduleErr) {
					stop()
					e.WorkerStatus.recordJob(name, j.Payload, jobFailed, time.Since(started))
					dispositionFailed(name, j, "reschedule", rescheduleErr, err)
					continue
				}
				err = errors.Join(err, rescheduleErr)
			}
			e.recordFailure(failureCtx, j, err)
			failure := e.Queue.Fail(failureCtx, j, err)
			stop()
			e.WorkerStatus.recordJob(name, j.Payload, jobFailed, time.Since(started))
			slog.Error("indexer job failed", "queue", name, "job", j.ID, "error", err, "recordError", failure)
			if stopErr := dispositionFailed(name, j, "fail", failure, err); stopErr != nil {
				return fmt.Errorf("%s record failure: %w", name, stopErr)
			}
		}
	}
	return nil
}
func pause(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}
func (e *Engine) Process(ctx context.Context, j *queue.Job) error {
	var w Work
	if err := json.Unmarshal(j.Payload, &w); err != nil {
		return errors.New("invalid queue payload")
	}
	if e.Queue.SourceLeaseRequired && (w.Kind == "chain-start" || w.Kind == "chain-discover" || w.Kind == "chain-metadata-repair" || w.Kind == venueBackfillKind) {
		if j.Queue != "chain-indexer-discover" || store.WorkerLeaseFromContext(ctx) == nil {
			return store.ErrWorkerLeaseLost
		}
	}
	switch w.Kind {
	case "chain-start":
		return e.chainStart(ctx, j)
	case "chain-discover":
		return e.discover(ctx, j)
	case "chain-metadata-repair":
		return e.repairHistoryMetadata(ctx, j)
	case venueBackfillKind:
		return e.venueBackfill(ctx, j, w)
	case "chain-datum-metadata":
		return e.repairDatumMetadata(ctx, j, w)
	case "policy-status":
		return e.refreshPolicyStatuses(ctx, j)
	case "policy-window":
		return e.policyWindow(ctx, j, w)
	case "sync-asset":
		return e.syncAsset(ctx, j, w)
	case collectionRefreshKind:
		return e.refreshCollectionJob(ctx, j, w)
	case "market-start":
		if w.Continue {
			return e.marketDispatch(ctx, j)
		}
		return e.marketStart(ctx, j)
	case "market-window":
		return e.marketWindow(ctx, j, w)
	case "scan-output":
		return e.scanOutput(ctx, j, w)
	case "spend-tx":
		return e.spendTx(ctx, j, w)
	case "sync-market-policy":
		return e.resyncMarket(ctx, j, w)
	default:
		return errors.New("unsupported indexer job")
	}
}
func (e *Engine) chainStart(ctx context.Context, j *queue.Job) error {
	return e.Queue.Commit(ctx, j, func(tx pgx.Tx) error {
		// Acquire before gap/failure locks to keep the same order as discovery's
		// cursor commit and asset-failure repair.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(714903519)"); err != nil {
			return err
		}
		if e.historyEnabled() {
			if err := e.retryHistoryFailures(ctx, tx, "chain"); err != nil {
				return err
			}
		}
		if err := e.retryGaps(ctx, tx); err != nil {
			return err
		}
		// Entity gaps remain visible/incomplete without starving unrelated chain
		// discovery. A missing CIP-68 reference may become available later.
		if err := e.enqueueDiscover(ctx, tx, "chain-discover", ""); err != nil {
			return err
		}
		if err := e.enqueueMetadataRepair(ctx, tx, ""); err != nil {
			return err
		}
		if err := e.enqueuePolicyStatuses(ctx, tx, ""); err != nil {
			return err
		}
		for shard := 0; shard < 4; shard++ {
			_, err := tx.Exec(ctx, `INSERT INTO policy_shards(chain,shard) VALUES('cardano',$1) ON CONFLICT DO NOTHING`, shard)
			if err != nil {
				return err
			}
			var policy *string
			var lease int64
			err = tx.QueryRow(ctx, `SELECT current_policy,lease_until FROM policy_shards WHERE chain='cardano' AND shard=$1 FOR UPDATE`, shard).Scan(&policy, &lease)
			if err != nil {
				return err
			}
			if policy != nil && lease > time.Now().UnixMilli() {
				continue
			}
			var next string
			err = tx.QueryRow(ctx, `SELECT policy_id FROM collections WHERE chain='cardano' AND (('x'||left(policy_id,2))::bit(8)::int % 4)=$1 AND (assets_complete IS DISTINCT FROM true OR (`+store.CollectionPolicyLockedSQL("body", "policy_locked")+` IS DISTINCT FROM true AND COALESCE(catalog_cursor_slot,0)+200000 < COALESCE((SELECT slot FROM block_cursors WHERE chain='cardano'),0))) AND ($2 OR COALESCE(catalog_gap_parked,false)=false) ORDER BY COALESCE(last_synced_at,''),policy_id LIMIT 1`, shard, e.historyEnabled()).Scan(&next)
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `UPDATE policy_shards SET current_policy=$2,lease_until=$3 WHERE chain='cardano' AND shard=$1`, shard, next, time.Now().Add(3*time.Minute).UnixMilli())
			if err != nil {
				return err
			}
			_, err = queue.Enqueue(ctx, tx, "chain-indexer-policy", Work{Kind: "policy-window", Policy: next}, "policy:"+next, 0)
			if err != nil {
				return err
			}
		}
		return nil
	})
}

type Block struct {
	Height, Slot     int64
	Hash             string
	Ancestor         string
	EpochBoundary    bool
	Transactions     []store.Document
	OriginalEvidence map[string][]evidence.Payload `json:"-"`
}

func strictInteger(v any) (int64, bool) {
	switch n := v.(type) {
	case json.Number:
		i, err := n.Int64()
		return i, err == nil
	case float64:
		if n < 0 || n > 9007199254740991 || n != float64(int64(n)) {
			return 0, false
		}
		return int64(n), true
	case int64:
		return n, true
	case int:
		return int64(n), true
	}
	return 0, false
}
func ParseBlock(d store.Document) (Block, error) {
	height, hOK := strictInteger(d["height"])
	slot, sOK := strictInteger(d["slot"])
	hash := store.String(d, "id")
	if hash == "" {
		hash = store.String(d, "hash")
	}
	b := Block{Height: height, Slot: slot, Hash: strings.ToLower(hash), Ancestor: store.String(d, "ancestor")}
	if !hOK || !cardano.Hash.MatchString(hash) || height < 0 {
		return b, errors.New("invalid chain block")
	}
	if store.String(d, "type") == "ebb" {
		// Ogmios Byron boundary headers omit slot and transactions. Their
		// difficulty is the previous ordinary block's height, not a new height.
		if store.String(d, "era") != "byron" || !cardano.Hash.MatchString(b.Ancestor) || d["slot"] != nil || d["transactions"] != nil || d["transactionCount"] != nil || d["txCount"] != nil {
			return b, errors.New("invalid Byron epoch boundary")
		}
		b.EpochBoundary, b.Slot = true, -1
		return b, nil
	}
	if !sOK || slot < 0 || (b.Ancestor != "" && !cardano.Hash.MatchString(b.Ancestor)) {
		return b, errors.New("invalid chain block")
	}
	rows, ok := d["transactions"].([]any)
	if !ok && d["transactions"] != nil {
		return b, errors.New("invalid transaction list")
	}
	for _, key := range []string{"transactionCount", "txCount"} {
		if d[key] != nil {
			count, valid := strictInteger(d[key])
			if !valid || count != int64(len(rows)) {
				return b, errors.New("short transaction list")
			}
		}
	}
	for _, r := range rows {
		tx := mapOf(r)
		if store.String(tx, "id") == "" {
			return b, errors.New("invalid chain transaction")
		}
		b.Transactions = append(b.Transactions, tx)
	}
	if _, err := MintUnits(b); err != nil {
		return b, err
	}
	return b, nil
}

func MintUnits(b Block) (map[string]*big.Int, error) {
	out := map[string]*big.Int{}
	for _, tx := range b.Transactions {
		if store.String(tx, "spends") == "collaterals" {
			continue
		}
		mint := mapOf(tx["mint"])
		if mint == nil {
			mint = mapOf(mapOf(tx["body"])["mint"])
		}
		for policy, v := range mint {
			if !cardano.Policy.MatchString(policy) {
				return nil, errors.New("invalid mint policy")
			}
			assets := mapOf(v)
			if assets == nil {
				return nil, errors.New("invalid mint assets")
			}
			for name, value := range assets {
				unit := strings.ToLower(policy + name)
				if !cardano.Unit.MatchString(unit) {
					return nil, errors.New("invalid mint asset")
				}
				raw := JoinText(value)
				n, ok := new(big.Int).SetString(raw, 10)
				if !ok {
					return nil, errors.New("invalid mint quantity")
				}
				if out[unit] == nil {
					out[unit] = new(big.Int)
				}
				out[unit].Add(out[unit], n)
			}
		}
	}
	return out, nil
}

const HistoryPullBytes = 8000000

// Ogmios and legacy discovery stop after this many minted units. It bounds the
// Ogmios session hold and the legacy per-unit sync-asset enqueue burst.
const discoveryUnits = 48

// Native discovery stops after the whole block that reaches this many minted
// units. Per-unit native work is SQL only and fixed per-pull proofs dominate
// (archived NFT-375). The commit, measured at about 1.6 s + 8.3 ms/unit over 48-93
// units, must stay well under the 10 s source-lease renewal window (archived NFT-404);
// see docs/adder-source.md for the extrapolation limits.
const nativeDiscoveryUnits = 250

var errHistoryRollback = errors.New("unexpected chain rollback; operator review required")

type historyBlockStream interface {
	CallSized(context.Context, string, any) (store.Document, int, error)
}

type historyPull struct {
	blocks        []Block
	atTip         bool
	stableThrough int64
	stop          string
	bytes         int
	// proofTip is the independent head returned by this pull's final stability
	// proof. rolledBack reports any in-pull backward event other than the
	// initial Reset to the start point with nothing buffered.
	proofTip   provider.Point
	rolledBack bool
}

// pullHistoryBlocks buffers a validated whole-block prefix. Callers close the
// stream before entering their atomic database commit.
func pullHistoryBlocks(ctx context.Context, s historyBlockStream, height, slot int64, hash string, blocks []Block, unitLimit int) (historyPull, error) {
	progress := chainProgress{Height: height, Slot: slot, Hash: hash}
	queuedUnits := map[string]bool{}
	deadline := time.Now().Add(90 * time.Second)
	if admitted, ok := s.(interface{ AdmissionDeadline() time.Time }); ok {
		if d := admitted.AdmissionDeadline(); !d.IsZero() && d.Add(-500*time.Millisecond).Before(deadline) {
			deadline = d.Add(-500 * time.Millisecond)
		}
	}
	sawForward := false
	atTip := false
	stop := "bound"
	var stableThrough int64
	bufferedBytes := 0
	responses := 0
	for ; responses < 10000 && len(blocks) < 5000 && time.Now().Before(deadline); responses++ {
		r, responseBytes, err := s.CallSized(ctx, "nextBlock", map[string]any{})
		if err != nil {
			if errors.Is(err, provider.ErrAdmissionLeaseLost) && len(blocks) > 0 {
				return historyPull{blocks: blocks, stop: "provider-yield", bytes: bufferedBytes}, nil
			}
			return historyPull{}, err
		}
		tip := store.Number(mapOf(r["tip"]), "slot")
		if tip <= 0 {
			return historyPull{}, errors.New("missing chain tip")
		}
		if store.String(r, "direction") == "backward" {
			p := mapOf(r["point"])
			if !sawForward && ((r["point"] == "origin" && height < 0) || (store.Number(p, "slot") == slot && store.String(p, "id") == hash && height >= 0)) {
				continue
			}
			return historyPull{}, errHistoryRollback
		}
		if store.String(r, "direction") != "forward" {
			return historyPull{}, errors.New("invalid chain direction")
		}
		sawForward = true
		b, err := ParseBlock(mapOf(r["block"]))
		if err != nil {
			return historyPull{}, err
		}
		if err = progress.accept(b); err != nil {
			return historyPull{}, err
		}
		if !b.EpochBoundary && b.Slot > tip-StabilitySlots {
			stop = "stable-tip"
			atTip = true
			stableThrough = tip - StabilitySlots
			break
		}
		if b.EpochBoundary {
			// Resume from the last ordinary point. If the pull ends at a boundary,
			// its header is consumed again next time; never invent an EBB slot.
			continue
		}
		// Keep the retained pull below one transport response budget. If the
		// next block would cross it, commit this prefix and resume from its
		// exact last point; the next response is fetched again after restart.
		if bufferedBytes+responseBytes > HistoryPullBytes && len(blocks) > 0 {
			stop = "bytes"
			break
		}
		bufferedBytes += responseBytes
		units, err := MintUnits(b)
		if err != nil {
			return historyPull{}, err
		}
		blocks = append(blocks, b)
		for unit := range units {
			queuedUnits[unit] = true
		}
		if len(queuedUnits) >= unitLimit {
			stop = "mint-units"
			break
		}
	}
	if stop == "bound" {
		switch {
		case responses >= 10000:
			stop = "responses"
		case len(blocks) >= 5000:
			stop = "blocks"
		default:
			stop = "deadline"
		}
	}
	return historyPull{blocks: blocks, atTip: atTip, stableThrough: stableThrough, stop: stop, bytes: bufferedBytes}, nil
}

func (e *Engine) discover(ctx context.Context, j *queue.Job) (resultErr error) {
	defer func() {
		// A failed pull, proof, commit or ack leaves the durable cursor where it
		// was, so a prefetch from this pull's candidate can never be used.
		if resultErr != nil {
			e.dropNativePrefetch("job_failed")
		}
	}()
	defer func() {
		if errors.Is(resultErr, loyalty.ErrChainRegression) || errors.Is(resultErr, errHistoryRollback) || errors.Is(resultErr, provider.ErrChainCheckpointContradiction) {
			suspensionCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if err := loyalty.Suspend(suspensionCtx, e.DB, e.Provider.Config.Public.Network); err != nil {
				resultErr = errors.Join(resultErr, err)
			}
		}
	}()
	// A retained discovery receipt must not pull forward while an old-prefix
	// repair is unfinished. Its own durable repair continuation takes priority.
	if pending, err := e.metadataRepairPending(ctx, e.DB.Pool); err != nil {
		return err
	} else if pending {
		e.dropNativePrefetch("repair")
		return e.Queue.Commit(ctx, j, func(tx pgx.Tx) error { return e.enqueueMetadataRepair(ctx, tx, j.ID) })
	}
	// A live venue backfill owns the fixed cursor; its final commit resumes discovery.
	if pending, err := venueBackfillPending(ctx, e.DB.Pool, j.ID); err != nil {
		return err
	} else if pending {
		// A parked successor of the primary must not outlive the backfill or
		// its activation; the backfill's own pulls never consume it.
		e.dropNativePrefetch("venue_backfill")
		return e.Queue.Commit(ctx, j, func(pgx.Tx) error { return nil })
	}
	var height, slot int64
	var hash string
	height = -1
	var err error
	if e.historyEnabled() {
		height, slot, hash, err = e.historyCursor(ctx)
	} else {
		err = e.DB.Pool.QueryRow(ctx, `SELECT height,slot,block_hash FROM block_cursors WHERE chain='cardano'`).Scan(&height, &slot, &hash)
		if errors.Is(err, pgx.ErrNoRows) {
			err = nil
		}
	}
	if err != nil {
		return err
	}
	databaseHeight := height
	if !e.historyEnabled() {
		mirror, err := e.DB.Document(ctx, `SELECT body FROM pipeline_runs WHERE chain='cardano' AND pipeline='chain'`)
		if err != nil {
			return err
		}
		if mirror != nil && store.Number(mirror, "blockHeight") > height {
			height = store.Number(mirror, "blockHeight")
			slot = store.Number(mirror, "blockSlot")
			hash = store.String(mirror, "blockHash")
		}
	}
	if height >= 0 && !cardano.Hash.MatchString(hash) {
		return errors.New("saved chain checkpoint is unreadable")
	}
	// A saved pre-Mary cursor has not crossed any native-asset history. Move
	// forward only through that provably empty prefix. Later saved points,
	// rollbacks and every non-mainnet network use the normal resume path.
	var bootstrap *Block
	if e.mintStart != nil && height < e.mintStart.Height && slot <= e.mintStart.Slot {
		bootstrap = e.mintStart
		height, slot, hash = bootstrap.Height, bootstrap.Slot, bootstrap.Hash
	}
	blocks := []Block{}
	if bootstrap != nil {
		blocks = append(blocks, *bootstrap)
	}
	var pull historyPull
	var sourceStream provider.ChainStream
	var sourceCheckpoint provider.Checkpoint
	tr := newHistoryPullTrace("ogmios")
	if e.ChainSource != nil {
		tr.source = "native"
	}
	defer func() { e.recordHistoryPull(tr, height, slot, pull, resultErr) }()
	if e.ChainSource != nil {
		sourceCheckpoint, err = e.sourceCheckpoint(ctx, j, height, slot, hash)
		if err != nil {
			return err
		}
		pull, sourceStream, err = e.pullChainSourceTraced(ctx, sourceCheckpoint, blocks, nativeDiscoveryUnits, nil, tr, true)
		if errors.Is(err, provider.ErrChainSourceUnavailable) {
			// A failed native pull has no acknowledged progress. Prove Ogmios
			// afresh and resume the same durable point; retain original full-block
			// evidence as unknown on this legacy JSON transport.
			e.recordHistoryPull(tr, height, slot, historyPull{}, err)
			tr = newHistoryPullTrace("ogmios")
			if err = e.Provider.VerifyChainCheckpoint(ctx, sourceCheckpoint); err == nil {
				pull, err = e.pullOgmiosHistory(ctx, height, slot, hash, bootstrap, tr)
			}
		}
	} else {
		if e.Provider.Config.HistorySource == "adder" {
			return errors.New("Adder chain source is not configured")
		}
		pull, err = e.pullOgmiosHistory(ctx, height, slot, hash, bootstrap, tr)
	}
	if err != nil {
		return err
	}
	blocks, atTip, stableThrough := pull.blocks, pull.atTip, pull.stableThrough
	plans := make([]decodedHistoryBlock, len(blocks))
	if e.historyEnabled() {
		decodeStart := time.Now()
		for i, block := range blocks {
			plans[i], err = decodeHistoryBlock(ctx, block, e.Provider.Config.Public.Network)
			if err != nil {
				return err
			}
		}
		tr.decode = time.Since(decodeStart)
	}
	commitStart := time.Now()
	// The native acknowledgement is read inside the commit, as the callback's
	// last statements, while it still holds the history lock and the cursor row:
	// exactly the row that commits, with no post-commit pool round trip. Only
	// the attempt that commits is acknowledged.
	var committed *provider.Checkpoint
	// Both source paths have released their provider capacity before this fence.
	err = e.Queue.Commit(ctx, j, func(tx pgx.Tx) error {
		committed = nil
		if err := e.discoverCommit(ctx, tx, j, databaseHeight, blocks, plans, atTip, stableThrough, tr); err != nil {
			return err
		}
		if sourceStream == nil {
			return nil
		}
		h, s, hsh, err := e.historyCursorFrom(ctx, tx)
		if err != nil {
			return err
		}
		saved, err := e.sourceCheckpointFrom(ctx, tx, j, h, s, hsh)
		if err != nil {
			return err
		}
		committed = &saved
		return nil
	})
	tr.commit = time.Since(commitStart)
	if err != nil {
		return err
	}
	if sourceStream != nil {
		ackStart := time.Now()
		defer func() { tr.ack = time.Since(ackStart) }()
		// ACK only the exact durable row, including an empty-origin commit.
		// A crash here safely replays the already committed prefix.
		if committed == nil {
			return errors.New("committed native checkpoint was not read")
		}
		if err := sourceStream.Acknowledge(ctx, *committed); err != nil {
			return err
		}
		e.retainImmutableCheckpoint(ctx, *committed, blocks, pull)
		return nil
	}
	return nil
}

// discoverCommit is discovery's fenced SQL effect, run inside Queue.Commit.
func (e *Engine) discoverCommit(ctx context.Context, tx pgx.Tx, j *queue.Job, databaseHeight int64, blocks []Block, plans []decodedHistoryBlock, atTip bool, stableThrough int64, tr *historyPullTrace) error {
	var current int64
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(714903519)"); err != nil {
		return err
	}
	// Arming may have raced a previously opened pull. Discard that buffer
	// under the same fence rather than advance the fixed repair checkpoint.
	if pending, err := e.metadataRepairPending(ctx, tx); err != nil {
		return err
	} else if pending {
		e.dropNativePrefetch("repair")
		return e.enqueueMetadataRepair(ctx, tx, j.ID)
	}
	// Arming a venue backfill may also race this pull: discard it the same way.
	if pending, err := venueBackfillPending(ctx, tx, j.ID); err != nil {
		return err
	} else if pending {
		e.dropNativePrefetch("venue_backfill")
		return nil
	}
	cursorSQL := `SELECT height FROM block_cursors WHERE chain='cardano' FOR UPDATE`
	if e.historyEnabled() {
		cursorSQL = `SELECT height FROM chain_history_cursor WHERE chain='cardano' FOR UPDATE`
	}
	err := tx.QueryRow(ctx, cursorSQL).Scan(&current)
	if errors.Is(err, pgx.ErrNoRows) {
		current = -1
	} else if err != nil {
		return err
	}
	if current != databaseHeight && (e.historyEnabled() || len(blocks) > 0) {
		return errors.New("chain checkpoint changed during pull")
	}
	if e.historyEnabled() {
		if err := lockHistoryDatums(ctx, tx, plans); err != nil {
			return err
		}
	}
	var historyPolicies map[string]*policyMediaState
	if e.historyEnabled() && len(blocks) > 1 {
		historyPolicies = map[string]*policyMediaState{}
	}
	for blockIndex, b := range blocks {
		if e.historyEnabled() {
			if err := e.reduceHistoryBlock(ctx, tx, plans[blockIndex], historyPolicies); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO chain_history_cursor(chain,height,slot,block_hash,watch_hash,covered_slot,updated_at) VALUES('cardano',$1,$2,$3,$4,$2,$5) ON CONFLICT(chain) DO UPDATE SET height=EXCLUDED.height,slot=EXCLUDED.slot,block_hash=EXCLUDED.block_hash,watch_hash=EXCLUDED.watch_hash,covered_slot=EXCLUDED.covered_slot,updated_at=EXCLUDED.updated_at`, b.Height, b.Slot, b.Hash, e.historyWatchHash(), time.Now().UnixMilli()); err != nil {
				return err
			}
		} else {
			units, err := MintUnits(b)
			if err != nil {
				return err
			}
			policies := map[string][]string{}
			for unit := range units {
				policies[unit[:56]] = append(policies[unit[:56]], unit)
			}
			ids := []string{}
			for p := range policies {
				ids = append(ids, p)
			}
			sort.Strings(ids)
			for _, policy := range ids {
				if err = store.EnsureCollection(ctx, tx, policy); err != nil {
					return err
				}
				var epoch int64
				err = tx.QueryRow(ctx, `UPDATE collections SET catalog_epoch=COALESCE(catalog_epoch,0)+1,catalog_window=NULL,assets_complete=false,body=(body-'catalogWindow')||jsonb_build_object('catalogEpoch',COALESCE(catalog_epoch,0)+1,'assetsComplete',false) WHERE chain='cardano' AND policy_id=$1 RETURNING catalog_epoch`, policy).Scan(&epoch)
				if err != nil {
					return err
				}
				window := windowID("mint", policy, b.Slot, b.Slot, epoch)
				items := policies[policy]
				_, err = tx.Exec(ctx, `INSERT INTO work_windows(id,pipeline,entity_key,epoch,start_slot,end_slot,pending,body) VALUES($1,'chain',$2,$3,$4,$4,$5,$6::jsonb) ON CONFLICT DO NOTHING`, window, policy, epoch, b.Slot, len(items), store.JSON(Work{Kind: "mint", Policy: policy, Epoch: epoch, Slot: b.Slot}))
				if err != nil {
					return err
				}
				for _, unit := range items {
					_, err = queue.Enqueue(ctx, tx, "chain-indexer-asset", Work{Kind: "sync-asset", Unit: unit, Policy: policy, Epoch: epoch, Slot: b.Slot, Window: window, Item: unit}, "mint:"+unit+":"+fmt.Sprint(b.Slot), 0)
					if err != nil {
						return err
					}
				}
			}
		}
		_, err = tx.Exec(ctx, `INSERT INTO block_cursors(chain,height,slot,block_hash,updated_at) VALUES('cardano',$1,$2,$3,$4) ON CONFLICT(chain) DO UPDATE SET height=EXCLUDED.height,slot=EXCLUDED.slot,block_hash=EXCLUDED.block_hash,updated_at=EXCLUDED.updated_at WHERE block_cursors.height<=EXCLUDED.height`, b.Height, b.Slot, b.Hash, time.Now().UnixMilli())
		if err != nil {
			return err
		}
		mirror := store.Document{"blockHeight": b.Height, "blockSlot": b.Slot, "blockHash": b.Hash}
		_, err = tx.Exec(ctx, `INSERT INTO pipeline_runs(chain,pipeline,body) VALUES('cardano','chain',$1::jsonb) ON CONFLICT(chain,pipeline) DO UPDATE SET body=pipeline_runs.body||EXCLUDED.body WHERE COALESCE((pipeline_runs.body->>'blockHeight')::bigint,-1)<=($1::jsonb->>'blockHeight')::bigint`, store.JSON(mirror))
		if err != nil {
			return err
		}
	}
	// All ledger and per-block asset effects are in this same fenced commit.
	// Artwork is exact at commit; whole-collection aggregation is queued
	// (collection-refresh) so it does not extend the global advisory lock.
	if err := e.refreshHistoryCollections(ctx, tx, historyPolicies); err != nil {
		return err
	}
	tr.mediaQueries = countMediaQueries(historyPolicies)
	if e.historyEnabled() && atTip {
		if _, err := tx.Exec(ctx, `UPDATE chain_history_cursor SET covered_slot=GREATEST(covered_slot,$1) WHERE chain='cardano'`, stableThrough); err != nil {
			return err
		}
	}
	if !atTip && len(blocks) > 0 {
		// The current active key still exists until Commit finishes. Give the
		// successor its own key so bounded backfill does not wait a minute.
		return e.enqueueDiscover(ctx, tx, "discover-next:"+j.ID, j.ID)
	}
	return nil
}

// liveDiscoverJobsSQL keeps the liveness probes, which run under the history
// lock, on the live part of the discovery queue. The order is the order of
// indexer_jobs_ready, which makes it the cheapest first row for EXISTS whatever
// the statistics say; OFFSET 0 keeps the kind condition from being pushed down
// to console_jobs_history_key. Both are needed: the planner overestimates this
// queue's live jobs and otherwise reads finished history or every live job.
const liveDiscoverJobsSQL = `(SELECT id,payload FROM indexer_jobs WHERE queue='chain-indexer-discover' AND finished_at IS NULL ORDER BY run_at,id OFFSET 0) live`

const discoverLiveSQL = `SELECT EXISTS(SELECT FROM ` + liveDiscoverJobsSQL + ` WHERE payload->>'kind'='chain-discover' AND id::text<>$1)`

// Cursor commits and kicks share this lock, so a recurring root cannot create
// another perpetual discovery chain alongside a continuation. Existing fanout
// drains normally: only the last live discovery job schedules a successor.
func (e *Engine) enqueueDiscover(ctx context.Context, tx pgx.Tx, key, current string) error {
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(714903519)"); err != nil {
		return err
	}
	if pending, err := e.metadataRepairPending(ctx, tx); err != nil {
		return err
	} else if pending {
		return e.enqueueMetadataRepair(ctx, tx, current)
	}
	if pending, err := venueBackfillPending(ctx, tx, current); err != nil || pending {
		return err
	}
	var active bool
	if err := tx.QueryRow(ctx, discoverLiveSQL, current).Scan(&active); err != nil {
		return err
	}
	if active {
		return nil
	}
	_, err := queue.Enqueue(ctx, tx, "chain-indexer-discover", Work{Kind: "chain-discover"}, key, 0)
	return err
}
func windowID(kind, key string, start, end, epoch int64) string {
	h := sha256.Sum256([]byte(fmt.Sprintf("%s:%s:%d:%d:%d", kind, key, start, end, epoch)))
	return hex.EncodeToString(h[:])
}
func Narrow(start, end int64) (int64, bool) {
	span := end - start
	if span <= MinimumWindowSpan {
		return end, false
	}
	if span > 250000 {
		return start + 250000, true
	}
	return start + span/2, true
}
