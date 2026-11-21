package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/indexer"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/registry"
)

const (
	// protocolMemoTTL bounds the row read and the /config availability check to
	// one computation per instance per interval for requests the shared cache
	// does not absorb (credentialed or cache-bypassing reads). Tip status is
	// derived from the stored observation on every request, so the memo never
	// extends how stale a tip can look.
	protocolMemoTTL = 5 * time.Second
	// protocolComputeTimeout is the whole-computation deadline.
	protocolComputeTimeout = 3 * time.Second
	// protocolWaitMargin is how long past protocolComputeTimeout a waiter keeps
	// waiting for a computation that ignores its context before it gives up.
	protocolWaitMargin = 500 * time.Millisecond
	// protocolTipFreshness mirrors the console's two minute node-head bound.
	protocolTipFreshness = 2 * time.Minute
	// protocolTipFutureSkew tolerates small clock differences before an
	// observation is treated as invalid.
	protocolTipFutureSkew = 5 * time.Second
	maxJSSafeSlot         = 9007199254740991
)

// protocolVenues lists every value of the OpenAPI Venue enum, in enum order. A
// test keeps it equal to the contract.
var protocolVenues = []string{"aggro", "jpg-v2", "jpg-v3", "wayup", "flipr", "jamonbread", "crashr", "tokhun", "cnftio", "genesishouse", "tokenriot"}

// protocolActionOrder is the canonical order of market actions in responses.
var protocolActionOrder = []string{"buy", "unlist", "migrate", "acceptOffer", "cancelOffer", "settleAuction"}

type protocolTipObservation struct {
	Slot       int64
	ObservedAt time.Time
}

// protocolSnapshot is the raw, memoized result. A nil field is an unknown whose
// read failed; the response never turns an unknown into zero.
type protocolSnapshot struct {
	generatedAt      time.Time
	tip              *protocolTipObservation
	covered          *int64
	history          []store.ProtocolHistorySample
	liquidity        map[string]store.ProtocolVenueLiquidity
	liquidityOK      bool
	tradingAvailable bool
}

type protocolMemo struct {
	mu     sync.Mutex
	value  *protocolSnapshot
	at     time.Time
	flight *protocolFlight
}

type protocolFlight struct {
	done  chan struct{}
	value *protocolSnapshot
	err   error
	// abandoned is set under protocolMemo.mu when a waiter timed out.
	abandoned bool
}

// get returns the memoized snapshot, joining or starting the single in-flight
// computation when it has expired. The computation is detached from the first
// caller's cancellation so one canceled request cannot fail the others; it is
// bounded by its own deadline. Errors are never retained.
func (m *protocolMemo) get(ctx context.Context, now func() time.Time, compute func(context.Context) (*protocolSnapshot, error)) (*protocolSnapshot, error) {
	m.mu.Lock()
	if m.value != nil && now().Sub(m.at) < protocolMemoTTL && now().Sub(m.at) >= 0 {
		v := m.value
		m.mu.Unlock()
		return v, nil
	}
	flight := m.flight
	if flight == nil {
		flight = &protocolFlight{done: make(chan struct{})}
		m.flight = flight
		go func() {
			work, cancel := context.WithTimeout(context.WithoutCancel(ctx), protocolComputeTimeout)
			defer cancel()
			value, err := func() (v *protocolSnapshot, err error) {
				defer func() {
					if recover() != nil {
						v, err = nil, errors.New("protocol computation panicked")
					}
				}()
				return compute(work)
			}()
			m.mu.Lock()
			flight.value, flight.err = value, err
			// A flight a waiter already gave up on was superseded: it neither
			// stores a result nor clears its successor.
			if !flight.abandoned {
				if err == nil {
					m.value, m.at = value, now()
				}
				m.flight = nil
			}
			m.mu.Unlock()
			close(flight.done)
		}()
	}
	m.mu.Unlock()
	// A source that ignores its context must not block later requests: waiters
	// stop at the compute deadline plus a margin and the flight is superseded so
	// the next request starts a fresh computation.
	timer := time.NewTimer(protocolComputeTimeout + protocolWaitMargin)
	defer timer.Stop()
	select {
	case <-flight.done:
		return flight.value, flight.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		m.mu.Lock()
		flight.abandoned = true
		if m.flight == flight {
			m.flight = nil
		}
		m.mu.Unlock()
		slog.Error("protocol computation exceeded its deadline")
		return nil, unavailable("Protocol facts are temporarily unavailable.")
	}
}

// protocolHistorySample is one derived chain-tip history point. Stable target
// and distance follow the same rules as the live fields; the block hash is
// never part of it.
type protocolHistorySample struct {
	At               string  `json:"at"`
	ObservedSlot     *string `json:"observedSlot"`
	CoveredSlot      *string `json:"coveredSlot"`
	StableTargetSlot *string `json:"stableTargetSlot"`
	DistanceSlots    *string `json:"distanceSlots"`
}

// deriveProtocolHistory maps stored samples to the response, oldest first and at
// most store.ProtocolHistoryMaxSamples. Unknown or out-of-range slots are null.
func deriveProtocolHistory(history []store.ProtocolHistorySample) []protocolHistorySample {
	out := []protocolHistorySample{}
	if len(history) > store.ProtocolHistoryMaxSamples {
		history = history[len(history)-store.ProtocolHistoryMaxSamples:]
	}
	for _, h := range history {
		if h.At.IsZero() {
			continue
		}
		sample := protocolHistorySample{At: h.At.UTC().Format(time.RFC3339Nano)}
		covered := h.CoveredSlot
		if covered != nil && (*covered < 0 || *covered > maxJSSafeSlot) {
			covered = nil
		}
		if covered != nil {
			sample.CoveredSlot = slotString(*covered)
		}
		if h.TipSlot != nil && *h.TipSlot >= 0 && *h.TipSlot <= maxJSSafeSlot {
			sample.ObservedSlot = slotString(*h.TipSlot)
			stable := max(int64(0), *h.TipSlot-indexer.StabilitySlots)
			sample.StableTargetSlot = slotString(stable)
			if covered != nil {
				sample.DistanceSlots = slotString(max(int64(0), stable-*covered))
			}
		}
		out = append(out, sample)
	}
	return out
}

type protocolTip struct {
	Status           string  `json:"status"`
	ObservedSlot     *string `json:"observedSlot"`
	ObservedAt       *string `json:"observedAt"`
	StableTargetSlot *string `json:"stableTargetSlot"`
	CoveredSlot      *string `json:"coveredSlot"`
	DistanceSlots    *string `json:"distanceSlots"`
	StabilitySlots   int64   `json:"stabilitySlots"`
	// History is the bounded sampled chain-tip history, oldest first.
	History []protocolHistorySample `json:"history"`
}

func slotString(n int64) *string {
	s := strconv.FormatInt(n, 10)
	return &s
}

// deriveProtocolTip applies the console's node-head semantics. A missing,
// out-of-range or future observation is unavailable. An observation older than
// two minutes is stale: the last-seen slot and time remain visible, but the
// stable target and distance are withheld because an old head cannot establish
// current lag. Covered slot is an independent cursor fact and stays visible.
func deriveProtocolTip(obs *protocolTipObservation, covered *int64, now time.Time) protocolTip {
	tip := protocolTip{Status: "unavailable", StabilitySlots: indexer.StabilitySlots, History: []protocolHistorySample{}}
	if covered != nil && *covered >= 0 {
		tip.CoveredSlot = slotString(*covered)
	}
	if obs == nil || obs.Slot < 0 || obs.Slot > maxJSSafeSlot || obs.ObservedAt.IsZero() || obs.ObservedAt.After(now.Add(protocolTipFutureSkew)) {
		return tip
	}
	at := obs.ObservedAt.UTC().Format(time.RFC3339Nano)
	tip.ObservedSlot, tip.ObservedAt = slotString(obs.Slot), &at
	if now.Sub(obs.ObservedAt) > protocolTipFreshness {
		tip.Status = "stale"
		return tip
	}
	tip.Status = "ok"
	stable := max(int64(0), obs.Slot-indexer.StabilitySlots)
	tip.StableTargetSlot = slotString(stable)
	if covered != nil && *covered >= 0 {
		tip.DistanceSlots = slotString(max(int64(0), stable-*covered))
	}
	return tip
}

type protocolProfile struct {
	ID          string   `json:"id"`
	Role        string   `json:"role"`
	PaymentHash string   `json:"paymentHash"`
	Actions     []string `json:"actions"`
}

type protocolSales struct {
	Count          int64  `json:"count"`
	VolumeLovelace string `json:"volumeLovelace"`
}

type protocolLiquidity struct {
	ListingCount int64                    `json:"listingCount"`
	Sales        map[string]protocolSales `json:"sales"`
}

type protocolVenue struct {
	Venue     string             `json:"venue"`
	Status    string             `json:"status"`
	Actions   []string           `json:"actions"`
	Profiles  []protocolProfile  `json:"profiles"`
	Liquidity *protocolLiquidity `json:"liquidity"`
}

func enabledActions(actions map[string]bool) []string {
	out := []string{}
	for _, a := range protocolActionOrder {
		if actions[a] {
			out = append(out, a)
		}
	}
	return out
}

// deriveProtocolVenues builds one row per Venue enum value from the reviewed
// market-profile catalogue. A venue is disabled when it has no profile with an
// enabled action. Otherwise (and for Aggro, which has no catalogue profile since
// its contracts come from the installed release) it is pending until /config
// reports trading available, so the read never implies trading is live. Non-order roles never carry
// actions (the registry loader rejects them). A nil liquidity map means the
// aggregate failed and every venue reports null liquidity.
func deriveProtocolVenues(network string, profiles []registry.MarketProfile, tradingAvailable bool, liquidity map[string]store.ProtocolVenueLiquidity, liquidityOK bool) []protocolVenue {
	out := make([]protocolVenue, 0, len(protocolVenues))
	for _, venue := range protocolVenues {
		row := protocolVenue{Venue: venue, Actions: []string{}, Profiles: []protocolProfile{}}
		union := map[string]bool{}
		for _, p := range profiles {
			if p.Venue != venue || p.Network != network {
				continue
			}
			actions := enabledActions(p.Actions)
			for _, a := range actions {
				union[a] = true
			}
			row.Profiles = append(row.Profiles, protocolProfile{ID: p.ID, Role: p.Role, PaymentHash: p.PaymentHash, Actions: actions})
		}
		row.Actions = enabledActions(union)
		// Every submission is rejected while trading is unavailable, so a venue
		// with an executable profile (or Aggro) is only active once it is on.
		switch {
		case venue != "aggro" && len(row.Actions) == 0:
			row.Status = "disabled"
		case tradingAvailable:
			row.Status = "active"
		default:
			row.Status = "pending"
		}
		if liquidityOK {
			l := liquidity[venue]
			row.Liquidity = &protocolLiquidity{ListingCount: l.ListingCount, Sales: map[string]protocolSales{}}
			for _, w := range store.ProtocolWindows {
				s, ok := l.Sales[w.Key]
				if !ok {
					s = store.ProtocolSalesWindow{VolumeLovelace: "0"}
				}
				row.Liquidity.Sales[w.Key] = protocolSales{Count: s.Count, VolumeLovelace: s.VolumeLovelace}
			}
		}
		out = append(out, row)
	}
	return out
}

type protocolChain struct {
	Chain   string          `json:"chain"`
	Network string          `json:"network"`
	Tip     protocolTip     `json:"tip"`
	Venues  []protocolVenue `json:"venues"`
}

type protocolOverview struct {
	GeneratedAt string          `json:"generatedAt"`
	Chains      []protocolChain `json:"chains"`
}

func buildProtocolOverview(network string, snap *protocolSnapshot, now time.Time) protocolOverview {
	tip := deriveProtocolTip(snap.tip, snap.covered, now)
	tip.History = deriveProtocolHistory(snap.history)
	return protocolOverview{
		GeneratedAt: snap.generatedAt.UTC().Format(time.RFC3339),
		Chains: []protocolChain{{
			Chain:   "cardano",
			Network: network,
			Tip:     tip,
			Venues:  deriveProtocolVenues(network, registry.MarketProfilesList(), snap.tradingAvailable, snap.liquidity, snap.liquidityOK),
		}},
	}
}

// protocolSources is the seam between the read and its producers; production
// uses the server, tests substitute fakes. The rollup read touches only the
// database; tradingAvailable shares /config's logic, which with a live market
// and an installed release may consult the chain provider.
type protocolSources interface {
	rollup(context.Context) (*store.ProtocolRollup, error)
	tradingAvailable(context.Context) bool
}

type serverProtocolSources struct {
	s *Server
	r *http.Request
}

// rollup is one primary-key read of the row the broker keeps current.
func (p serverProtocolSources) rollup(ctx context.Context) (*store.ProtocolRollup, error) {
	return p.s.DB.ReadProtocolRollup(ctx)
}

// tradingAvailable is the value GET /config returns. With a live market and a
// release set, publicConfig may call the chain provider (Verify/ByUnit/Resolve);
// that runs under the computation's protocolComputeTimeout. Any failure,
// including a timeout, leaves executable venues pending: the read never implies
// trading is live when it is not established.
func (p serverProtocolSources) tradingAvailable(ctx context.Context) bool {
	value, err := p.s.publicConfig(p.r.Clone(ctx))
	if err != nil {
		return false
	}
	public, ok := value.(config.Public)
	return ok && public.TradingAvailable
}

// goContained runs fn on its own goroutine; a panic is recovered and reported
// through the returned error instead of crashing the process.
func goContained(wg *sync.WaitGroup, fn func() error) *error {
	var result error
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer func() {
			if recover() != nil {
				result = errors.New("protocol source panicked")
			}
		}()
		result = fn()
	}()
	return &result
}

// protocolLiquidityMaxAge bounds how stale a last-good aggregate may be before
// the read reports it unknown. The broker refreshes it every
// indexer.ProtocolLiquidityInterval (10 min), so three intervals of slack keep
// a normal cadence, or a few missed or failed refreshes, from showing null.
const protocolLiquidityMaxAge = 3 * indexer.ProtocolLiquidityInterval

// collectProtocol reads the rollup row and trading availability concurrently.
// Only chain data and registry facts leave this function. A missing row, a
// row for another network, an undecodable row or an expired aggregate become
// nulls; a failed row read (database unavailable) is the normal API error.
func collectProtocol(ctx context.Context, src protocolSources, network string) (*protocolSnapshot, error) {
	snap := &protocolSnapshot{generatedAt: time.Now()}
	var wg sync.WaitGroup
	var row *store.ProtocolRollup
	rowErr := goContained(&wg, func() (err error) { row, err = src.rollup(ctx); return })
	goContained(&wg, func() error { snap.tradingAvailable = src.tradingAvailable(ctx); return nil })
	wg.Wait()
	if *rowErr != nil && !errors.Is(*rowErr, store.ErrProtocolRollupInvalid) {
		slog.Error("protocol rollup unavailable", "error", *rowErr)
		return nil, unavailable("Protocol facts are temporarily unavailable.")
	}
	if *rowErr != nil {
		slog.Warn("protocol rollup row is not readable by this build")
		return snap, nil
	}
	if row == nil || row.Network != network {
		return snap, nil
	}
	if store.ValidProtocolTip(row.Tip) {
		snap.tip = &protocolTipObservation{Slot: row.Tip.Slot, ObservedAt: row.Tip.ObservedAt}
	}
	snap.covered = row.CoveredSlot
	snap.history = row.History
	if l := row.Liquidity; l != nil && l.Venues != nil && l.ComputedAt.After(snap.generatedAt.Add(-protocolLiquidityMaxAge)) {
		snap.liquidity, snap.liquidityOK = l.Venues, true
	}
	return snap, nil
}

func (s *Server) protocolOverview(r *http.Request) (any, error) {
	snap, err := s.protocolMemo.get(r.Context(), time.Now, func(ctx context.Context) (*protocolSnapshot, error) {
		return collectProtocol(ctx, serverProtocolSources{s, r}, s.Config.Public.Network)
	})
	if err != nil {
		return nil, err
	}
	return buildProtocolOverview(s.Config.Public.Network, snap, time.Now()), nil
}
