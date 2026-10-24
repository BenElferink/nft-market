// Package evidence defines the byte identity shared by provider and archive
// adapters. Integrity checks do not establish canonical chain membership.
package evidence

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
)

const SchemaVersion = 1
const MaxPayloadBytes = 8_000_000
const MaxPackBytes = 16 * 1024 * 1024

type Kind string

const (
	Block           Kind = "block"
	Transaction     Kind = "transaction"
	TransactionBody Kind = "transaction-body"
	WitnessSet      Kind = "witness-set"
	AuxiliaryData   Kind = "auxiliary-data"
	Datum           Kind = "datum"
)

// Hash is the block header hash, datum hash, or transaction BODY hash for a
// transaction/component. Network is part of the identity, including in caches.
type Key struct {
	Network string `json:"network"`
	Kind    Kind   `json:"kind"`
	Hash    string `json:"hash"`
}

var hashPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
var sourcePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

func (k Key) Validate() error {
	if k.Network != "mainnet" && k.Network != "preprod" && k.Network != "preview" {
		return errors.New("invalid evidence network")
	}
	if !hashPattern.MatchString(k.Hash) {
		return errors.New("invalid evidence hash")
	}
	switch k.Kind {
	case Block, Transaction, TransactionBody, WitnessSet, AuxiliaryData, Datum:
		return nil
	default:
		return errors.New("invalid evidence kind")
	}
}

// Source is a logical adapter ID, never a credential-bearing endpoint. BlockHash
// and TransactionIndex bind components to their original ledger position. A full
// Transaction payload is allowed only for a separately observed original wire
// envelope; block.Transactions()[i].Cbor() may synthesize that envelope.
type Provenance struct {
	Source           string  `json:"source"`
	BlockHash        string  `json:"blockHash"`
	TransactionIndex *uint32 `json:"transactionIndex"`
}

// Payload contains captured ORIGINAL bytes. Nil/missing payload means unknown;
// empty bytes are never valid evidence. JSON/base64 preserves bytes, not their
// authenticity. The reader must also check the requested key, trusted digest,
// provenance and canonical ledger identity before a consumer acts on them.
type Payload struct {
	SchemaVersion uint32     `json:"schemaVersion"`
	Key           Key        `json:"key"`
	CBOR          []byte     `json:"cbor"`
	SHA256        string     `json:"sha256"`
	Provenance    Provenance `json:"provenance"`
}

// Capture copies a bounded wire payload without decoding or re-encoding it.
// Call only after authenticating its source and ledger identity. It must never
// be used to promote JSON projections or re-encoded CBOR into original evidence.
func Capture(k Key, raw []byte, provenance Provenance) (Payload, error) {
	if len(raw) == 0 || len(raw) > MaxPayloadBytes {
		return Payload{}, errors.New("invalid evidence payload size")
	}
	sum := sha256.Sum256(raw)
	p := Payload{SchemaVersion: SchemaVersion, Key: k, CBOR: raw, SHA256: hex.EncodeToString(sum[:]), Provenance: provenance}
	if err := p.Verify(); err != nil {
		return Payload{}, err
	}
	p.CBOR = append([]byte(nil), raw...)
	if provenance.TransactionIndex != nil {
		n := *provenance.TransactionIndex
		p.Provenance.TransactionIndex = &n
	}
	return p, nil
}

// Verify checks bounded transport integrity and metadata shape only. It does
// not authenticate ledger hashes, source provenance or canonical chain membership.
func (p Payload) Verify() error {
	if p.SchemaVersion != SchemaVersion {
		return errors.New("unsupported evidence schema")
	}
	if err := p.Key.Validate(); err != nil {
		return err
	}
	if len(p.CBOR) == 0 || len(p.CBOR) > MaxPayloadBytes {
		return errors.New("invalid evidence payload size")
	}
	if !sourcePattern.MatchString(p.Provenance.Source) || (p.Provenance.BlockHash != "" && !hashPattern.MatchString(p.Provenance.BlockHash)) || (p.Provenance.TransactionIndex != nil && p.Provenance.BlockHash == "") {
		return errors.New("invalid evidence provenance")
	}
	if p.Key.Kind == Block && (p.Provenance.BlockHash != p.Key.Hash || p.Provenance.TransactionIndex != nil) {
		return errors.New("invalid block evidence provenance")
	}
	if (p.Key.Kind == TransactionBody || p.Key.Kind == WitnessSet || p.Key.Kind == AuxiliaryData) && (p.Provenance.BlockHash == "" || p.Provenance.TransactionIndex == nil) {
		return errors.New("missing block component provenance")
	}
	sum := sha256.Sum256(p.CBOR)
	if p.SHA256 != hex.EncodeToString(sum[:]) {
		return errors.New("evidence checksum mismatch")
	}
	return nil
}

var ErrUnavailable = errors.New("original evidence unavailable")

// Reader returns ErrUnavailable for absent/unknown bytes, never an empty success
// or reconstructed JSON. Corruption and identity mismatches are errors. The
// SQL/archive reader verifies a trusted locator before returning the same bytes.
type Reader interface {
	ReadEvidence(context.Context, Key) (Payload, error)
}

// Locator addresses one independently compressed record in an immutable private
// object generation. Offset/Length refer to compressed bytes; SHA256 covers the
// original uncompressed CBOR. ManifestSHA256 binds the generation, schema,
// network, key and provenance. A locator is not a public or signed URL.
// Archive I/O, immutable manifests and retention live in internal/archive and
// internal/store; this package only defines the byte-identity contract.
type Locator struct {
	Compression        string     `json:"compression"`
	Key                Key        `json:"key"`
	SchemaVersion      uint32     `json:"schemaVersion"`
	Bucket             string     `json:"bucket"`
	Object             string     `json:"object"`
	Generation         string     `json:"generation"`
	Offset             uint64     `json:"offset"`
	Length             uint64     `json:"length"`
	UncompressedLength uint64     `json:"uncompressedLength"`
	SHA256             string     `json:"sha256"`
	ManifestSHA256     string     `json:"manifestSha256"`
	Provenance         Provenance `json:"provenance"`
}
