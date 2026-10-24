package rehearsal

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"github.com/benelferink/nft-market/backend/internal/archive"
	"github.com/benelferink/nft-market/backend/internal/evidence"
)

// FileObjects is an immutable LOCAL fixture, not a GCS emulator or cloud client.
// Its generations persist between the prepare and post-pg_restore processes.
type FileObjects struct{ Dir string }
type objectFile struct {
	Bucket string         `json:"bucket"`
	Name   string         `json:"name"`
	Object archive.Object `json:"object"`
	Body   []byte         `json:"body"`
}

func OpenObjects(dir string) (*FileObjects, error) {
	p, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	s, err := os.Lstat(p)
	if err != nil || !s.IsDir() || s.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("private fixture object directory required")
	}
	if s.Mode().Perm()&0077 != 0 {
		return nil, errors.New("fixture object directory must have mode 0700")
	}
	return &FileObjects{p}, nil
}
func (f *FileObjects) path(bucket, name string) string {
	s := sha256.Sum256([]byte(bucket + "\x00" + name))
	return filepath.Join(f.Dir, hex.EncodeToString(s[:])+".json")
}
func (f *FileObjects) read(bucket, name string) (objectFile, error) {
	var o objectFile
	p := f.path(bucket, name)
	s, err := os.Lstat(p)
	if os.IsNotExist(err) {
		return o, evidence.ErrUnavailable
	}
	if err != nil {
		return o, err
	}
	if !s.Mode().IsRegular() || s.Mode().Perm()&0077 != 0 || s.Size() > 32*1024*1024 {
		return o, errors.New("invalid private fixture object file")
	}
	in, err := os.Open(p)
	if err != nil {
		return o, err
	}
	defer in.Close()
	d := json.NewDecoder(io.LimitReader(in, 32*1024*1024))
	d.DisallowUnknownFields()
	if d.Decode(&o) != nil || d.Decode(new(any)) != io.EOF || o.Bucket != bucket || o.Name != name || o.Object.Size != int64(len(o.Body)) {
		return o, errors.New("invalid fixture object metadata")
	}
	return o, nil
}
func (f *FileObjects) Create(ctx context.Context, bucket, name string, body []byte) (archive.Object, error) {
	if err := ctx.Err(); err != nil {
		return archive.Object{}, err
	}
	if len(body) == 0 || len(body) > archive.MaxObjectBytes {
		return archive.Object{}, errors.New("fixture object exceeds bound")
	}
	s := sha256.Sum256(body)
	n, _ := strconv.ParseUint(hex.EncodeToString(s[:])[:15], 16, 64)
	if n == 0 {
		n = 1
	}
	obj := archive.Object{Generation: strconv.FormatUint(n, 10), Size: int64(len(body))}
	out, err := os.OpenFile(f.path(bucket, name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if os.IsExist(err) {
		old, e := f.read(bucket, name)
		if e != nil {
			return archive.Object{}, e
		}
		if old.Object != obj || !bytes.Equal(old.Body, body) {
			return archive.Object{}, archive.ErrConflict
		}
		return obj, nil
	}
	if err != nil {
		return archive.Object{}, err
	}
	err = json.NewEncoder(out).Encode(objectFile{bucket, name, obj, body})
	if err == nil {
		err = out.Sync()
	}
	err = errors.Join(err, out.Close())
	return obj, err
}
func (f *FileObjects) Range(ctx context.Context, bucket, name, generation string, offset, length uint64) (archive.Object, []byte, error) {
	if err := ctx.Err(); err != nil {
		return archive.Object{}, nil, err
	}
	if length > archive.MaxObjectBytes {
		return archive.Object{}, nil, errors.New("fixture range exceeds bound")
	}
	o, err := f.read(bucket, name)
	if err != nil {
		return archive.Object{}, nil, err
	}
	if o.Object.Generation != generation {
		return archive.Object{}, nil, evidence.ErrUnavailable
	}
	if offset > uint64(len(o.Body)) || length > uint64(len(o.Body))-offset {
		return archive.Object{}, nil, fmt.Errorf("invalid fixture range")
	}
	return o.Object, append([]byte(nil), o.Body[offset:offset+length]...), nil
}
