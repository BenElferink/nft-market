package provider

import (
	"context"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/evidence"
)

// LedgerQueries uses the freshly verified configured ledger. A lagging index,
// archive or retained history cannot implement this signing/submission seam.
// Resolve may return fewer rows for spent refs; callers must bind the full set.
type LedgerQueries interface {
	Resolve(context.Context, []cardano.Ref) ([]cardano.UTxO, error)
	Protocol(context.Context) (Protocol, error)
	Tip(context.Context) (int64, error)
}
type AddressQueries interface {
	ResolveAddresses(context.Context, []string) ([]cardano.UTxO, error)
}
type DatumReader interface {
	Datum(context.Context, string) (string, error)
}
type Evaluator interface {
	Evaluate(context.Context, string) ([]Evaluation, error)
}

// Submitter sends the original validated signed envelope. An ambiguous response
// must retain its body hash; it never authorizes re-signing or automatic replay.
type Submitter interface {
	Submit(context.Context, string) (string, error)
}

var (
	_ LedgerQueries   = (*Client)(nil)
	_ AddressQueries  = (*Client)(nil)
	_ DatumReader     = (*Client)(nil)
	_ Evaluator       = (*Client)(nil)
	_ Submitter       = (*Client)(nil)
	_ evidence.Reader = (*Client)(nil)
)

// Fence matches the current durable job ID/monotonic claim token. A source
// leader must have one non-expired fence and compare it inside every SQL commit;
// a process-local mutex or a successful stream read is not ownership.
type Fence struct {
	JobID string `json:"jobId"`
	Token int64  `json:"token"`
}

// Checkpoint is the durable ordinary-block point, not the last received event.
// Point=nil, Height=-1 means origin; CoveredSlot can advance across a stable
// empty interval without inventing a block hash. Keep the existing watch hash
// and 2160-slot confirmation rule. SchemaVersion versions this transport
// contract and MUST NOT implicitly change a production watch fingerprint.
type Checkpoint struct {
	Network       string `json:"network"`
	WatchHash     string `json:"watchHash"`
	SchemaVersion uint32 `json:"schemaVersion"`
	Point         *Point `json:"point"`
	Height        int64  `json:"height"`
	CoveredSlot   int64  `json:"coveredSlot"`
	Fence         Fence  `json:"fence"`
}

type ChainDirection string

const (
	ChainForward  ChainDirection = "forward"
	ChainBackward ChainDirection = "backward"
)

// OriginalBlock carries only native, unwrapped block CBOR to the authoritative
// decoder. BlockType is the pinned gOuroboros NtC block type, not an inferred
// normalized-protobuf era. Original.Key binds network/header hash; the decoder
// must verify header/body hashes, ancestor, height and slot before committing.
type OriginalBlock struct {
	BlockType uint
	Height    int64
	Point     Point
	Ancestor  string
	Original  evidence.Payload
}

// On backward events RollbackTo is the RETAINED ancestor (nil means origin),
// never the header of a removed block. The Adder adapter translates Undo/Reset
// distinctly and preserves the source post-action Tip, which can be a historical
// cursor. The independent stability head is proved separately. A rollback across
// committed evidence freezes affected work for explicit recovery; no silent SQL rewind.
type ChainEvent struct {
	Direction  ChainDirection
	Block      *OriginalBlock
	RollbackTo *Point
	Tip        Point
}

// ChainSource supplies original native blocks when the explicitly enabled source
// passes its capability gates. Open proves the configured network and intersects
// the exact saved checkpoint. A native stream never substitutes normalized JSON
// or protobuf for original CBOR. The indexer separately retains verified Ogmios
// JSON fallback at the durable checkpoint; that path leaves originals unknown.
type ChainSource interface {
	Open(context.Context, Checkpoint) (ChainStream, error)
}

// ImmutableSlots is 3k/f for k=2160 and f=0.05: a point this far behind an
// independently proved head can no longer be rolled back. It is unrelated to
// the indexer's 2160-slot confirmation depth.
const ImmutableSlots int64 = 129600

// CheckpointProof records that this process proved a checkpoint and, with the
// independent head of that proof, that the point is immutable.
type CheckpointProof struct {
	Point  Point
	Height int64
	Tip    Point
}

// ProvenChainSource is an optional ChainSource capability. OpenProven behaves
// as Open, but may skip the opening Ogmios checkpoint proof when the caller's
// proof matches the checkpoint exactly and is at least ImmutableSlots deep.
// Otherwise it performs the full proof; a proof never causes an error.
type ProvenChainSource interface {
	OpenProven(ctx context.Context, cp Checkpoint, proof CheckpointProof) (ChainStream, error)
}

// Next is lossless, bounded by event count AND bytes, and cancellation-aware.
// Acknowledge happens only AFTER one fenced SQL transaction commits all effects,
// durable queued work and checkpoint. A failed commit is never acknowledged;
// an ambiguous acknowledgement replays idempotently from the durable point.
// Close must stop/drain bounded work and return errors; no best-effort drops.
// Network/object I/O must remain outside SQL transactions.
type ChainStream interface {
	Next(context.Context) (ChainEvent, error)
	Acknowledge(context.Context, Checkpoint) error
	Close() error
}

// SessionWaiter is an optional ChainStream capability reporting how long the
// open waited for the shared provider session slot.
type SessionWaiter interface{ SessionWait() time.Duration }
