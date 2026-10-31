// Package media stores immutable objects in private S3. HTTP callers can only
// read approved database IDs; storage keys are never accepted from requests.
package media

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/benelferink/nft-market/backend/internal/objectstore"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

type Objects interface {
	Write(context.Context, string, []byte, string) (objectstore.Locator, error)
	Read(context.Context, objectstore.Locator) (io.ReadCloser, error)
}

// S3 binds reads to SQL's bucket/key/version/digest. No delete is exposed.
type S3 struct{ Store *objectstore.Store }

func (s S3) Write(ctx context.Context, key string, b []byte, mime string) (objectstore.Locator, error) {
	return s.Store.PutBytes(ctx, key, b, mime)
}
func (s S3) Read(ctx context.Context, l objectstore.Locator) (io.ReadCloser, error) {
	return s.Store.VerifiedFile(ctx, l)
}

type Service struct {
	DB         *store.DB
	Objects    Objects
	Origin     string
	deliveries atomic.Int32
}

func Sniff(b []byte, declared, kind string) (string, error) {
	limit := 1500000
	if kind == "banner" {
		limit = 5000000
	}
	if kind != "logo" && kind != "banner" {
		return "", errors.New("invalid upload kind")
	}
	if len(b) == 0 || len(b) > limit {
		return "", errors.New("image exceeds its size limit")
	}
	if len(b) < 12 {
		return "", errors.New("invalid image contents")
	}
	mime := ""
	switch {
	case bytes.HasPrefix(b, []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}):
		mime = "image/png"
	case bytes.HasPrefix(b, []byte{0xff, 0xd8, 0xff}):
		mime = "image/jpeg"
	case bytes.HasPrefix(b, []byte("GIF87a")) || bytes.HasPrefix(b, []byte("GIF89a")):
		mime = "image/gif"
	case string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		mime = "image/webp"
	}
	declared = strings.ToLower(strings.TrimSpace(strings.Split(declared, ";")[0]))
	if mime == "" || (declared != "" && declared != "application/octet-stream" && declared != mime) {
		return "", errors.New("only matching PNG, JPEG, WebP or GIF images are accepted")
	}
	return mime, nil
}
func (s *Service) Save(ctx context.Context, policy, kind, hash, mime string, b []byte) (string, error) {
	if s.Objects == nil {
		return "", errors.New("media storage is unavailable")
	}
	sum := sha256.Sum256(b)
	if hash != hex.EncodeToString(sum[:]) {
		return "", errors.New("signed content hash does not match upload")
	}
	existing, err := s.approvedContent(ctx, policy, kind, hash)
	if err != nil {
		return "", errors.New("media metadata could not be checked")
	}
	if existing != "" {
		return existing, nil
	}
	idBytes := make([]byte, 16)
	if _, e := rand.Read(idBytes); e != nil {
		return "", e
	}
	id := hex.EncodeToString(idBytes)
	key := "cardano/" + policy + "/" + kind + "/" + id
	loc, e := s.Objects.Write(ctx, key, b, mime)
	if e != nil {
		return "", errors.New("media upload failed")
	}
	if loc.Validate() != nil || loc.Key != key || loc.SHA256 != hash || loc.Size != int64(len(b)) {
		return "", errors.New("media storage returned an invalid version locator")
	}
	_, e = s.DB.Pool.Exec(ctx, `INSERT INTO media(id,content_type,object_bucket,object_key,object_version_id,content_hash,size_bytes) VALUES($1,$2,$3,$4,$5,$6,$7)`, id, mime, loc.Bucket, key, loc.VersionID, hash, len(b))
	if e != nil {
		// Retain uploaded versions: a failed SQL response can hide a committed row.
		var constraint *pgconn.PgError
		if errors.As(e, &constraint) && constraint.Code == "23505" && constraint.ConstraintName == "media_content_identity" {
			approved, err := s.approvedContent(ctx, policy, kind, hash)
			if err == nil && approved != "" {
				return approved, nil
			}
		}
		return "", errors.New("media metadata could not be stored")
	}
	return strings.TrimRight(s.Origin, "/") + "/media/" + id, nil
}
func (s *Service) Serve(w http.ResponseWriter, r *http.Request, id string) {
	if len(id) != 32 {
		http.NotFound(w, r)
		return
	}
	if _, err := hex.DecodeString(id); err != nil {
		http.NotFound(w, r)
		return
	}
	// Bound DB/storage handles and stream buffers before either backend is used.
	if s.deliveries.Add(1) > 16 {
		s.deliveries.Add(-1)
		w.Header().Set("Retry-After", "1")
		http.Error(w, "Media busy", http.StatusTooManyRequests)
		return
	}
	defer s.deliveries.Add(-1)
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	var mime string
	var loc objectstore.Locator
	e := s.DB.Pool.QueryRow(ctx, `SELECT content_type,object_bucket,object_key,object_version_id,content_hash,size_bytes FROM media WHERE id=$1`, id).Scan(&mime, &loc.Bucket, &loc.Key, &loc.VersionID, &loc.SHA256, &loc.Size)
	if e != nil {
		if errors.Is(e, pgx.ErrNoRows) {
			http.NotFound(w, r)
		} else {
			http.Error(w, "Media unavailable", 503)
		}
		return
	}
	size := loc.Size
	if loc.Validate() != nil || size > 5000000 || s.Objects == nil {
		http.Error(w, "Media unavailable", 503)
		return
	}
	var body io.ReadCloser
	var first []byte
	if r.Method != "HEAD" {
		body, e = s.Objects.Read(ctx, loc)
		if e != nil {
			http.Error(w, "Media unavailable", 503)
			return
		}
		defer body.Close()
		first = make([]byte, min(size, 32*1024))
		if _, e = io.ReadFull(body, first); e != nil {
			http.Error(w, "Media unavailable", 503)
			return
		}
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Content-Length", fmt.Sprint(size))
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	w.Header().Set("Content-Disposition", "inline")
	if r.Method == "HEAD" {
		return
	}
	if _, err := w.Write(first); err != nil {
		return
	}
	// Never allocate an object-sized buffer. Content-Length makes truncation a
	// failed transfer; an error after headers cannot be represented as JSON/503.
	if size > int64(len(first)) {
		if _, err := io.CopyN(w, body, size-int64(len(first))); err != nil {
			panic(http.ErrAbortHandler)
		}
	}
}

func (s *Service) approvedContent(ctx context.Context, policy, kind, hash string) (string, error) {
	var id string
	err := s.DB.Pool.QueryRow(ctx, `SELECT id FROM media WHERE split_part(object_key,'/',1)='cardano' AND split_part(object_key,'/',2)=$1 AND split_part(object_key,'/',3)=$2 AND content_hash=$3 AND object_version_id<>'' AND object_version_id<>'null' AND size_bytes>0`, policy, kind, hash).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimRight(s.Origin, "/") + "/media/" + id, nil
}
