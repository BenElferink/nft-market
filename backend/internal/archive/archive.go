// Package archive stores selective original evidence in immutable private packs.
// Object operations are deliberately separate from the repository's SQL commits.
package archive

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/benelferink/nft-market/backend/internal/evidence"
)

const (
	MaxRecords       = 64
	MaxManifestBytes = 256 * 1024
	MaxRangeBytes    = evidence.MaxPayloadBytes + 64*1024
	MaxObjectBytes   = evidence.MaxPackBytes + MaxRecords*64*1024
	OperationTimeout = 30 * time.Second
)

var (
	ErrConflict       = errors.New("archive immutable object conflict")
	ErrLostClaim      = errors.New("archive claim expired or replaced")
	ErrDisabled       = errors.New("archive eviction disabled")
	ErrPinned         = errors.New("archive evidence pinned")
	ErrNeedsHydration = errors.New("archive dependency must be restored before pinning")
	hashPattern       = regexp.MustCompile(`^[a-f0-9]{64}$`)
	bucketPattern     = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,220}[a-z0-9]$`)
	generationPattern = regexp.MustCompile(`^[1-9][0-9]{0,18}$`)
)

type Policy struct{ Bucket, Prefix, Network string }

func (p Policy) Validate() error {
	if !bucketPattern.MatchString(p.Bucket) || strings.Contains(p.Bucket, "..") || p.Prefix == "" || len(p.Prefix) > 200 || !strings.HasSuffix(p.Prefix, "/") || strings.HasPrefix(p.Prefix, "/") || path.Clean(p.Prefix)+"/" != p.Prefix || strings.HasPrefix(p.Prefix, "../") || strings.ContainsAny(p.Prefix, "\\\x00?#:") {
		return errors.New("invalid private archive allowlist")
	}
	return (evidence.Key{Network: p.Network, Kind: evidence.Datum, Hash: strings.Repeat("0", 64)}).Validate()
}
func (p Policy) Object(bucket, object string) error {
	if err := p.Validate(); err != nil {
		return err
	}
	if bucket != p.Bucket || !strings.HasPrefix(object, p.Prefix) || len(object) > 1024 || path.Clean(object) != object || strings.ContainsAny(object, "\\\x00?#:") {
		return errors.New("archive object outside allowlist")
	}
	return nil
}

// Context retains the dependency and ledger origin of an already authenticated,
// application-required payload. It must not be manufactured from normalized JSON.
type Context struct {
	Reason        string    `json:"reason"`
	BlockSlot     int64     `json:"blockSlot"`
	TransactionID string    `json:"transactionId,omitempty"`
	Outref        string    `json:"outref,omitempty"`
	ObservedAt    time.Time `json:"observedAt"`
}

func validGeneration(s string) bool {
	if !generationPattern.MatchString(s) {
		return false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	return err == nil && n > 0
}
func (c Context) Validate() error {
	switch c.Reason {
	case "history", "order", "configuration", "pending", "replay", "repair":
	default:
		return errors.New("evidence selection reason required")
	}
	if c.BlockSlot < 0 || c.ObservedAt.IsZero() || c.ObservedAt.Unix() < 0 || (c.TransactionID != "" && !hashPattern.MatchString(c.TransactionID)) {
		return errors.New("invalid archive ledger context")
	}
	if c.Outref != "" {
		parts := strings.Split(c.Outref, "#")
		if len(parts) != 2 || !hashPattern.MatchString(parts[0]) || len(parts[1]) == 0 || len(parts[1]) > 5 {
			return errors.New("invalid archive outref")
		}
		for _, v := range parts[1] {
			if v < '0' || v > '9' {
				return errors.New("invalid archive outref")
			}
		}
		if _, err := strconv.ParseUint(parts[1], 10, 16); err != nil {
			return errors.New("invalid archive output index")
		}
		if len(parts[1]) > 1 && parts[1][0] == '0' || c.TransactionID != "" && c.TransactionID != parts[0] {
			return errors.New("archive outref identity mismatch")
		}
	}
	return nil
}

type Record struct {
	ID      int64
	Payload evidence.Payload
	Context Context
}
type Entry struct {
	Key                evidence.Key        `json:"key"`
	Provenance         evidence.Provenance `json:"provenance"`
	Context            Context             `json:"context"`
	Offset             uint64              `json:"offset"`
	Length             uint64              `json:"length"`
	UncompressedLength uint64              `json:"uncompressedLength"`
	SHA256             string              `json:"sha256"`
	CompressedSHA256   string              `json:"compressedSha256"`
}
type Manifest struct {
	SchemaVersion      uint32  `json:"schemaVersion"`
	Compression        string  `json:"compression"`
	Bucket             string  `json:"bucket"`
	Object             string  `json:"object"`
	Generation         string  `json:"generation"`
	PackSHA256         string  `json:"packSha256"`
	CompressedLength   uint64  `json:"compressedLength"`
	UncompressedLength uint64  `json:"uncompressedLength"`
	Entries            []Entry `json:"entries"`
}
type Object struct {
	Generation string
	Size       int64
}

// Objects must use conditional creation and immutable generation reads. No delete
// capability is exposed: live rows, retained backups and manifests retain objects.
type Objects interface {
	Create(context.Context, string, string, []byte) (Object, error)
	Range(context.Context, string, string, string, uint64, uint64) (Object, []byte, error)
}
type Batch struct {
	ID      string
	Token   int64
	Records []Record
}
type Stored struct {
	Payload  evidence.Payload
	Context  Context
	Locator  *evidence.Locator
	Manifest []byte
}
type Repository interface {
	Claim(context.Context) (*Batch, error)
	Complete(context.Context, Batch, Manifest, []byte, string, Object) error
	Fail(context.Context, Batch, string) error
	Lookup(context.Context, evidence.Key) (Stored, error)
}

func Digest(b []byte) string { v := sha256.Sum256(b); return hex.EncodeToString(v[:]) }
