package provider

// This entrypoint exists ONLY in the provider test binary. Normal builds have
// no diagnostic constructor or qualification override.
import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/store"
)

const FiniteReplayScopeForTest = "NFT-203-one-finite-replay-v1"
const FiniteUTxOResourceForTest = "d70e5dcd-0b39-4be5-a963-4df320f3a904"
const FiniteOgmiosResourceForTest = "5d3f8fec-e36b-4156-b024-cb56826759b5"

var errFiniteReplay = errors.New("finite replay refused")

type FiniteReplayPermitForTest struct {
	Scope          string    `json:"scope"`
	Native         bool      `json:"native"`
	ExpiresAt      time.Time `json:"expiresAt"`
	UTxOResource   string    `json:"utxoResource"`
	OgmiosResource string    `json:"ogmiosResource"`
}
type FiniteReplayStatsForTest struct {
	Turns         int     `json:"turns"`
	UTxOCalls     int     `json:"utxoCalls"`
	OgmiosCalls   int     `json:"ogmiosCalls"`
	Upgrades      int     `json:"upgrades"`
	Blocks        int     `json:"blocks"`
	OriginalBytes int     `json:"originalBytes"`
	Opens         []Point `json:"opens"`
	Acknowledged  []Point `json:"acknowledged"`
	Failure       string  `json:"failure,omitempty"`
}
type FiniteReplayGuardForTest struct {
	mu        sync.Mutex
	deadline  time.Time
	permit    FiniteReplayPermitForTest
	stats     FiniteReplayStatsForTest
	originals []OriginalBlock
}

func NewFiniteReplayGuardForTest(ctx context.Context, p FiniteReplayPermitForTest) (*FiniteReplayGuardForTest, error) {
	deadline, ok := ctx.Deadline()
	now := time.Now()
	if !ok || deadline.Sub(now) <= 0 || deadline.Sub(now) > 75*time.Second || p.Scope != FiniteReplayScopeForTest || p.ExpiresAt.Before(deadline) || p.ExpiresAt.After(now.Add(30*time.Minute)) || p.UTxOResource != FiniteUTxOResourceForTest || p.OgmiosResource != FiniteOgmiosResourceForTest {
		return nil, errFiniteReplay
	}
	return &FiniteReplayGuardForTest{deadline: deadline, permit: p}, nil
}
func (g *FiniteReplayGuardForTest) take(kind string, n int) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if n < 0 || !time.Now().Before(g.deadline) {
		return errFiniteReplay
	}
	var count *int
	limit := 0
	switch kind {
	case "turn":
		count = &g.stats.Turns
		limit = 2
	case "utxorpc":
		count = &g.stats.UTxOCalls
		limit = 4
	case "ogmios":
		count = &g.stats.OgmiosCalls
		limit = 8
	case "upgrade":
		count = &g.stats.Upgrades
		limit = 4
	case "block":
		count = &g.stats.Blocks
		limit = 4
	case "bytes":
		count = &g.stats.OriginalBytes
		limit = 16000000
	default:
		return errFiniteReplay
	}
	if n > limit-*count {
		return errFiniteReplay
	}
	if (kind == "utxorpc" || kind == "ogmios") && g.stats.UTxOCalls+g.stats.OgmiosCalls+n > 12 {
		return errFiniteReplay
	}
	*count += n
	return nil
}
func (g *FiniteReplayGuardForTest) Stats() FiniteReplayStatsForTest {
	g.mu.Lock()
	defer g.mu.Unlock()
	s := g.stats
	s.Opens = append([]Point(nil), s.Opens...)
	s.Acknowledged = append([]Point(nil), s.Acknowledged...)
	return s
}
func (g *FiniteReplayGuardForTest) Originals() []OriginalBlock {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]OriginalBlock(nil), g.originals...)
}
func (g *FiniteReplayGuardForTest) Source(c *Client, db *store.DB) (ChainSource, error) {
	if c == nil || db == nil || db.Pool == nil || c.Config.HistorySource != "adder" || c.Config.UTxORPCOriginalCBOR || c.Config.UTxORPCMeteringVerified || c.Config.Public.Network != "mainnet" || c.Config.Public.NetworkMagic != 764824073 || !c.Config.ProviderAdmission.Required {
		return nil, errFiniteReplay
	}
	sql := db.Pool.Config().ConnConfig
	if sql.Host != "127.0.0.1" || sql.Database != "aggro_go_ci" {
		return nil, errFiniteReplay
	}
	if err := config.ValidateChainSourceEndpoint(&c.Config); err != nil {
		return nil, errFiniteReplay
	}
	if g.permit.Native {
		if c.Config.UTxORPCURL != "https://cardano-mainnet.utxorpc-m1.demeter.run" || c.Config.OgmiosURL != "wss://cardano-mainnet-v7.ogmios-m1.dmtr.host" || c.Config.UTxORPCKeyHeader != "dmtr-api-key" || c.Config.UTxORPCKey == "" || c.Config.OgmiosKey == "" {
			return nil, errFiniteReplay
		}
	} else {
		for _, endpoint := range []string{c.Config.UTxORPCURL, c.Config.OgmiosURL} {
			u, err := url.Parse(endpoint)
			if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" {
				return nil, errFiniteReplay
			}
		}
	}
	c.Admission = &finiteReplayAdmission{DB: db, guard: g}
	c.HTTP = &http.Client{Transport: finiteReplayUpgrade{base: &http.Transport{Proxy: nil}, expected: HTTPURL(c.Config.OgmiosURL), guard: g}, CheckRedirect: func(*http.Request, []*http.Request) error { return errFiniteReplay }}
	return &finiteReplaySource{source: &AdderSource{Client: c}, guard: g, db: db, config: c.Config}, nil
}

type finiteReplayAdmission struct {
	*store.DB
	guard *FiniteReplayGuardForTest
}

func (a *finiteReplayAdmission) ReserveProviderRequest(ctx context.Context, p store.AdmissionPort, class int16, limit int) (store.AdmissionDecision, error) {
	if p.Provider != "utxorpc" {
		return store.AdmissionDecision{}, errFiniteReplay
	}
	if err := a.guard.take("utxorpc", 1); err != nil {
		return store.AdmissionDecision{}, err
	}
	return a.DB.ReserveProviderRequest(ctx, p, class, limit)
}
func (a *finiteReplayAdmission) RecordProviderMetric(ctx context.Context, p store.AdmissionPort, kind string, n int) error {
	if kind == "call" {
		if p.Provider != "ogmios" || n != 1 {
			return errFiniteReplay
		}
		if err := a.guard.take("ogmios", n); err != nil {
			return err
		}
	}
	return a.DB.RecordProviderMetric(ctx, p, kind, n)
}

type finiteReplayUpgrade struct {
	base     http.RoundTripper
	expected string
	guard    *FiniteReplayGuardForTest
}

func (t finiteReplayUpgrade) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Method != "GET" || r.URL.String() != t.expected {
		return nil, errFiniteReplay
	}
	if err := t.guard.take("upgrade", 1); err != nil {
		return nil, err
	}
	return t.base.RoundTrip(r)
}

type finiteReplaySource struct {
	config config.Config
	source *AdderSource
	guard  *FiniteReplayGuardForTest
	db     *store.DB
}

func (s *finiteReplaySource) Open(ctx context.Context, cp Checkpoint) (ChainStream, error) {
	c := s.source.Client.Config
	if c.UTxORPCURL != s.config.UTxORPCURL || c.OgmiosURL != s.config.OgmiosURL || c.AdderBridgePath != s.config.AdderBridgePath || c.UTxORPCKeyHeader != s.config.UTxORPCKeyHeader || c.UTxORPCKey != s.config.UTxORPCKey || c.OgmiosKey != s.config.OgmiosKey || c.Public.Network != "mainnet" || c.Public.NetworkMagic != 764824073 {
		return nil, errFiniteReplay
	}
	deadline, ok := ctx.Deadline()
	if !ok || deadline.After(s.guard.deadline) || s.source.Client.Config.UTxORPCOriginalCBOR || s.source.Client.Config.UTxORPCMeteringVerified {
		return nil, errFiniteReplay
	}
	if err := validateSourceCheckpoint(cp, s.source.Client.Config.Public.Network); err != nil || cp.Point == nil {
		return nil, errFiniteReplay
	}
	if err := s.guard.take("turn", 1); err != nil {
		return nil, err
	}
	s.guard.mu.Lock()
	s.guard.stats.Opens = append(s.guard.stats.Opens, *cp.Point)
	s.guard.mu.Unlock()
	// The full production Open remains gated. This test-only source has already
	// validated its explicit permit, false flags, endpoints and disposable SQL.
	stream, err := s.source.openStream(ctx, cp, true)
	if err != nil {
		return nil, errFiniteReplay
	}
	return &finiteReplayStream{ChainStream: stream, guard: s.guard, db: s.db}, nil
}

type finiteReplayStream struct {
	delivered int
	ChainStream
	guard *FiniteReplayGuardForTest
	db    *store.DB
}

func (s *finiteReplayStream) Next(ctx context.Context) (ChainEvent, error) {
	// An explicit test-only finite sample boundary, not a provider timeout or
	// error conversion. Do not dispatch a third original read in this turn.
	if s.delivered == 2 {
		return ChainEvent{}, ErrChainSourceYield
	}
	event, err := s.ChainStream.Next(ctx)
	// Never let ambiguous unavailable/auth/quota results become a successful
	// prefix or activate the engine's normal outage fallback. Only the exact
	// deliberate near-deadline yield is accepted, not an errors.Join variant.
	if err != nil {
		if err == ErrChainSourceYield {
			return event, err
		}
		s.guard.mu.Lock()
		s.guard.stats.Failure = "stream_unknown"
		if errors.Is(err, ErrChainSourceUnavailable) {
			s.guard.stats.Failure = "stream_unavailable"
		}
		if errors.Is(err, ErrChainSourceEvidence) {
			s.guard.stats.Failure = "stream_evidence"
		}
		if errors.Is(err, ErrAdmissionLeaseLost) {
			s.guard.stats.Failure = "stream_lease_lost"
		}
		s.guard.mu.Unlock()
		return ChainEvent{}, errFiniteReplay
	}
	if event.Block != nil {
		if s.guard.take("block", 1) != nil || s.guard.take("bytes", len(event.Block.Original.CBOR)) != nil {
			return ChainEvent{}, errFiniteReplay
		}
	}
	if event.Block != nil {
		s.guard.mu.Lock()
		s.guard.originals = append(s.guard.originals, *event.Block)
		s.delivered++
		s.guard.mu.Unlock()
	}
	return event, nil
}
func (s *finiteReplayStream) Acknowledge(ctx context.Context, cp Checkpoint) error {
	if cp.Point == nil {
		return errFiniteReplay
	}
	var height, slot int64
	var hash string
	if s.db.Pool.QueryRow(ctx, `SELECT height,slot,block_hash FROM chain_history_cursor WHERE chain='cardano'`).Scan(&height, &slot, &hash) != nil || height != cp.Height || slot != cp.Point.Slot || hash != cp.Point.Hash {
		return errFiniteReplay
	}
	if err := s.ChainStream.Acknowledge(ctx, cp); err != nil {
		return errFiniteReplay
	}
	s.guard.mu.Lock()
	s.guard.stats.Acknowledged = append(s.guard.stats.Acknowledged, *cp.Point)
	s.guard.mu.Unlock()
	return nil
}
