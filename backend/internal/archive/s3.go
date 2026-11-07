package archive

import (
	"context"
	"errors"
	"github.com/benelferink/nft-market/backend/internal/objectstore"
)

// S3 stores immutable, checksum-verified versions; it exposes no deletion.
type S3 struct {
	Store  *objectstore.Store
	Policy Policy
}

func (s S3) Create(ctx context.Context, bucket, key string, body []byte) (Object, error) {
	if err := s.Policy.Object(bucket, key); err != nil {
		return Object{}, err
	}
	if s.Store == nil || bucket != s.Store.Bucket || len(body) == 0 || len(body) > MaxObjectBytes {
		return Object{}, errors.New("invalid archive create")
	}
	loc, err := s.Store.PutBytes(ctx, key, body, "application/octet-stream")
	return Object{VersionID: loc.VersionID, Size: loc.Size}, err
}
func (s S3) Range(ctx context.Context, bucket, key, version string, offset, length uint64) (Object, []byte, error) {
	if err := s.Policy.Object(bucket, key); err != nil {
		return Object{}, nil, err
	}
	if s.Store == nil || bucket != s.Store.Bucket || length == 0 || length > MaxRangeBytes || offset > MaxObjectBytes || length > MaxObjectBytes-offset {
		return Object{}, nil, errors.New("invalid archive range")
	}
	ctx, cancel := context.WithTimeout(ctx, OperationTimeout)
	defer cancel()
	size, raw, err := s.Store.Range(ctx, bucket, key, version, offset, length, MaxObjectBytes)
	return Object{VersionID: version, Size: size}, raw, err
}
