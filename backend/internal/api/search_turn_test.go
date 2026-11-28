package api

import (
	"context"
	"testing"
	"time"
)

// #373: a third concurrent search waits for a turn instead of failing at once.
func TestSearchTurnWaitsForAFreeTurn(t *testing.T) {
	s := &Server{}
	var releases []func()
	for range concurrentSearches {
		release, err := s.searchTurn(context.Background(), "busy")
		if err != nil {
			t.Fatal(err)
		}
		releases = append(releases, release)
	}
	admitted := make(chan error, 1)
	go func() {
		release, err := s.searchTurn(context.Background(), "busy")
		if err == nil {
			release()
		}
		admitted <- err
	}()
	time.Sleep(30 * time.Millisecond)
	select {
	case err := <-admitted:
		t.Fatalf("third search did not wait: %v", err)
	default:
	}
	releases[0]()
	if err := <-admitted; err != nil {
		t.Fatalf("third search failed after a turn freed: %v", err)
	}
	releases[1]()
	if s.searchesInUse() != 0 {
		t.Fatal("search turns leaked")
	}
}
