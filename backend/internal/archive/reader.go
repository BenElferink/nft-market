package archive

import (
	"context"
	"errors"
	"reflect"

	"github.com/benelferink/nft-market/backend/internal/evidence"
)

type Reader struct {
	Repository Repository
	Objects    Objects
	Policy     Policy
}

func (r Reader) ReadEvidence(ctx context.Context, key evidence.Key) (evidence.Payload, error) {
	if err := r.Policy.Validate(); err != nil {
		return evidence.Payload{}, err
	}
	if key.Validate() != nil || key.Network != r.Policy.Network {
		return evidence.Payload{}, errors.New("archive evidence identity mismatch")
	}
	ctx, cancel := context.WithTimeout(ctx, OperationTimeout)
	defer cancel()
	if r.Repository == nil {
		return evidence.Payload{}, evidence.ErrUnavailable
	}
	stored, err := r.Repository.Lookup(ctx, key)
	if err != nil {
		return evidence.Payload{}, err
	}
	if len(stored.Payload.CBOR) > 0 {
		if stored.Payload.Key != key {
			return evidence.Payload{}, errors.New("hot evidence identity mismatch")
		}
		if err = stored.Payload.Verify(); err != nil {
			return evidence.Payload{}, err
		}
		// Returned data owns its memory, including the optional provenance index.
		return evidence.Capture(stored.Payload.Key, stored.Payload.CBOR, stored.Payload.Provenance)
	}
	return r.ReadArchived(ctx, key, stored)
}

// ReadArchived deliberately ignores a hot copy. Restore proofs use this path to
// demonstrate actual object recovery before any conditional SQL payload eviction.
func (r Reader) ReadArchived(ctx context.Context, key evidence.Key, stored Stored) (evidence.Payload, error) {
	if r.Objects == nil || stored.Locator == nil {
		return evidence.Payload{}, evidence.ErrUnavailable
	}
	if key.Validate() != nil || key.Network != r.Policy.Network || stored.Locator.Key != key {
		return evidence.Payload{}, errors.New("archive evidence identity mismatch")
	}
	ctx, cancel := context.WithTimeout(ctx, OperationTimeout)
	defer cancel()
	loc := *stored.Locator
	m, err := ParseManifest(r.Policy, stored.Manifest, loc.ManifestSHA256)
	if err != nil {
		return evidence.Payload{}, err
	}
	expected, err := m.Locator(key, loc.ManifestSHA256)
	if err != nil || !reflect.DeepEqual(expected, loc) {
		return evidence.Payload{}, errors.New("archive locator not covered by manifest")
	}
	obj, raw, err := r.Objects.Range(ctx, loc.Bucket, loc.Object, loc.Generation, loc.Offset, loc.Length)
	if err != nil {
		return evidence.Payload{}, err
	}
	if obj.Generation != loc.Generation || obj.Size < 0 || uint64(obj.Size) != m.CompressedLength {
		return evidence.Payload{}, errors.New("archive generation or object size mismatch")
	}
	p, err := readRecord(m, loc, raw)
	if err != nil {
		return evidence.Payload{}, err
	}
	if stored.Payload.SHA256 != p.SHA256 || !reflect.DeepEqual(stored.Payload.Provenance, p.Provenance) || !reflect.DeepEqual(stored.Context, manifestContext(m, key)) {
		return evidence.Payload{}, errors.New("archive SQL provenance mismatch")
	}
	return p, nil
}
func manifestContext(m Manifest, key evidence.Key) Context {
	for _, e := range m.Entries {
		if e.Key == key {
			return e.Context
		}
	}
	return Context{}
}
