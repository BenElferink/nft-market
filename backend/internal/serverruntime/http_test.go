package serverruntime

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

func listener(t *testing.T) net.Listener {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l
}
func TestDrainPreservesAcceptedRequestAndRunsCleanupOnce(t *testing.T) {
	l := listener(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started, release := make(chan struct{}), make(chan struct{})
	var calls, cleanups atomic.Int32
	s := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		close(started)
		select {
		case <-release:
			w.Write([]byte("same-reviewed-intent"))
		case <-r.Context().Done():
			t.Error("request canceled before graceful deadline")
		}
	})}
	stopped := make(chan error, 1)
	go func() {
		stopped <- Serve(ctx, s, l, Options{DrainTimeout: time.Second, Cleanup: func(context.Context) error { cleanups.Add(1); return nil }})
	}()
	response := make(chan string, 1)
	go func() {
		r, err := http.Get("http://" + l.Addr().String())
		if err != nil {
			response <- err.Error()
			return
		}
		defer r.Body.Close()
		b, _ := io.ReadAll(r.Body)
		response <- string(b)
	}()
	<-started
	cancel()
	select {
	case err := <-stopped:
		t.Fatalf("did not drain accepted request: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	if body := <-response; body != "same-reviewed-intent" {
		t.Fatal(body)
	}
	if err := <-stopped; err != nil || calls.Load() != 1 || cleanups.Load() != 1 {
		t.Fatal("replayed intent or cleanup", err, calls.Load(), cleanups.Load())
	}
}
func TestForcedDrainCancelsUnfinishedRequestWithinBound(t *testing.T) {
	l := listener(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started, canceled := make(chan struct{}), make(chan struct{})
	s := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(started); <-r.Context().Done(); close(canceled) })}
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, s, l, Options{DrainTimeout: 30 * time.Millisecond}) }()
	go func() {
		r, _ := http.Get("http://" + l.Addr().String())
		if r != nil {
			r.Body.Close()
		}
	}()
	<-started
	before := time.Now()
	cancel()
	err := <-done
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(before) > time.Second {
		t.Fatal("forced close lost its bound", err)
	}
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("unfinished request retained a live context")
	}
}
func TestReadinessHasBoundAndNoBackgroundPolls(t *testing.T) {
	l := listener(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var calls atomic.Int32
	s := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); <-r.Context().Done(); w.WriteHeader(503) })}
	done := make(chan error, 1)
	go func() {
		done <- Serve(ctx, s, l, Options{DrainTimeout: time.Second, ReadinessTimeout: 10 * time.Millisecond})
	}()
	r, err := http.Get("http://" + l.Addr().String() + "/health/ready")
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != 503 {
		t.Fatal(r.StatusCode)
	}
	time.Sleep(25 * time.Millisecond)
	if calls.Load() != 1 {
		t.Fatal("lifecycle generated health polls")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
func TestListenFailureStillClosesOwnedResources(t *testing.T) {
	l := listener(t)
	var closed atomic.Int32
	err := Run(context.Background(), &http.Server{Addr: l.Addr().String()}, Options{DrainTimeout: time.Second, Cleanup: func(context.Context) error { closed.Add(1); return nil }})
	if err == nil || closed.Load() != 1 {
		t.Fatal("failed cold start leaked resources", err, closed.Load())
	}
}
func TestCleanupIsBoundedEvenForAnUnresponsiveResource(t *testing.T) {
	l := listener(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	release := make(chan struct{})
	defer close(release)
	start := time.Now()
	err := Serve(ctx, &http.Server{Handler: http.NotFoundHandler()}, l, Options{DrainTimeout: time.Second, CleanupTimeout: 10 * time.Millisecond, Cleanup: func(context.Context) error { <-release; return nil }})
	if err == nil || time.Since(start) > time.Second {
		t.Fatal("cleanup erased signal bound", err)
	}
}
func TestInitializationDeadlineDoesNotExpireFutureCredentials(t *testing.T) {
	parent, cancel := context.WithCancel(context.Background())
	defer cancel()
	value, dispose, err := Initialize(parent, 20*time.Millisecond, func(lifetime context.Context) (context.Context, error) { return lifetime, nil })
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	cancel()
	if value.Err() != nil {
		t.Fatal("startup/signal context poisoned future request credentials", value.Err())
	}
	dispose()
	if !errors.Is(value.Err(), context.Canceled) {
		t.Fatal("credential lifetime was not disposed")
	}
}
func TestInitializationCancelsBoundedColdStart(t *testing.T) {
	canceled := make(chan struct{})
	start := time.Now()
	_, dispose, err := Initialize(context.Background(), 10*time.Millisecond, func(lifetime context.Context) (int, error) {
		<-lifetime.Done()
		close(canceled)
		return 0, lifetime.Err()
	})
	defer dispose()
	if err == nil || time.Since(start) > time.Second {
		t.Fatal("cold start unbounded", err)
	}
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("late constructor not canceled")
	}
}
