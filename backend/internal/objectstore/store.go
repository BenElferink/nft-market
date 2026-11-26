// Package objectstore binds immutable S3 versions to verified payload checksums.
// It deliberately exposes no deletion API: incomplete reachability cannot purge.
package objectstore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
	"github.com/benelferink/nft-market/backend/internal/awsidentity"
)

const MaxUploadBytes int64 = 256 * 1024 * 1024

var ErrConflict = errors.New("immutable object identity conflicts")

// ErrNotFound reports that no current version of a key exists.
var ErrNotFound = errors.New("object not found")
var bucketName = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
var digest = regexp.MustCompile(`^[a-f0-9]{64}$`)

type Locator struct {
	Bucket    string `json:"bucket"`
	Key       string `json:"key"`
	VersionID string `json:"versionId"`
	SHA256    string `json:"sha256"`
	Size      int64  `json:"size"`
}

func ValidVersionID(v string) bool {
	if v == "" || v == "null" || len(v) > 1024 || !utf8.ValidString(v) || strings.TrimSpace(v) == "" {
		return false
	}
	for _, r := range v {
		if r < 32 || r == 127 {
			return false
		}
	}
	return true
}
func (l Locator) Validate() error {
	if !bucketName.MatchString(l.Bucket) || strings.Contains(l.Bucket, "..") || net.ParseIP(l.Bucket) != nil || strings.HasSuffix(l.Bucket, "--x-s3") || l.Key == "" || len(l.Key) > 1024 || path.Clean(l.Key) != l.Key || strings.HasPrefix(l.Key, "/") || strings.HasPrefix(l.Key, "../") || strings.ContainsAny(l.Key, "\\\x00?#:") || !ValidVersionID(l.VersionID) || !digest.MatchString(l.SHA256) || l.Size <= 0 || l.Size > MaxUploadBytes {
		return errors.New("invalid immutable object locator")
	}
	return nil
}

type API interface {
	PutObject(context.Context, *s3.PutObjectInput, ...func(*s3.Options)) (*s3.PutObjectOutput, error)
	HeadObject(context.Context, *s3.HeadObjectInput, ...func(*s3.Options)) (*s3.HeadObjectOutput, error)
	GetObject(context.Context, *s3.GetObjectInput, ...func(*s3.Options)) (*s3.GetObjectOutput, error)
}

type Store struct {
	Client         API
	Bucket, Prefix string
}

func Open(ctx context.Context, bucket, prefix string) (*Store, func(), error) {
	return open(ctx, bucket, prefix, awsidentity.LoadRenderConfig)
}

// OpenConns is Open with conns (1..awsidentity.MaxConns) concurrent requests
// instead of 4.
func OpenConns(ctx context.Context, bucket, prefix string, conns int) (*Store, func(), error) {
	return open(ctx, bucket, prefix, func(ctx context.Context) (aws.Config, error) {
		return awsidentity.LoadRenderConfigConns(ctx, conns)
	})
}

func open(ctx context.Context, bucket, prefix string, load func(context.Context) (aws.Config, error)) (*Store, func(), error) {
	s := &Store{Bucket: bucket, Prefix: prefix}
	if err := s.checkKey(prefix + "probe"); err != nil {
		return nil, nil, err
	}
	cfg, err := load(ctx)
	if err != nil {
		return nil, nil, err
	}
	s.Client = s3.NewFromConfig(cfg)
	return s, func() {
		if c, ok := cfg.HTTPClient.(interface{ CloseIdleConnections() }); ok {
			c.CloseIdleConnections()
		}
	}, nil
}
func (s *Store) checkKey(key string) error {
	probe := Locator{Bucket: s.Bucket, Key: key, VersionID: "validated", SHA256: strings.Repeat("0", 64), Size: 1}
	if probe.Validate() != nil || s.Prefix == "" || !strings.HasSuffix(s.Prefix, "/") || path.Clean(s.Prefix)+"/" != s.Prefix || !strings.HasPrefix(key, s.Prefix) {
		return errors.New("object outside configured bucket/prefix")
	}
	return nil
}
func (s *Store) Check(l Locator) error {
	if l.Validate() != nil || l.Bucket != s.Bucket {
		return errors.New("object locator outside configured bucket")
	}
	return s.checkKey(l.Key)
}
func (s *Store) PutBytes(ctx context.Context, key string, body []byte, mime string) (Locator, error) {
	h := sha256.Sum256(body)
	return s.Put(ctx, key, bytes.NewReader(body), int64(len(body)), hex.EncodeToString(h[:]), mime)
}
func (s *Store) Put(ctx context.Context, key string, body io.ReadSeeker, size int64, sha, mime string) (Locator, error) {
	l := Locator{Bucket: s.Bucket, Key: key, VersionID: "pending", SHA256: sha, Size: size}
	if s.Client == nil || body == nil || s.Check(l) != nil {
		return Locator{}, errors.New("invalid immutable object upload")
	}
	raw, _ := hex.DecodeString(sha)
	checksum := base64.StdEncoding.EncodeToString(raw)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	result, err := s.Client.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(s.Bucket), Key: aws.String(key), Body: body, ContentLength: aws.Int64(size), ContentType: aws.String(mime), CacheControl: aws.String("private, no-store"), IfNoneMatch: aws.String("*"), ChecksumAlgorithm: types.ChecksumAlgorithmSha256, ChecksumSHA256: aws.String(checksum), ServerSideEncryption: types.ServerSideEncryptionAes256})
	if err != nil {
		var api smithy.APIError
		if !errors.As(err, &api) || api.ErrorCode() != "PreconditionFailed" {
			return Locator{}, errors.New("immutable object upload failed")
		}
		// Only creation recovery may discover the current version. Pin it immediately
		// and verify checksum/size; normal reads always require an exact version.
		existing, e := s.Client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(s.Bucket), Key: aws.String(key), ChecksumMode: types.ChecksumModeEnabled})
		if e != nil || existing == nil || aws.ToInt64(existing.ContentLength) != size || aws.ToString(existing.ChecksumSHA256) != checksum {
			return Locator{}, ErrConflict
		}
		l.VersionID = aws.ToString(existing.VersionId)
	} else {
		if result == nil || aws.ToString(result.ChecksumSHA256) != checksum {
			return Locator{}, ErrConflict
		}
		l.VersionID = aws.ToString(result.VersionId)
	}
	if s.Check(l) != nil {
		return Locator{}, ErrConflict
	}
	if err = s.VerifyMetadata(ctx, l); err != nil {
		return Locator{}, err
	}
	return l, nil
}
func (s *Store) VerifyMetadata(ctx context.Context, l Locator) error {
	if s.Client == nil || s.Check(l) != nil {
		return errors.New("invalid immutable object verification")
	}
	raw, _ := hex.DecodeString(l.SHA256)
	got, err := s.Client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(l.Bucket), Key: aws.String(l.Key), VersionId: aws.String(l.VersionID), ChecksumMode: types.ChecksumModeEnabled})
	if err != nil || got == nil || aws.ToBool(got.DeleteMarker) || aws.ToString(got.VersionId) != l.VersionID || aws.ToInt64(got.ContentLength) != l.Size || aws.ToString(got.ChecksumSHA256) != base64.StdEncoding.EncodeToString(raw) {
		return ErrConflict
	}
	return nil
}

// Copy verifies the exact downloaded bytes; ETag is never a checksum authority.
func (s *Store) Copy(ctx context.Context, l Locator, to io.Writer) error {
	if s.Client == nil || s.Check(l) != nil || to == nil {
		return errors.New("invalid immutable object read")
	}
	got, err := s.Client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(l.Bucket), Key: aws.String(l.Key), VersionId: aws.String(l.VersionID), ChecksumMode: types.ChecksumModeEnabled})
	if err != nil {
		return errors.New("immutable object unavailable")
	}
	if got == nil || got.Body == nil {
		return ErrConflict
	}
	defer got.Body.Close()
	if aws.ToBool(got.DeleteMarker) || aws.ToString(got.VersionId) != l.VersionID || aws.ToInt64(got.ContentLength) != l.Size {
		return ErrConflict
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(to, h), io.LimitReader(got.Body, l.Size+1))
	if err != nil || n != l.Size || hex.EncodeToString(h.Sum(nil)) != l.SHA256 {
		return ErrConflict
	}
	return nil
}

// ReadCurrent reads the current version of a small immutable object whose
// version was not recorded, verifying the bytes against the stored SHA-256
// checksum. Keys are written once (If-None-Match), so the current version is the
// only version. It never reads more than max bytes.
func (s *Store) ReadCurrent(ctx context.Context, key string, max int64) ([]byte, error) {
	if s.Client == nil || max < 1 || s.checkKey(key) != nil {
		return nil, errors.New("invalid object read")
	}
	got, err := s.Client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(s.Bucket), Key: aws.String(key), ChecksumMode: types.ChecksumModeEnabled})
	if err != nil {
		var missing *types.NoSuchKey
		if errors.As(err, &missing) {
			return nil, ErrNotFound
		}
		return nil, errors.New("object unavailable")
	}
	if got == nil || got.Body == nil {
		return nil, ErrConflict
	}
	defer got.Body.Close()
	if aws.ToBool(got.DeleteMarker) || aws.ToInt64(got.ContentLength) > max || aws.ToString(got.ChecksumSHA256) == "" {
		return nil, ErrConflict
	}
	body, err := io.ReadAll(io.LimitReader(got.Body, max+1))
	if err != nil || int64(len(body)) > max {
		return nil, ErrConflict
	}
	sum := sha256.Sum256(body)
	if base64.StdEncoding.EncodeToString(sum[:]) != aws.ToString(got.ChecksumSHA256) {
		return nil, ErrConflict
	}
	return body, nil
}

// VerifiedFile spools bounded data before returning a reader, so callers never
// serve unverified bytes. Memory stays bounded and Close removes the temp file.
func (s *Store) VerifiedFile(ctx context.Context, l Locator) (io.ReadCloser, error) {
	f, err := os.CreateTemp("", "aggro-verified-object-*")
	if err != nil {
		return nil, err
	}
	cleanup := func() { f.Close(); os.Remove(f.Name()) }
	if err = s.Copy(ctx, l, f); err != nil {
		cleanup()
		return nil, err
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		cleanup()
		return nil, err
	}
	return &temporaryFile{File: f}, nil
}

type temporaryFile struct{ *os.File }

func (f *temporaryFile) Close() error { return errors.Join(f.File.Close(), os.Remove(f.Name())) }

// Range returns bounded original bytes. The archive reader verifies the range's
// compressed and uncompressed SHA256 against its immutable manifest.
func (s *Store) Range(ctx context.Context, bucket, key, version string, offset, length, maxSize uint64) (int64, []byte, error) {
	if s.Client == nil || bucket != s.Bucket || s.checkKey(key) != nil || !ValidVersionID(version) || length == 0 || offset > maxSize || length > maxSize-offset || maxSize > uint64(MaxUploadBytes) {
		return 0, nil, errors.New("invalid immutable object range")
	}
	out, err := s.Client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(bucket), Key: aws.String(key), VersionId: aws.String(version), Range: aws.String(fmt.Sprintf("bytes=%d-%d", offset, offset+length-1))})
	if err != nil {
		return 0, nil, errors.New("immutable object range unavailable")
	}
	if out == nil || out.Body == nil {
		return 0, nil, ErrConflict
	}
	defer out.Body.Close()
	var first, last, total uint64
	_, err = fmt.Sscanf(aws.ToString(out.ContentRange), "bytes %d-%d/%d", &first, &last, &total)
	if err != nil || aws.ToString(out.ContentRange) != fmt.Sprintf("bytes %d-%d/%d", first, last, total) || first != offset || last != offset+length-1 || total > maxSize || last >= total || aws.ToString(out.VersionId) != version || aws.ToBool(out.DeleteMarker) || aws.ToInt64(out.ContentLength) != int64(length) {
		return 0, nil, ErrConflict
	}
	raw, err := io.ReadAll(io.LimitReader(out.Body, int64(length)+1))
	if err != nil || uint64(len(raw)) != length {
		return 0, nil, ErrConflict
	}
	return int64(total), raw, nil
}
