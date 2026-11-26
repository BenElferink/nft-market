package provider

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os/exec"
	"sync"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/evidence"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/blinklabs-io/gouroboros/cbor"
	"github.com/blinklabs-io/gouroboros/ledger"
	"github.com/blinklabs-io/gouroboros/protocol/blockfetch"
)

var ErrChainSourceUnavailable = errors.New("authoritative native source unavailable")
var ErrChainSourceYield = errors.New("authoritative native source yielded provider capacity")
var ErrChainSourceEvidence = errors.New("invalid authoritative native source evidence")

// ErrChainSourceThrottled marks a bridge resource-exhausted answer. It is always
// joined with the AdmissionError cooldown, so retry handling is unchanged.
var ErrChainSourceThrottled = errors.New("authoritative native source throttled")
var ErrChainCheckpointContradiction = errors.New("durable chain point no longer intersects; explicit recovery required")

type AdderSource struct{ Client *Client }

// Fixed, non-secret names of the steps of AdderSource.openStream.
const (
	OpenPhaseProof        = "proof"         // independent Ogmios checkpoint proof
	OpenPhaseSpawn        = "spawn"         // bridge process start
	OpenPhaseRequestRate  = "request_rate"  // utxorpc request-rate admission
	OpenPhaseBridgeVerify = "bridge_verify" // bridge genesis verification
	OpenPhaseSession      = "session"       // utxorpc shared session slot
	OpenPhaseBridgeOpen   = "bridge_open"   // bridge stream open
)

// OpenPhaseError records which open step failed. It changes no error identity
// (Unwrap) and exposes only a fixed phase name.
type OpenPhaseError struct {
	Phase string
	Err   error
	// SessionWait is how long the shared session slot was awaited; set only
	// on the session phase.
	SessionWait time.Duration
}

func (e OpenPhaseError) Error() string { return e.Err.Error() }
func (e OpenPhaseError) Unwrap() error { return e.Err }

// OpenPhase returns the failed open step, or "" when err carries none.
func OpenPhase(err error) string {
	var p OpenPhaseError
	if errors.As(err, &p) {
		return p.Phase
	}
	return ""
}

// OpenSessionWait returns the slot wait recorded on a failed open, or 0.
func OpenSessionWait(err error) time.Duration {
	var p OpenPhaseError
	if errors.As(err, &p) {
		return p.SessionWait
	}
	return 0
}

// adderProcessBudget bounds the bridge child from its spawn.
const adderProcessBudget = 7 * time.Second

func inPhase(phase string, err error) error {
	if err == nil {
		return nil
	}
	return OpenPhaseError{Phase: phase, Err: err}
}

func NewConfiguredChainSource(c *Client) (ChainSource, error) {
	if c.Config.HistorySource != "adder" {
		return nil, nil
	}
	if err := config.ValidateChainSource(&c.Config); err != nil {
		return nil, err
	}
	return &AdderSource{Client: c}, nil
}

type bridgeCommand struct {
	Op        string `json:"op"`
	URL       string `json:"url,omitempty"`
	Key       string `json:"key,omitempty"`
	KeyHeader string `json:"keyHeader,omitempty"`
	Magic     uint32 `json:"magic,omitempty"`
	Point     *Point `json:"point,omitempty"`
}
type bridgeFrame struct {
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
	Action string `json:"action,omitempty"`
	Native []byte `json:"native,omitempty"`
	Tip    *Point `json:"tip,omitempty"`
	Reset  *Point `json:"reset,omitempty"`
}

type adderStream struct {
	client       *Client
	initial      Checkpoint
	lease        *AdmissionLease
	sessionWait  time.Duration
	cancel       context.CancelFunc
	done         chan struct{}
	encoder      *json.Encoder
	scanner      *bufio.Scanner
	mu           sync.Mutex
	physicalOnce sync.Once
	closeOnce    sync.Once
	closeErr     error
	deadline     time.Time
	delivered    map[Point]int64
	acknowledged *Checkpoint
	// lastDelivered is the newest forward block, the only point a successor
	// may open from. successor streams must adopt their consumer's fence once.
	lastDelivered *Point
	successor     bool
	adopted       bool
	sqlTime       time.Duration
}

func validateSourceCheckpoint(cp Checkpoint, network string) error {
	if cp.Network != network || cp.SchemaVersion != evidence.SchemaVersion || !cardano.Hash.MatchString(cp.WatchHash) || cp.Height < -1 || cp.CoveredSlot < 0 || cp.Fence.JobID == "" || cp.Fence.Token <= 0 {
		return ErrChainSourceEvidence
	}
	if cp.Height == -1 {
		if cp.Point != nil {
			return ErrChainSourceEvidence
		}
	} else if cp.Point == nil || cp.Point.Slot < 0 || !cardano.Hash.MatchString(cp.Point.Hash) {
		return ErrChainSourceEvidence
	}
	return nil
}

// VerifyChainCheckpoint proves the independent Ogmios ledger's network and
// exact durable point. Every open and fallback calls it, except a native
// discovery open that reuses its own immutable proof (OpenProven). A configured
// network string or old cached provider identity never authenticates a native
// endpoint.
func (c *Client) VerifyChainCheckpoint(ctx context.Context, cp Checkpoint) error {
	if err := validateSourceCheckpoint(cp, c.Config.Public.Network); err != nil {
		return err
	}
	ctx = WithAdmissionClass(ctx, AdmissionIngestion)
	s, err := c.Connect(ctx)
	if err != nil {
		return errors.Join(ErrChainSourceUnavailable, err)
	}
	defer s.Close()
	genesis, err := s.Call(ctx, "queryNetwork/genesisConfiguration", store.Document{"era": "shelley"})
	if err != nil {
		return errors.Join(ErrChainSourceUnavailable, err)
	}
	if store.Number(genesis, "networkMagic") != int64(c.Config.Public.NetworkMagic) {
		return ErrChainSourceEvidence
	}
	var point any = "origin"
	if cp.Point != nil {
		point = store.Document{"slot": cp.Point.Slot, "id": cp.Point.Hash}
	}
	r, err := s.Call(ctx, "findIntersection", store.Document{"points": []any{point}})
	if err != nil {
		return errors.Join(ErrChainSourceUnavailable, err)
	}
	if cp.Point == nil {
		if r["intersection"] != "origin" {
			return ErrChainCheckpointContradiction
		}
	} else {
		p, _ := r["intersection"].(map[string]any)
		if store.Number(p, "slot") != cp.Point.Slot || store.String(p, "id") != cp.Point.Hash {
			return ErrChainCheckpointContradiction
		}
	}
	return nil
}

// OpenSuccessor implements SuccessorChainSource. It skips only the opening
// checkpoint proof, and only at the last block prev delivered.
func (a *AdderSource) OpenSuccessor(ctx context.Context, cp Checkpoint, prev ChainStream) (ChainStream, error) {
	p, ok := prev.(*adderStream)
	if !ok || p.client != a.Client || cp.Point == nil {
		return nil, ErrChainSourceEvidence
	}
	p.mu.Lock()
	last, delivered := p.lastDelivered, p.delivered[*cp.Point]
	initial := p.initial
	p.mu.Unlock()
	if last == nil || *last != *cp.Point || delivered != cp.Height || cp.Network != initial.Network || cp.WatchHash != initial.WatchHash || cp.SchemaVersion != initial.SchemaVersion {
		return nil, ErrChainSourceEvidence
	}
	s, err := a.open(ctx, cp, false)
	if err != nil {
		return nil, err
	}
	s.(*adderStream).successor = true
	return s, nil
}

func (a *AdderSource) Open(ctx context.Context, cp Checkpoint) (ChainStream, error) {
	return a.open(ctx, cp, true)
}

// OpenProven skips only the opening Ogmios checkpoint proof, and only when the
// supplied proof matches the checkpoint exactly and its point lay at least
// ImmutableSlots behind the proof's independent head. Every other case runs the
// full proof. Bridge genesis verification and all commit-time proofs still run.
func (a *AdderSource) OpenProven(ctx context.Context, cp Checkpoint, proof CheckpointProof) (ChainStream, error) {
	prove := !(cp.Point != nil && proof.Point == *cp.Point && proof.Height == cp.Height &&
		proof.Tip.Slot-cp.Point.Slot >= ImmutableSlots)
	return a.open(ctx, cp, prove)
}

func (a *AdderSource) open(ctx context.Context, cp Checkpoint, prove bool) (ChainStream, error) {
	c := a.Client
	if err := validateSourceCheckpoint(cp, c.Config.Public.Network); err != nil {
		return nil, err
	}
	if err := config.ValidateChainSource(&c.Config); err != nil {
		return nil, err
	}
	return a.openStream(ctx, cp, prove)
}

// openStream shares the transport implementation with the isolated test
// binary. Production enters only through open's full qualification checks.
// prove=false skips only VerifyChainCheckpoint.
func (a *AdderSource) openStream(ctx context.Context, cp Checkpoint, prove bool) (ChainStream, error) {
	c := a.Client
	ctx = WithAdmissionClass(ctx, AdmissionIngestion)
	if prove {
		if err := c.VerifyChainCheckpoint(ctx, cp); err != nil {
			return nil, inPhase(OpenPhaseProof, err)
		}
	}
	// The shared session slot comes first: the child's seven-second process
	// budget (its own six-second stop and seven-second force-exit are timed from
	// spawn) must not be spent waiting for the slot, the request rate or verify.
	sessionStart := time.Now()
	lease, err := c.AcquireProviderSession(ctx, "utxorpc")
	sessionWait := time.Since(sessionStart)
	if err != nil {
		return nil, OpenPhaseError{Phase: OpenPhaseSession, Err: err, SessionWait: sessionWait}
	}
	base := ctx
	deadline := time.Now().Add(adderProcessBudget)
	if lease != nil {
		base = lease.Context()
		if d := lease.Deadline(); !d.IsZero() && d.Before(deadline) {
			deadline = d
		}
	}
	processCtx, cancel := context.WithDeadline(base, deadline)
	cmd := exec.CommandContext(processCtx, c.Config.AdderBridgePath)
	cmd.WaitDelay = time.Second
	// Do not inherit application secrets. Credentials travel only in the private
	// protocol pipe, never command-line arguments, environment or log output.
	cmd.Env = []string{"LANG=C"}
	// done closes when the child has ended; if it never started, abort closes it.
	// The expiry hook is bound before Start and closes over it, so expiry can
	// never release the SQL row while the child is still being killed.
	done := make(chan struct{})
	abort := func(err error) (ChainStream, error) {
		cancel()
		close(done)
		_ = lease.Close()
		return nil, err
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return abort(ErrChainSourceUnavailable)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return abort(ErrChainSourceUnavailable)
	}
	cmd.Stderr = io.Discard
	lease.OnExpireChecked(func() error { cancel(); <-done; return nil })
	if err = cmd.Start(); err != nil {
		return abort(inPhase(OpenPhaseSpawn, ErrChainSourceUnavailable))
	}
	s := &adderStream{client: c, initial: cp, lease: lease, sessionWait: sessionWait, cancel: cancel, done: done, encoder: json.NewEncoder(stdin), scanner: bufio.NewScanner(stdout), delivered: map[Point]int64{}}
	s.deadline, _ = processCtx.Deadline()
	s.scanner.Buffer(make([]byte, 4096), 12_000_000)
	go func() { _ = cmd.Wait(); close(done) }()
	failed := true
	defer func() {
		if failed {
			_ = s.Close()
		}
	}()
	// A lease that expired mid-open is a lost lease, not a bridge outage.
	lost := func(err error) error {
		if lease != nil && ctx.Err() == nil && lease.Context().Err() != nil {
			return ErrAdmissionLeaseLost
		}
		return err
	}
	release, err := c.AcquireAdmission(ctx, "utxorpc")
	if err != nil {
		return nil, inPhase(OpenPhaseRequestRate, err)
	}
	_, err = s.exchange(ctx, bridgeCommand{Op: "verify", URL: c.Config.UTxORPCURL, Key: c.Config.UTxORPCKey, KeyHeader: c.Config.UTxORPCKeyHeader, Magic: c.Config.Public.NetworkMagic})
	release()
	if err != nil {
		return nil, inPhase(OpenPhaseBridgeVerify, lost(err))
	}
	if _, err = s.exchange(ctx, bridgeCommand{Op: "open", Point: cp.Point}); err != nil {
		return nil, inPhase(OpenPhaseBridgeOpen, lost(err))
	}
	failed = false
	return s, nil
}

func (s *adderStream) exchange(ctx context.Context, q bridgeCommand) (bridgeFrame, error) {
	stop := context.AfterFunc(ctx, s.closePhysical)
	defer stop()
	if err := s.encoder.Encode(q); err != nil {
		return bridgeFrame{}, ErrChainSourceUnavailable
	}
	if !s.scanner.Scan() {
		if ctx.Err() != nil {
			return bridgeFrame{}, ctx.Err()
		}
		if errors.Is(s.scanner.Err(), bufio.ErrTooLong) {
			return bridgeFrame{}, ErrChainSourceEvidence
		}
		return bridgeFrame{}, ErrChainSourceUnavailable
	}
	var f bridgeFrame
	if json.Unmarshal(s.scanner.Bytes(), &f) != nil {
		return f, ErrChainSourceEvidence
	}
	if !f.OK {
		if f.Error == "resource-exhausted" {
			// Persist shared backpressure even if the caller was canceled while
			// receiving the response. Never relabel quota as outage/yield: either
			// would allow fallback or committing an incomplete captured prefix.
			cooldownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if s.client == nil {
				return f, ErrAdmissionUnavailable
			}
			if err := s.client.admissionCooldown(cooldownCtx, "utxorpc", 30*time.Second); err != nil {
				return f, err
			}
			return f, errors.Join(ErrChainSourceThrottled, AdmissionError{RetryAfter: 30 * time.Second})
		}
		if f.Error == "unavailable" {
			return f, ErrChainSourceUnavailable
		}
		return f, ErrChainSourceEvidence
	}
	return f, nil
}

func (s *adderStream) Next(ctx context.Context) (ChainEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if time.Until(s.deadline) < 500*time.Millisecond {
		return ChainEvent{}, ErrChainSourceYield
	}
	sqlStart := time.Now()
	err := s.lease.Check(ctx)
	s.sqlTime += time.Since(sqlStart)
	if err != nil {
		return ChainEvent{}, errors.Join(ErrChainSourceYield, err)
	}
	f, err := s.exchange(ctx, bridgeCommand{Op: "next"})
	if err != nil {
		return ChainEvent{}, err
	}
	sqlStart = time.Now()
	err = s.lease.RecordStreamFrame(ctx)
	s.sqlTime += time.Since(sqlStart)
	if err != nil {
		if errors.Is(err, ErrAdmissionLeaseLost) {
			return ChainEvent{}, errors.Join(ErrChainSourceYield, err)
		}
		// A failed atomic metric statement is not ordinary turn expiry or an
		// upstream outage. Preserve the failure; do not admit a fallback/prefix.
		return ChainEvent{}, err
	}
	if nativeUndoCrossesCheckpoint(f, s.initial) {
		return ChainEvent{}, ErrChainCheckpointContradiction
	}
	e, err := decodeNativeFrameWithAncestor(f, s.initial.Network, func(hash string, height int64) *Point {
		if s.initial.Point != nil && s.initial.Point.Hash == hash && s.initial.Height == height {
			p := *s.initial.Point
			return &p
		}
		for p, h := range s.delivered {
			if p.Hash == hash && h == height {
				point := p
				return &point
			}
		}
		return nil
	})
	if err == nil {
		s.recordDelivery(e)
	}
	return e, err
}

// recordDelivery tracks delivered blocks for Acknowledge and the newest one for
// OpenSuccessor. The caller holds s.mu. A successor may open only at a forward
// block delivered after the newest backward event: a rollback point is never a
// successor start.
func (s *adderStream) recordDelivery(e ChainEvent) {
	if e.Block != nil {
		s.delivered[e.Block.Point] = e.Block.Height
		point := e.Block.Point
		s.lastDelivered = &point
	} else if e.Direction == ChainBackward {
		s.lastDelivered = nil
	}
}

func decodeNativeFrame(f bridgeFrame, network string) (ChainEvent, error) {
	return decodeNativeFrameWithAncestor(f, network, nil)
}

// Classify a proved removal of committed evidence before attempting to resolve
// an unknown retained parent. An unavailable parent must not hide a deep Undo
// behind a generic format error and leave the prior loyalty watermark usable.
func nativeUndoCrossesCheckpoint(f bridgeFrame, cp Checkpoint) bool {
	if f.Action != "undo" || cp.Point == nil || cp.Height < 0 {
		return false
	}
	var wrapped blockfetch.WrappedBlock
	if consumed, err := cbor.Decode(f.Native, &wrapped); err != nil || consumed != len(f.Native) || wrapped.Type > ledger.BlockTypeConway {
		return false
	}
	b, err := ledger.NewBlockFromCbor(wrapped.Type, wrapped.RawBlock)
	if err != nil || b.BlockNumber() > math.MaxInt64 {
		return false
	}
	height := int64(b.BlockNumber())
	if wrapped.Type == ledger.BlockTypeByronEbb && height == cp.Height && b.PrevHash().String() == cp.Point.Hash {
		return false
	}
	return height <= cp.Height
}

func decodeNativeFrameWithAncestor(f bridgeFrame, network string, lookup func(string, int64) *Point) (ChainEvent, error) {
	bad := ErrChainSourceEvidence
	if f.Tip == nil || f.Tip.Slot < 0 || (!cardano.Hash.MatchString(f.Tip.Hash) && !(f.Tip.Slot == 0 && f.Tip.Hash == "")) {
		return ChainEvent{}, bad
	}
	e := ChainEvent{Tip: *f.Tip}
	if f.Action == "reset" {
		if f.Reset == nil || f.Reset.Slot < 0 || (!cardano.Hash.MatchString(f.Reset.Hash) && !(f.Reset.Slot == 0 && f.Reset.Hash == "")) {
			return e, bad
		}
		if (f.Tip.Slot == f.Reset.Slot) != (f.Tip.Hash == f.Reset.Hash) {
			return e, bad
		}
		e.Direction = ChainBackward
		if f.Reset.Hash != "" {
			p := *f.Reset
			e.RollbackTo = &p
		}
		return e, nil
	}
	if (f.Action != "apply" && f.Action != "undo") || len(f.Native) == 0 || len(f.Native) > evidence.MaxPayloadBytes {
		return e, bad
	}
	var wrapped blockfetch.WrappedBlock
	if consumed, err := cbor.Decode(f.Native, &wrapped); err != nil || consumed != len(f.Native) || wrapped.Type > ledger.BlockTypeConway {
		return e, bad
	}
	b, err := ledger.NewBlockFromCbor(wrapped.Type, wrapped.RawBlock)
	if err != nil || b.BlockNumber() > math.MaxInt64 || b.SlotNumber() > math.MaxInt64 {
		return e, bad
	}
	if f.Action == "undo" {
		// Undo names a REMOVED block. Resolve its retained ancestor from
		// authenticated known points. The post-action chain tip is preserved
		// separately: it can be ahead of the retained stream cursor.
		parentHeight := int64(b.BlockNumber()) - 1
		if wrapped.Type == ledger.BlockTypeByronEbb {
			parentHeight++
		}
		var retained *Point
		if lookup != nil {
			retained = lookup(b.PrevHash().String(), parentHeight)
		}
		if retained == nil && f.Tip.Hash == b.PrevHash().String() {
			p := *f.Tip
			retained = &p
		}
		if retained == nil || retained.Hash != b.PrevHash().String() {
			return e, bad
		}
		e.Direction = ChainBackward
		e.RollbackTo = retained
		return e, nil
	}
	if f.Tip.Slot < int64(b.SlotNumber()) || (f.Tip.Slot == int64(b.SlotNumber())) != (f.Tip.Hash == b.Hash().String()) {
		return e, bad
	}
	payload, err := evidence.Capture(evidence.Key{Network: network, Kind: evidence.Block, Hash: b.Hash().String()}, wrapped.RawBlock, evidence.Provenance{Source: "adder-utxorpc", BlockHash: b.Hash().String()})
	if err != nil {
		return e, bad
	}
	e.Direction = ChainForward
	e.Block = &OriginalBlock{BlockType: wrapped.Type, Height: int64(b.BlockNumber()), Point: Point{Slot: int64(b.SlotNumber()), Hash: b.Hash().String()}, Ancestor: b.PrevHash().String(), Original: payload}
	return e, nil
}

// SessionWait is how long the open waited for the shared session slot.
func (s *adderStream) SessionWait() time.Duration { return s.sessionWait }

func (s *adderStream) closePhysical() { s.physicalOnce.Do(func() { s.cancel(); <-s.done }) }

// Close stops the actual process/socket before releasing its SQL admission
// lease. Captured validation state remains for a post-commit local ACK.
func (s *adderStream) Close() error {
	s.closeOnce.Do(func() { s.closePhysical(); s.closeErr = s.lease.Close() })
	return s.closeErr
}
func (s *adderStream) Acknowledge(ctx context.Context, cp Checkpoint) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validateSourceCheckpoint(cp, s.initial.Network); err != nil {
		return err
	}
	if s.successor && !s.adopted {
		return ErrChainSourceEvidence
	}
	if cp.WatchHash != s.initial.WatchHash || cp.Fence != s.initial.Fence || cp.Height < s.initial.Height || cp.CoveredSlot < s.initial.CoveredSlot {
		return ErrChainSourceEvidence
	}
	if cp.Height == s.initial.Height {
		if (cp.Point == nil) != (s.initial.Point == nil) || cp.Point != nil && *cp.Point != *s.initial.Point {
			return ErrChainSourceEvidence
		}
	} else if cp.Point == nil || s.delivered[*cp.Point] != cp.Height {
		return ErrChainSourceEvidence
	}
	if s.acknowledged != nil {
		return ErrChainSourceEvidence
	}
	copyCP := cp
	s.acknowledged = &copyCP
	return nil
}

// StreamSQLTime implements StreamSQLTimer.
func (s *adderStream) StreamSQLTime() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sqlTime
}

// AdoptFence implements FenceAdopter for a successor stream.
func (s *adderStream) AdoptFence(cp Checkpoint) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.successor || s.adopted || s.acknowledged != nil {
		return ErrChainSourceEvidence
	}
	if err := validateSourceCheckpoint(cp, s.initial.Network); err != nil {
		return err
	}
	if cp.WatchHash != s.initial.WatchHash || cp.SchemaVersion != s.initial.SchemaVersion || cp.Height != s.initial.Height || cp.CoveredSlot != s.initial.CoveredSlot ||
		(cp.Point == nil) != (s.initial.Point == nil) || cp.Point != nil && *cp.Point != *s.initial.Point {
		return ErrChainSourceEvidence
	}
	s.initial.Fence = cp.Fence
	s.adopted = true
	return nil
}

var _ ChainSource = (*AdderSource)(nil)
var _ SuccessorChainSource = (*AdderSource)(nil)
var _ ChainStream = (*adderStream)(nil)
