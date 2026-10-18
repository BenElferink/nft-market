package media

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/store"
)

const integrationLock = 714903518 // serialize with store and queue fixtures

func integrationDB(t *testing.T) *store.DB {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL absent; PostgreSQL media integration not run")
	}
	u, err := url.Parse(raw)
	if err != nil || !config.Loopback(u.Hostname()) || u.Path != "/aggro_go_ci" || u.RawQuery != "" {
		t.Fatal("media integration requires an unmodified loopback URL to aggro_go_ci")
	}
	ctx := context.Background()
	db, err := store.Open(ctx, config.Config{DatabaseURL: raw})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := db.Pool.Acquire(ctx)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	// Do not hold a PostgreSQL statement snapshot while waiting: that can
	// deadlock another fixture's CREATE INDEX CONCURRENTLY validation.
	for {
		var locked bool
		if err = conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", integrationLock).Scan(&locked); err != nil {
			conn.Release()
			db.Close()
			t.Fatal(err)
		}
		if locked {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Cleanup(func() { conn.Exec(ctx, "SELECT pg_advisory_unlock($1)", integrationLock); conn.Release(); db.Close() })
	// Check the actual dialed peer: Docker publishes a loopback port but PostgreSQL
	// reports its private container address from inet_server_addr().
	host, _, peerErr := net.SplitHostPort(conn.Conn().PgConn().Conn().RemoteAddr().String())
	if peerErr != nil || !config.Loopback(host) {
		t.Fatalf("unsafe integration peer %q: %v", host, peerErr)
	}
	var name string
	if err = conn.QueryRow(ctx, "SELECT current_database()").Scan(&name); err != nil || name != "aggro_go_ci" || !config.Loopback(host) {
		t.Fatalf("unsafe connection: database=%q host=%q error=%v", name, host, err)
	}
	if _, err = conn.Exec(ctx, "DROP SCHEMA IF EXISTS console_auth CASCADE; DROP SCHEMA IF EXISTS console_observe CASCADE; DROP SCHEMA public CASCADE; CREATE SCHEMA public"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	return db
}

type objectCall struct {
	key        string
	generation int64
}
type trackedReader struct {
	*bytes.Reader
	closed bool
}

func (r *trackedReader) Close() error { r.closed = true; return nil }

type fakeObjects struct {
	generation                   int64
	writeErr, readErr, deleteErr error
	writeKey, writeMIME          string
	writeBytes                   []byte
	writes                       int
	reads, deletes               []objectCall
	deleteContextErr             error
	deleteDeadline               time.Time
	readBytes                    []byte
	reader                       *trackedReader
	afterWrite                   func()
}

func (f *fakeObjects) Write(_ context.Context, key string, b []byte, mime string) (int64, error) {
	f.writes++
	f.writeKey = key
	f.writeMIME = mime
	f.writeBytes = append([]byte(nil), b...)
	if f.afterWrite != nil {
		f.afterWrite()
	}
	return f.generation, f.writeErr
}
func (f *fakeObjects) Read(_ context.Context, key string, generation int64) (io.ReadCloser, error) {
	f.reads = append(f.reads, objectCall{key, generation})
	if f.readErr != nil {
		return nil, f.readErr
	}
	f.reader = &trackedReader{Reader: bytes.NewReader(f.readBytes)}
	return f.reader, nil
}
func (f *fakeObjects) Delete(ctx context.Context, key string, generation int64) error {
	f.deletes = append(f.deletes, objectCall{key, generation})
	f.deleteContextErr = ctx.Err()
	f.deleteDeadline, _ = ctx.Deadline()
	return f.deleteErr
}
func image(mime string, size int) []byte {
	b := make([]byte, size)
	switch mime {
	case "image/png":
		copy(b, []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a})
	case "image/jpeg":
		copy(b, []byte{0xff, 0xd8, 0xff})
	case "image/gif":
		copy(b, "GIF89a")
	case "image/webp":
		copy(b, "RIFF")
		copy(b[8:], "WEBP")
	}
	return b
}
func hash(b []byte) string { sum := sha256.Sum256(b); return hex.EncodeToString(sum[:]) }
func mediaCount(t *testing.T, db *store.DB) int {
	t.Helper()
	var n int
	if err := db.Pool.QueryRow(context.Background(), "SELECT count(*) FROM media").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSniffAcceptsMatchingSafeFormatsAndNormalizesMIME(t *testing.T) {
	for _, mime := range []string{"image/png", "image/jpeg", "image/gif", "image/webp"} {
		for _, declared := range []string{mime, "", "application/octet-stream", strings.ToUpper(mime) + "; charset=binary"} {
			t.Run(mime+declared, func(t *testing.T) {
				got, err := Sniff(image(mime, 32), declared, "logo")
				if err != nil || got != mime {
					t.Fatalf("mime=%q error=%v", got, err)
				}
			})
		}
	}
	gif87 := image("image/gif", 32)
	copy(gif87, "GIF87a")
	if got, err := Sniff(gif87, "image/gif", "logo"); err != nil || got != "image/gif" {
		t.Fatalf("GIF87a: %q %v", got, err)
	}
}

func TestSniffRejectsUnsafeMismatchedAndOversizedContents(t *testing.T) {
	cases := []struct {
		name           string
		b              []byte
		declared, kind string
	}{
		{"empty", nil, "image/png", "logo"}, {"truncated", image("image/png", 11), "image/png", "logo"},
		{"svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), "image/svg+xml", "logo"},
		{"html", []byte("<html><script>alert(1)</script></html>"), "text/html", "logo"},
		{"mismatch", image("image/png", 32), "image/jpeg", "logo"}, {"executable-declaration", image("image/png", 32), "text/html", "logo"},
		{"invalid-kind", image("image/png", 32), "image/png", "media"},
		{"oversize-logo", image("image/png", 1500001), "image/png", "logo"}, {"oversize-banner", image("image/png", 5000001), "image/png", "banner"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := Sniff(c.b, c.declared, c.kind); err == nil {
				t.Fatal("invalid image accepted")
			}
		})
	}
	for _, c := range []struct {
		kind string
		size int
	}{{"logo", 1500000}, {"banner", 5000000}} {
		if _, err := Sniff(image("image/png", c.size), "image/png", c.kind); err != nil {
			t.Fatalf("exact %s limit rejected: %v", c.kind, err)
		}
	}
}

func TestSaveRequiresSignedHashAndConfiguredStorageBeforeWriting(t *testing.T) {
	b := image("image/png", 32)
	objects := &fakeObjects{generation: 123}
	if result, err := (&Service{Objects: objects}).Save(context.Background(), "policy", "logo", strings.Repeat("0", 64), "image/png", b); err == nil || result != "" || objects.writes != 0 {
		t.Fatalf("hash mismatch wrote storage: url=%q error=%v writes=%d", result, err, objects.writes)
	}
	if result, err := (&Service{}).Save(context.Background(), "policy", "logo", hash(b), "image/png", b); err == nil || result != "" {
		t.Fatalf("missing storage reported success: %q %v", result, err)
	}
}

func TestSaveCommitsApprovedMetadataAndPublicIDAfterObjectWrite(t *testing.T) {
	db := integrationDB(t)
	b := image("image/png", 32)
	objects := &fakeObjects{generation: 7823}
	policy := strings.Repeat("a", 56)
	s := Service{DB: db, Objects: objects, Origin: "https://api.aggro.pro/"}
	result, err := s.Save(context.Background(), policy, "logo", hash(b), "image/png", b)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(result, "https://api.aggro.pro/media/") {
		t.Fatalf("invalid public URL %q", result)
	}
	id := strings.TrimPrefix(result, "https://api.aggro.pro/media/")
	if len(id) != 32 {
		t.Fatalf("invalid public ID %q", id)
	}
	if _, err = hex.DecodeString(id); err != nil {
		t.Fatal(err)
	}
	var key, mime, storedHash string
	var generation, size int64
	if err = db.Pool.QueryRow(context.Background(), "SELECT object_key,content_type,content_hash,object_generation,size_bytes FROM media WHERE id=$1", id).Scan(&key, &mime, &storedHash, &generation, &size); err != nil {
		t.Fatal(err)
	}
	if key != "cardano/"+policy+"/logo/"+id || key != objects.writeKey || mime != "image/png" || storedHash != hash(b) || generation != 7823 || size != 32 || !bytes.Equal(objects.writeBytes, b) || objects.writeMIME != mime {
		t.Fatalf("metadata/storage mismatch key=%q mime=%q generation=%d size=%d", key, mime, generation, size)
	}
	if strings.Contains(result, policy) || len(objects.deletes) != 0 {
		t.Fatal("public URL exposes private key or successful object was deleted")
	}
}

func TestSaveNeverPublishesMetadataWhenStorageFails(t *testing.T) {
	for _, mode := range []string{"write-error", "invalid-generation"} {
		t.Run(mode, func(t *testing.T) {
			db := integrationDB(t)
			objects := &fakeObjects{generation: 123}
			if mode == "write-error" {
				objects.writeErr = errors.New("private bucket/key details")
			} else {
				objects.generation = 0
			}
			b := image("image/png", 32)
			result, err := (&Service{DB: db, Objects: objects}).Save(context.Background(), "policy", "logo", hash(b), "image/png", b)
			if err == nil || result != "" || mediaCount(t, db) != 0 {
				t.Fatalf("storage failure published metadata: url=%q error=%v", result, err)
			}
			if strings.Contains(err.Error(), "private bucket/key details") {
				t.Fatal("storage implementation details leaked")
			}
		})
	}
}

func TestSaveCleansExactGenerationAfterDatabaseFailure(t *testing.T) {
	for _, mode := range []string{"database-error", "canceled-request", "cleanup-error"} {
		t.Run(mode, func(t *testing.T) {
			db := integrationDB(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			objects := &fakeObjects{generation: 7823}
			if mode == "canceled-request" {
				objects.afterWrite = cancel
			} else {
				if _, err := db.Pool.Exec(ctx, `CREATE FUNCTION qa_reject_media() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'qa metadata failure'; END $$; CREATE TRIGGER qa_reject_media BEFORE INSERT ON media FOR EACH ROW EXECUTE FUNCTION qa_reject_media()`); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "cleanup-error" {
				objects.deleteErr = errors.New("private cleanup details")
			}
			b := image("image/png", 32)
			result, err := (&Service{DB: db, Objects: objects}).Save(ctx, "policy", "logo", hash(b), "image/png", b)
			if err == nil || result != "" || mediaCount(t, db) != 0 {
				t.Fatalf("failed metadata reported success: %q %v", result, err)
			}
			if len(objects.deletes) != 1 || objects.deletes[0] != (objectCall{objects.writeKey, 7823}) {
				t.Fatalf("cleanup did not target uploaded generation: %+v", objects.deletes)
			}
			if objects.deleteContextErr != nil {
				t.Fatalf("request cancellation prevented cleanup: %v", objects.deleteContextErr)
			}
			if remaining := time.Until(objects.deleteDeadline); objects.deleteDeadline.IsZero() || remaining <= 0 || remaining > 6*time.Second {
				t.Fatalf("cleanup has no independent bounded deadline: %v", objects.deleteDeadline)
			}
			if mode == "cleanup-error" && !strings.Contains(err.Error(), "operator attention") {
				t.Fatalf("orphaned object not reported: %v", err)
			}
			if strings.Contains(err.Error(), "private cleanup details") {
				t.Fatal("cleanup implementation details leaked")
			}
		})
	}
}

func approvedMedia(t *testing.T, db *store.DB, id string, generation, size int64) {
	t.Helper()
	if _, err := db.Pool.Exec(context.Background(), "INSERT INTO media(id,content_type,object_key,object_generation,content_hash,size_bytes) VALUES($1,'image/png','private/approved-key',$2,'approved-hash',$3)", id, generation, size); err != nil {
		t.Fatal(err)
	}
}

func TestServeResolvesOnlyApprovedIDsAndPinsStoredGeneration(t *testing.T) {
	db := integrationDB(t)
	id := strings.Repeat("a", 32)
	approvedMedia(t, db, id, 7823, 32)
	objects := &fakeObjects{readBytes: append(image("image/png", 32), []byte("unapproved-tail")...)}
	s := Service{DB: db, Objects: objects}
	for _, raw := range []string{"private/approved-key", strings.Repeat("b", 32), "../private/approved-key"} {
		w := httptest.NewRecorder()
		s.Serve(w, httptest.NewRequest("GET", "https://api.aggro.pro/media/"+url.PathEscape(raw), nil), raw)
		if w.Code != http.StatusNotFound || len(objects.reads) != 0 {
			t.Fatalf("unapproved ID reached private storage: id=%q status=%d reads=%v", raw, w.Code, objects.reads)
		}
	}
	w := httptest.NewRecorder()
	s.Serve(w, httptest.NewRequest("GET", "https://api.aggro.pro/media/"+id+"?key=other-private-key&generation=9999", nil), id)
	if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), image("image/png", 32)) {
		t.Fatalf("approved media response: status=%d body=%q", w.Code, w.Body.Bytes())
	}
	if len(objects.reads) != 1 || objects.reads[0] != (objectCall{"private/approved-key", 7823}) || objects.reader == nil || !objects.reader.closed {
		t.Fatalf("read not pinned/closed: calls=%v reader=%v", objects.reads, objects.reader)
	}
	for k, want := range map[string]string{"Content-Type": "image/png", "Content-Length": "32", "X-Content-Type-Options": "nosniff", "Content-Security-Policy": "sandbox; default-src 'none'", "Cache-Control": "public, max-age=300", "Content-Disposition": "inline"} {
		if got := w.Header().Get(k); got != want {
			t.Errorf("%s=%q want %q", k, got, want)
		}
	}
}

func TestServeHEADReturnsMetadataWithoutOpeningObject(t *testing.T) {
	db := integrationDB(t)
	id := strings.Repeat("a", 32)
	approvedMedia(t, db, id, 7823, 32)
	objects := &fakeObjects{readBytes: image("image/png", 32)}
	w := httptest.NewRecorder()
	s := Service{DB: db, Objects: objects}
	s.Serve(w, httptest.NewRequest("HEAD", "https://api.aggro.pro/media/"+id, nil), id)
	if w.Code != 200 || w.Body.Len() != 0 || w.Header().Get("Content-Length") != "32" || objects.reader != nil || len(objects.reads) != 0 {
		t.Fatalf("HEAD response invalid: status=%d body=%d reader=%v", w.Code, w.Body.Len(), objects.reader)
	}
}

func TestMediaAdmissionRejectsBeforeDatabaseAndReleasesSlots(t *testing.T) {
	s := Service{}
	s.deliveries.Store(16)
	w := httptest.NewRecorder()
	s.Serve(w, httptest.NewRequest("GET", "/media/"+strings.Repeat("a", 32), nil), strings.Repeat("a", 32))
	if w.Code != 429 || s.deliveries.Load() != 16 {
		t.Fatalf("unbounded delivery admission: %d %d", w.Code, s.deliveries.Load())
	}
	w = httptest.NewRecorder()
	s.Serve(w, httptest.NewRequest("GET", "/media/invalid", nil), strings.Repeat("z", 32))
	if w.Code != 404 || s.deliveries.Load() != 16 {
		t.Fatal("invalid ID reached storage")
	}
}

func TestServeStorageFailuresAndInvalidMetadataAreUnavailable(t *testing.T) {
	for _, mode := range []string{"missing-storage", "read-error", "truncated-object", "zero-generation", "oversized", "empty"} {
		t.Run(mode, func(t *testing.T) {
			db := integrationDB(t)
			id := strings.Repeat("a", 32)
			generation, size := int64(7823), int64(32)
			objects := &fakeObjects{readBytes: image("image/png", 32)}
			switch mode {
			case "zero-generation":
				generation = 0
			case "oversized":
				size = 5000001
			case "empty":
				size = 0
			case "read-error":
				objects.readErr = errors.New("private/approved-key unavailable")
			case "truncated-object":
				objects.readBytes = image("image/png", 16)
			}
			approvedMedia(t, db, id, generation, size)
			s := Service{DB: db, Objects: objects}
			if mode == "missing-storage" {
				s.Objects = nil
			}
			w := httptest.NewRecorder()
			s.Serve(w, httptest.NewRequest("GET", "https://api.aggro.pro/media/"+id, nil), id)
			if w.Code != 503 || strings.Contains(w.Body.String(), "private/approved-key") {
				t.Fatalf("unavailable media response: %d %q", w.Code, w.Body.String())
			}
			if mode != "read-error" && mode != "truncated-object" && len(objects.reads) != 0 {
				t.Fatalf("invalid metadata reached storage: %v", objects.reads)
			}
		})
	}
}
