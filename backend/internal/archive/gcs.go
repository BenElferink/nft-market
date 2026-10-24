package archive

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strconv"

	"cloud.google.com/go/storage"
	"github.com/benelferink/nft-market/backend/internal/evidence"
	"google.golang.org/api/googleapi"
)

// GCS uses the caller's workload identity; it never creates buckets, ACLs, signed
// URLs or credentials. Operators must enforce private IAM and retain generations.
type GCS struct {
	Client *storage.Client
	Policy Policy
}

func (g GCS) Create(ctx context.Context, bucket, name string, body []byte) (Object, error) {
	if err := g.Policy.Object(bucket, name); err != nil {
		return Object{}, err
	}
	if g.Client == nil || len(body) == 0 || len(body) > MaxObjectBytes {
		return Object{}, errors.New("invalid archive create")
	}
	ctx, cancel := context.WithTimeout(ctx, OperationTimeout)
	defer cancel()
	obj := g.Client.Bucket(bucket).Object(name)
	writer := obj.If(storage.Conditions{DoesNotExist: true}).NewWriter(ctx)
	writer.ContentType = "application/octet-stream"
	writer.CacheControl = "private, no-store"
	writer.ChunkSize = 256 * 1024
	_, err := io.Copy(writer, bytes.NewReader(body))
	if err != nil {
		_ = writer.Close()
		return Object{}, err
	}
	err = writer.Close()
	if err != nil {
		var apiErr *googleapi.Error
		if !errors.As(err, &apiErr) || apiErr.Code != 412 {
			return Object{}, err
		}
		// Reconcile a prior successful create or ambiguous response, then the worker
		// verifies every byte from this observed immutable generation before commit.
		attrs, e := obj.Attrs(ctx)
		if e != nil {
			return Object{}, e
		}
		return Object{Generation: strconv.FormatInt(attrs.Generation, 10), Size: attrs.Size}, nil
	}
	attrs := writer.Attrs()
	return Object{Generation: strconv.FormatInt(attrs.Generation, 10), Size: attrs.Size}, nil
}
func (g GCS) Range(ctx context.Context, bucket, name, generation string, offset, length uint64) (Object, []byte, error) {
	if err := g.Policy.Object(bucket, name); err != nil {
		return Object{}, nil, err
	}
	if g.Client == nil || !validGeneration(generation) || length == 0 || length > MaxRangeBytes || offset > MaxObjectBytes || length > MaxObjectBytes-offset {
		return Object{}, nil, errors.New("invalid archive range")
	}
	gen, err := strconv.ParseInt(generation, 10, 64)
	if err != nil {
		return Object{}, nil, errors.New("invalid archive generation")
	}
	ctx, cancel := context.WithTimeout(ctx, OperationTimeout)
	defer cancel()
	obj := g.Client.Bucket(bucket).Object(name).Generation(gen)
	reader, err := obj.NewRangeReader(ctx, int64(offset), int64(length))
	if errors.Is(err, storage.ErrObjectNotExist) {
		return Object{}, nil, evidence.ErrUnavailable
	}
	if err != nil {
		return Object{}, nil, err
	}
	raw, err := io.ReadAll(io.LimitReader(reader, int64(length)+1))
	closeErr := reader.Close()
	if err != nil || closeErr != nil {
		return Object{}, nil, errors.Join(err, closeErr)
	}
	if uint64(len(raw)) != length {
		return Object{}, nil, errors.New("archive short range")
	}
	attrs, err := obj.Attrs(ctx)
	if err != nil {
		return Object{}, nil, err
	}
	return Object{Generation: strconv.FormatInt(attrs.Generation, 10), Size: attrs.Size}, raw, nil
}
