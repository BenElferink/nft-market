package media

import (
	"context"
	"errors"
	"github.com/benelferink/nft-market/backend/internal/objectstore"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type controlledObjects struct {
	*fakeObjects
	read func(context.Context) io.ReadCloser
}

func (o controlledObjects) Read(ctx context.Context, _ objectstore.Locator) (io.ReadCloser, error) {
	return o.read(ctx), nil
}

type canceledReader struct {
	ctx    context.Context
	closed *atomic.Int32
}

func (r canceledReader) Read([]byte) (int, error) { <-r.ctx.Done(); return 0, r.ctx.Err() }
func (r canceledReader) Close() error             { r.closed.Add(1); return nil }

func TestMediaLateTruncationAbortsTransferAndReleasesResources(t *testing.T) {
	db := integrationDB(t)
	id := strings.Repeat("a", 32)
	approvedMedia(t, db, id, "opaque-7823", 65536)
	objects := &fakeObjects{readBytes: image("image/png", 40000)}
	s := Service{DB: db, Objects: objects}
	w := httptest.NewRecorder()
	var failure any
	func() {
		defer func() { failure = recover() }()
		s.Serve(w, httptest.NewRequest("GET", "/media/"+id, nil), id)
	}()
	if failure != http.ErrAbortHandler {
		t.Fatalf("late corruption did not abort transfer: %v", failure)
	}
	if w.Header().Get("Content-Length") != "65536" || w.Body.Len() >= 65536 {
		t.Fatal("truncated object reported as a complete transfer")
	}
	if objects.reader == nil || !objects.reader.closed || s.deliveries.Load() != 0 {
		t.Fatal("failed stream leaked resources")
	}
}

func TestMediaSlowStorageHasDeadlineHonorsCancellationAndCloses(t *testing.T) {
	db := integrationDB(t)
	id := strings.Repeat("a", 32)
	approvedMedia(t, db, id, "opaque-7823", 65536)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var closed atomic.Int32
	entered := false
	objects := controlledObjects{fakeObjects: &fakeObjects{}, read: func(readCtx context.Context) io.ReadCloser {
		entered = true
		deadline, ok := readCtx.Deadline()
		if !ok || time.Until(deadline) > 30*time.Second {
			t.Error("storage request lacks bounded deadline")
		}
		cancel()
		return canceledReader{readCtx, &closed}
	}}
	s := Service{DB: db, Objects: objects}
	w := httptest.NewRecorder()
	s.Serve(w, httptest.NewRequest("GET", "/media/"+id, nil).WithContext(ctx), id)
	if !entered || w.Code != 503 || closed.Load() != 1 || s.deliveries.Load() != 0 {
		t.Fatalf("cancelled storage leak: entered=%v status=%d closed=%d active=%d", entered, w.Code, closed.Load(), s.deliveries.Load())
	}
}

func TestMediaConcurrentSlowDeliveriesCannotExceedAdmission(t *testing.T) {
	db := integrationDB(t)
	id := strings.Repeat("a", 32)
	approvedMedia(t, db, id, "opaque-7823", 65536)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	entered := make(chan struct{}, 16)
	var closed atomic.Int32
	objects := controlledObjects{fakeObjects: &fakeObjects{}, read: func(readCtx context.Context) io.ReadCloser {
		entered <- struct{}{}
		return canceledReader{readCtx, &closed}
	}}
	s := Service{DB: db, Objects: objects}
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.Serve(httptest.NewRecorder(), httptest.NewRequest("GET", "/media/"+id, nil).WithContext(ctx), id)
		}()
	}
	defer func() { cancel(); wg.Wait() }()
	for i := 0; i < 16; i++ {
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			cancel()
			t.Fatal("admitted stream did not reach storage")
		}
	}
	w := httptest.NewRecorder()
	s.Serve(w, httptest.NewRequest("GET", "/media/"+id, nil), id)
	if w.Code != 429 {
		cancel()
		t.Fatalf("extra stream admitted: %d", w.Code)
	}
	cancel()
	wg.Wait()
	if closed.Load() != 16 || s.deliveries.Load() != 0 {
		t.Fatal("cancelled concurrent deliveries leaked resources")
	}
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatal("fixture context not canceled")
	}
}
