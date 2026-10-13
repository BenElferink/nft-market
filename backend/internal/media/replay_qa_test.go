package media

import (
	"context"
	"io"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestApprovedContentReuseIsScopedByPolicyAndKind(t *testing.T) {
	db := integrationDB(t)
	objects := &fakeObjects{generation: 19}
	s := Service{DB: db, Objects: objects, Origin: "https://api.aggro.pro"}
	b := image("image/png", 100)
	p := strings.Repeat("a", 56)
	first, err := s.Save(context.Background(), p, "logo", hash(b), "image/png", b)
	if err != nil {
		t.Fatal(err)
	}
	repeated, err := s.Save(context.Background(), p, "logo", hash(b), "image/png", b)
	if err != nil || repeated != first || objects.writes != 1 || mediaCount(t, db) != 1 {
		t.Fatalf("duplicate bytes were not reused: %q %q writes=%d err=%v", first, repeated, objects.writes, err)
	}
	for _, v := range [][2]string{{p, "banner"}, {strings.Repeat("b", 56), "logo"}} {
		url, err := s.Save(context.Background(), v[0], v[1], hash(b), "image/png", b)
		if err != nil || url == first {
			t.Fatalf("content crossed approval scope: %q %v", url, err)
		}
	}
	if objects.writes != 3 || mediaCount(t, db) != 3 {
		t.Fatal("distinct approval scopes were collapsed")
	}
}

type concurrentObjects struct {
	mu              sync.Mutex
	writes, deletes []objectCall
	barrier         chan struct{}
}

func (f *concurrentObjects) Write(ctx context.Context, key string, _ []byte, _ string) (int64, error) {
	f.mu.Lock()
	generation := int64(len(f.writes) + 1)
	f.writes = append(f.writes, objectCall{key, generation})
	if len(f.writes) == 2 {
		close(f.barrier)
	}
	f.mu.Unlock()
	select {
	case <-f.barrier:
		return generation, nil
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}
func (f *concurrentObjects) Read(context.Context, string, int64) (io.ReadCloser, error) {
	panic("unexpected read")
}
func (f *concurrentObjects) Delete(_ context.Context, key string, generation int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletes = append(f.deletes, objectCall{key, generation})
	return nil
}

func TestConcurrentContentUploadsKeepOneApprovedGenerationAndCleanOnlyLoser(t *testing.T) {
	db := integrationDB(t)
	objects := &concurrentObjects{barrier: make(chan struct{})}
	s := Service{DB: db, Objects: objects, Origin: "https://api.aggro.pro"}
	b := image("image/png", 100)
	p := strings.Repeat("a", 56)
	type result struct {
		url string
		err error
	}
	results := make(chan result, 2)
	ctx, cancel := context.WithTimeout(context.Background(), 5e9)
	defer cancel()
	for i := 0; i < 2; i++ {
		go func() { url, err := s.Save(ctx, p, "logo", hash(b), "image/png", b); results <- result{url, err} }()
	}
	a, c := <-results, <-results
	if a.err != nil || c.err != nil || a.url != c.url || mediaCount(t, db) != 1 {
		t.Fatalf("concurrent duplicate results %+v %+v", a, c)
	}
	var key string
	var generation int64
	if err := db.Pool.QueryRow(ctx, "SELECT object_key,object_generation FROM media").Scan(&key, &generation); err != nil {
		t.Fatal(err)
	}
	objects.mu.Lock()
	defer objects.mu.Unlock()
	if len(objects.writes) != 2 || len(objects.deletes) != 1 {
		t.Fatalf("writes=%v cleanup=%v", objects.writes, objects.deletes)
	}
	loser := objects.deletes[0]
	if loser.key == key || loser.generation == generation || loser != objects.writes[0] && loser != objects.writes[1] {
		t.Fatalf("cleanup did not pin only loser: approved=%s/%d deleted=%v", key, generation, loser)
	}
}

func TestServeDistinguishesAbsentApprovalFromDatabaseFailure(t *testing.T) {
	db := integrationDB(t)
	objects := &fakeObjects{}
	s := Service{DB: db, Objects: objects}
	id := strings.Repeat("a", 32)
	w := httptest.NewRecorder()
	s.Serve(w, httptest.NewRequest("GET", "/media/"+id, nil), id)
	if w.Code != 404 {
		t.Fatalf("absent approval status=%d", w.Code)
	}
	if _, err := db.Pool.Exec(context.Background(), "ALTER TABLE media RENAME TO qa_unavailable_media"); err != nil {
		t.Fatal(err)
	}
	w = httptest.NewRecorder()
	s.Serve(w, httptest.NewRequest("GET", "/media/"+id, nil), id)
	if w.Code != 503 || len(objects.reads) != 0 || strings.Contains(w.Body.String(), "qa_unavailable") {
		t.Fatalf("database failure response=%d %q reads=%v", w.Code, w.Body.String(), objects.reads)
	}
}
