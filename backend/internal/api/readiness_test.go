package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/internal/testdb"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestDatabaseReadinessGraceOnlyAfterFirstHealthyProbe(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	d := databaseReadiness{now: func() time.Time { return now }}
	down := errors.New("database down")
	if d.observe(down) == nil {
		t.Fatal("a database that was never reachable must fail readiness at once")
	}
	if err := d.observe(nil); err != nil {
		t.Fatal(err)
	}
	if err := d.observe(down); err != nil {
		t.Fatalf("first failure after a healthy probe failed readiness: %v", err)
	}
	now = now.Add(databaseReadinessGrace - time.Millisecond)
	if err := d.observe(down); err != nil {
		t.Fatalf("failure inside the grace failed readiness: %v", err)
	}
	now = now.Add(time.Millisecond)
	if d.observe(down) == nil {
		t.Fatal("a failure lasting the whole grace must fail readiness")
	}
	if err := d.observe(nil); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Hour)
	if err := d.observe(down); err != nil {
		t.Fatalf("recovery must restart the grace: %v", err)
	}
}

// #373: a pool whose every connection is serving slow reads made the probe
// time out, Render stopped routing to the only instance and users got 502s.
func TestReadinessStaysReadyWhileThePoolIsSaturated(t *testing.T) {
	shared := testdb.Open(t)
	cfg := shared.Config().Copy()
	cfg.MaxConns = 2
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	s := &Server{DB: &store.DB{Pool: pool}}
	handler := s.Handler()
	probe := func() (int, time.Duration) {
		r := httptest.NewRequest(http.MethodGet, "/health/ready", nil)
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second) // serverruntime's readiness bound
		defer cancel()
		w := httptest.NewRecorder()
		started := time.Now()
		handler.ServeHTTP(w, r.WithContext(ctx))
		return w.Code, time.Since(started)
	}
	if code, _ := probe(); code != http.StatusOK {
		t.Fatalf("idle pool readiness = %d", code)
	}
	var held []*pgxpool.Conn
	release := func() {
		for _, c := range held {
			c.Release()
		}
		held = nil
	}
	defer release() // before pool.Close, which waits for every acquired connection
	for range 2 {
		c, err := pool.Acquire(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, c)
	}
	code, took := probe()
	if code != http.StatusOK || took > 500*time.Millisecond {
		t.Fatalf("saturated pool readiness = %d after %s; want 200 without waiting for a connection", code, took)
	}
	release()
	if code, _ := probe(); code != http.StatusOK {
		t.Fatalf("released pool readiness = %d", code)
	}
}
