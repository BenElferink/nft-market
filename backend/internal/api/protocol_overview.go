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
	// protocolMemoTTL bounds node, cursor and aggregate reads to one computation
	// per instance per interval, whatever the request or cache-miss volume.
	protocolMemoTTL = 15 * time.Second
	// protocolComputeTimeout is the whole-computation deadline; each store
	// aggregate additionally carries its own shorter bound.
	protocolComputeTimeout = 8 * time.Second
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
			if err == nil {
				m.value, m.at = value, now()
			}
			m.flight = nil
			m.mu.Unlock()
			close(flight.done)
		}()
	}
	m.mu.Unlock()
	select {
	case <-flight.done:
		return flight.value, flight.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type protocolTip struct {
	Status           string  `json:"status"`
	ObservedSlot     *string `json:"observedSlot"`
	ObservedAt       *string `json:"observedAt"`
	StableTargetSlot *string `json:"stableTargetSlot"`
	CoveredSlot      *string `json:"coveredSlot"`
	DistanceSlots    *string `json:"distanceSlots"`
	StabilitySlots   int64   `json:"stabilitySlots"`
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
	tip := protocolTip{Status: "unavailable", StabilitySlots: indexer.StabilitySlots}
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
	return protocolOverview{
		GeneratedAt: snap.generatedAt.UTC().Format(time.RFC3339),
		Chains: []protocolChain{{
			Chain:   "cardano",
			Network: network,
			Tip:     deriveProtocolTip(snap.tip, snap.covered, now),
			Venues:  deriveProtocolVenues(network, registry.MarketProfilesList(), snap.tradingAvailable, snap.liquidity, snap.liquidityOK),
		}},
	}
}

// protocolSources is the seam between the read and its producers; production
// uses the server, tests substitute fakes.
type protocolSources interface {
	tip(context.Context) (*protocolTipObservation, error)
	coveredSlot(context.Context) (*int64, error)
	liquidity(context.Context) (map[string]store.ProtocolVenueLiquidity, error)
	tradingAvailable(context.Context) bool
}

type serverProtocolSources struct {
	s *Server
	r *http.Request
}

// tip uses the broker clock path of GET /chain/context: the verified network
// clock and bounded live block tip. The observation time is the broker's clock.
func (p serverProtocolSources) tip(ctx context.Context) (*protocolTipObservation, error) {
	if p.s.Provider == nil {
		return nil, errors.New("provider unavailable")
	}
	if err := p.s.verify(ctx); err != nil {
		return nil, err
	}
	c, err := p.s.Provider.ChainContext(ctx)
	if err != nil {
		return nil, err
	}
	slot, slotErr := strconv.ParseInt(c.BlockSlot, 10, 64)
	ms, msErr := strconv.ParseInt(c.UnixTimeMS, 10, 64)
	if slotErr != nil || msErr != nil || c.Network != p.s.Config.Public.Network {
		return nil, errors.New("invalid chain context")
	}
	return &protocolTipObservation{Slot: slot, ObservedAt: time.UnixMilli(ms)}, nil
}
func (p serverProtocolSources) coveredSlot(ctx context.Context) (*int64, error) {
	return p.s.DB.ProtocolCoveredSlot(ctx)
}
func (p serverProtocolSources) liquidity(ctx context.Context) (map[string]store.ProtocolVenueLiquidity, error) {
	return p.s.DB.ProtocolLiquidity(ctx)
}

// tradingAvailable is the value GET /config returns. Any failure leaves Aggro
// pending: the read never implies trading is live when it is not established.
func (p serverProtocolSources) tradingAvailable(ctx context.Context) bool {
	value, err := p.s.publicConfig(p.r.Clone(ctx))
	if err != nil {
		return false
	}
	public, ok := value.(config.Public)
	return ok && public.TradingAvailable
}

// collectProtocol reads the independent facts concurrently. Only chain data and
// registry facts leave this function: failures are logged, never returned to
// the caller, and become nulls. If every source fails the computation fails so
// the normal API error path is used.
func collectProtocol(ctx context.Context, src protocolSources) (*protocolSnapshot, error) {
	snap := &protocolSnapshot{generatedAt: time.Now()}
	var wg sync.WaitGroup
	var tipErr, coveredErr, liquidityErr error
	wg.Add(3)
	go func() { defer wg.Done(); snap.tip, tipErr = src.tip(ctx) }()
	go func() { defer wg.Done(); snap.covered, coveredErr = src.coveredSlot(ctx) }()
	go func() { defer wg.Done(); snap.liquidity, liquidityErr = src.liquidity(ctx) }()
	wg.Wait()
	if tipErr != nil && coveredErr != nil && liquidityErr != nil {
		slog.Error("protocol overview unavailable", "tip", tipErr, "covered", coveredErr, "liquidity", liquidityErr)
		return nil, unavailable("Protocol facts are temporarily unavailable.")
	}
	if tipErr != nil {
		slog.Warn("protocol tip unavailable", "error", tipErr)
		snap.tip = nil
	}
	if coveredErr != nil {
		slog.Warn("protocol covered slot unavailable", "error", coveredErr)
		snap.covered = nil
	}
	snap.liquidityOK = liquidityErr == nil
	if !snap.liquidityOK {
		slog.Warn("protocol liquidity unavailable", "error", liquidityErr)
		snap.liquidity = nil
	}
	snap.tradingAvailable = src.tradingAvailable(ctx)
	return snap, nil
}

func (s *Server) protocolOverview(r *http.Request) (any, error) {
	snap, err := s.protocolMemo.get(r.Context(), time.Now, func(ctx context.Context) (*protocolSnapshot, error) {
		return collectProtocol(ctx, serverProtocolSources{s, r})
	})
	if err != nil {
		return nil, err
	}
	return buildProtocolOverview(s.Config.Public.Network, snap, time.Now()), nil
}
