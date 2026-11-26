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
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
)

type fakeS3 struct {
	body              []byte
	version, checksum string
	putErr            error
	fault             string
	puts, heads, gets int
	lastGet           *s3.GetObjectInput
	lastHead          *s3.HeadObjectInput
}

func (f *fakeS3) PutObject(_ context.Context, in *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	f.puts++
	if aws.ToString(in.Bucket) != "private-test" || aws.ToString(in.Key) != "media/item" || aws.ToString(in.IfNoneMatch) != "*" || string(in.ChecksumAlgorithm) != "SHA256" || string(in.ServerSideEncryption) != "AES256" {
		return nil, errors.New("unsafe upload parameters")
	}
	if f.putErr != nil {
		return nil, f.putErr
	}
	b, err := io.ReadAll(in.Body)
	if err != nil {
		return nil, err
	}
	h := sha256.Sum256(b)
	f.body = b
	f.checksum = base64.StdEncoding.EncodeToString(h[:])
	if f.checksum != aws.ToString(in.ChecksumSHA256) || int64(len(b)) != aws.ToInt64(in.ContentLength) {
		return nil, errors.New("checksum mismatch")
	}
	return &s3.PutObjectOutput{VersionId: aws.String(f.version), ChecksumSHA256: aws.String(f.checksum), ETag: aws.String("multipart-etag-8")}, nil
}
func (f *fakeS3) HeadObject(_ context.Context, in *s3.HeadObjectInput, _ ...func(*s3.Options)) (*s3.HeadObjectOutput, error) {
	f.heads++
	f.lastHead = in
	out := &s3.HeadObjectOutput{VersionId: aws.String(f.version), ContentLength: aws.Int64(int64(len(f.body))), ChecksumSHA256: aws.String(f.checksum)}
	switch f.fault {
	case "head-version":
		out.VersionId = aws.String("different")
	case "head-size":
		out.ContentLength = aws.Int64(999)
	case "head-checksum":
		out.ChecksumSHA256 = aws.String("wrong")
	case "delete":
		out.DeleteMarker = aws.Bool(true)
	}
	return out, nil
}
func (f *fakeS3) GetObject(_ context.Context, in *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	f.gets++
	f.lastGet = in
	b := append([]byte(nil), f.body...)
	total := len(b)
	out := &s3.GetObjectOutput{VersionId: aws.String(f.version), ContentLength: aws.Int64(int64(len(b))), ChecksumSHA256: aws.String(f.checksum)}
	if in.Range != nil {
		var first, last int
		if _, err := fmt.Sscanf(*in.Range, "bytes=%d-%d", &first, &last); err != nil {
			return nil, err
		}
		b = b[first : last+1]
		out.ContentRange = aws.String(fmt.Sprintf("bytes %d-%d/%d", first, last, total))
		out.ContentLength = aws.Int64(int64(len(b)))
	}
	switch f.fault {
	case "get-version":
		out.VersionId = aws.String("other")
	case "body":
		b[0] ^= 1
	case "short":
		b = b[:len(b)-1]
	case "long":
		b = append(b, 0)
	case "delete":
		out.DeleteMarker = aws.Bool(true)
	case "range":
		out.ContentRange = aws.String("bytes 0-1/999")
	case "range-tail":
		out.ContentRange = aws.String(aws.ToString(out.ContentRange) + "evil")
	}
	out.Body = io.NopCloser(bytes.NewReader(b))
	return out, nil
}
func fixture() (*Store, *fakeS3, Locator) {
	b := []byte{0xd8, 0x79, 0x82, 0x00, 0x80}
	h := sha256.Sum256(b)
	f := &fakeS3{body: b, version: "opaque.A+/=_version", checksum: base64.StdEncoding.EncodeToString(h[:])}
	return &Store{Client: f, Bucket: "private-test", Prefix: "media/"}, f, Locator{Bucket: "private-test", Key: "media/item", VersionID: f.version, SHA256: hex.EncodeToString(h[:]), Size: int64(len(b))}
}
func TestVersionIDsAreOpaqueAndNullIsNeverAVersion(t *testing.T) {
	for _, v := range []string{"opaque.A+/=_version", "1", "  opaque  "} {
		if !ValidVersionID(v) {
			t.Fatalf("opaque version rejected: %q", v)
		}
	}
	for _, v := range []string{"", "null", " \t", "a\x00b", strings.Repeat("x", 1025)} {
		if ValidVersionID(v) {
			t.Fatalf("invalid version accepted: %q", v)
		}
	}
}
func TestImmutableUploadAndReadBindIdentityAndOriginalBytes(t *testing.T) {
	s, f, want := fixture()
	got, err := s.PutBytes(context.Background(), want.Key, f.body, "application/cbor")
	if err != nil || got != want {
		t.Fatalf("upload: %+v %v", got, err)
	}
	if aws.ToString(f.lastHead.VersionId) != want.VersionID {
		t.Fatal("verification did not pin version")
	}
	r, err := s.VerifiedFile(context.Background(), got)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if err = r.Close(); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(b, f.body) || aws.ToString(f.lastGet.VersionId) != want.VersionID || aws.ToString(f.lastGet.Bucket) != want.Bucket || aws.ToString(f.lastGet.Key) != want.Key {
		t.Fatal("read lost original bytes or locator identity")
	}
}
func TestObjectReadRejectsIdentityCorruptionAndUnversionedData(t *testing.T) {
	for _, fault := range []string{"get-version", "body", "short", "long", "delete"} {
		t.Run(fault, func(t *testing.T) {
			s, f, l := fixture()
			f.fault = fault
			if r, err := s.VerifiedFile(context.Background(), l); err == nil {
				r.Close()
				t.Fatal("corruption reached consumer")
			}
		})
	}
	for _, field := range []string{"bucket", "key", "version", "checksum"} {
		t.Run(field, func(t *testing.T) {
			s, f, l := fixture()
			switch field {
			case "bucket":
				l.Bucket = "other-bucket"
			case "key":
				l.Key = "outside/item"
			case "version":
				l.VersionID = "null"
			case "checksum":
				l.SHA256 = "multipart-etag-8"
			}
			if err := s.Copy(context.Background(), l, io.Discard); err == nil || f.gets != 0 {
				t.Fatal("invalid locator reached SDK")
			}
		})
	}
}
func TestUploadConflictsRequireMatchingChecksumExactVersionAndSize(t *testing.T) {
	s, f, l := fixture()
	f.putErr = &smithy.GenericAPIError{Code: "PreconditionFailed"}
	got, err := s.PutBytes(context.Background(), l.Key, f.body, "application/cbor")
	if err != nil || got != l || f.heads != 2 || aws.ToString(f.lastHead.VersionId) != l.VersionID {
		t.Fatal(got, err)
	}
	for _, fault := range []string{"head-version", "head-size", "head-checksum", "delete"} {
		t.Run(fault, func(t *testing.T) {
			s, f, l := fixture()
			f.fault = fault
			if _, err := s.PutBytes(context.Background(), l.Key, f.body, "application/cbor"); err == nil {
				t.Fatal("upload conflict accepted")
			}
		})
	}
	for _, v := range []string{"", "null"} {
		s, f, l := fixture()
		f.version = v
		if _, err := s.PutBytes(context.Background(), l.Key, f.body, "application/cbor"); err == nil {
			t.Fatal("unversioned upload accepted")
		}
	}
}
func TestRangePinsVersionAndValidatesBoundedResponse(t *testing.T) {
	s, f, l := fixture()
	size, b, err := s.Range(context.Background(), l.Bucket, l.Key, l.VersionID, 1, 3, 1024)
	if err != nil || size != l.Size || !bytes.Equal(b, f.body[1:4]) || aws.ToString(f.lastGet.VersionId) != l.VersionID {
		t.Fatal(size, b, err)
	}
	for _, fault := range []string{"range", "range-tail", "get-version", "short", "long", "delete"} {
		s, f, l := fixture()
		f.fault = fault
		if _, _, err := s.Range(context.Background(), l.Bucket, l.Key, l.VersionID, 1, 3, 1024); err == nil {
			t.Fatalf("invalid range accepted: %s", fault)
		}
	}
	s, f, l = fixture()
	if _, _, err := s.Range(context.Background(), l.Bucket, l.Key, l.VersionID, ^uint64(0), 2, 1024); err == nil || f.gets != 0 {
		t.Fatal("overflow reached SDK")
	}
}

func TestReadCurrentVerifiesChecksumAndBound(t *testing.T) {
	store, fake, _ := fixture()
	if got, err := store.ReadCurrent(context.Background(), "media/item", 1<<10); err != nil || !bytes.Equal(got, fake.body) || fake.lastGet.VersionId != nil {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := store.ReadCurrent(context.Background(), "media/item", 1); !errors.Is(err, ErrConflict) {
		t.Fatalf("oversize object must be refused: %v", err)
	}
	fake.fault = "body"
	if _, err := store.ReadCurrent(context.Background(), "media/item", 1<<10); !errors.Is(err, ErrConflict) {
		t.Fatalf("corrupt bytes must be refused: %v", err)
	}
	if _, err := store.ReadCurrent(context.Background(), "other/item", 1<<10); err == nil {
		t.Fatal("key outside the configured prefix must be refused")
	}
}
