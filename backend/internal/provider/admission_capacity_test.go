package provider

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/coder/websocket"
)

func waitPublicReservations(t *testing.T, c *Client, want int32) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for c.publicBudget.active.Load() != want {
		if time.Now().After(deadline) {
			t.Fatal("public operations did not reserve expected slots", c.publicBudget.active.Load(), want)
		}
		time.Sleep(time.Millisecond)
	}
}

// A second upgrade must not run concurrently with the first; once the first
// rejects it must observe the newly installed shared cooldown before dialing.
func TestConcurrentAdmissionRejectDoesNotStampede(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			close(entered)
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer server.Close()
	c := New(config.Config{OgmiosURL: server.URL})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	first := make(chan error, 1)
	go func() { _, err := c.Connect(WithPublicBudget(ctx)); first <- err }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("first upgrade did not reach server")
	}
	secondCtx, stopSecond := context.WithTimeout(ctx, 200*time.Millisecond)
	defer stopSecond()
	second := make(chan error, 1)
	go func() { _, err := c.Connect(WithPublicBudget(secondCtx)); second <- err }()
	// Allow an ungated dial to reach the local server before the first rejects.
	time.Sleep(40 * time.Millisecond)
	unblock()
	var status HTTPError
	if err := <-first; !errors.As(err, &status) || status.Status != 429 {
		t.Fatal("first rejection lost typed status", err)
	}
	if err := <-second; !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("concurrent upgrade bypassed new cooldown", err)
	}
	if requests.Load() != 1 || c.publicBudget.active.Load() != 0 {
		t.Fatal("concurrent rejection dialed again or leaked slot", requests.Load(), c.publicBudget.active.Load())
	}
	c.publicBudget.mu.Lock()
	calls := c.publicBudget.calls
	c.publicBudget.mu.Unlock()
	if calls != 1 {
		t.Fatal("waiting admission spent network quota", calls)
	}
}

func TestAdmissionRechecksCooldownExtension(t *testing.T) {
	arrived := make(chan time.Time, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		arrived <- time.Now()
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	c := New(config.Config{OgmiosURL: server.URL})
	c.handshakeMu.Lock()
	c.handshakeAfter = time.Now().Add(200 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := c.Connect(WithPublicBudget(ctx)); done <- err }()
	waitPublicReservations(t, c, 1)
	c.handshakeMu.Unlock()
	// Extend an already sleeping operation's deadline, as a later rejection can.
	time.Sleep(40 * time.Millisecond)
	extended := time.Now().Add(400 * time.Millisecond)
	c.handshakeMu.Lock()
	c.handshakeAfter = extended
	c.handshakeMu.Unlock()
	var status HTTPError
	if err := <-done; !errors.As(err, &status) || status.Status != 503 {
		t.Fatal("extended cooldown did not eventually dial", err)
	}
	if at := <-arrived; at.Before(extended) {
		t.Fatal("upgrade used obsolete cooldown", extended.Sub(at))
	}
	if c.publicBudget.active.Load() != 0 {
		t.Fatal("extended cooldown leaked public slot")
	}
}

func TestBlockedAdmissionGateCancellationSpendsNoNetworkQuota(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			close(entered)
		}
		select {
		case <-release:
			w.WriteHeader(http.StatusServiceUnavailable)
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	c := New(config.Config{OgmiosURL: server.URL})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	first := make(chan error, 1)
	go func() { _, err := c.Connect(WithPublicBudget(ctx)); first <- err }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("first upgrade did not reach server")
	}
	blocked, stop := context.WithTimeout(ctx, 100*time.Millisecond)
	defer stop()
	if _, err := c.Connect(WithPublicBudget(blocked)); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("blocked admission lost cancellation", err)
	}
	if requests.Load() != 1 || c.publicBudget.active.Load() != 1 {
		t.Fatal("canceled gate dialed or leaked reservation", requests.Load(), c.publicBudget.active.Load())
	}
	c.publicBudget.mu.Lock()
	calls := c.publicBudget.calls
	c.publicBudget.mu.Unlock()
	if calls != 1 {
		t.Fatal("canceled gate spent network quota", calls)
	}
	unblock()
	var status HTTPError
	if err := <-first; !errors.As(err, &status) || status.Status != 503 || c.publicBudget.active.Load() != 0 {
		t.Fatal("first failure leaked gate/public reservation", err, c.publicBudget.active.Load())
	}
}

func TestSessionCloseReleasesUnresponsivePeerAndPublicSlotOnce(t *testing.T) {
	peerClosed, forceClose := make(chan struct{}), make(chan struct{})
	var forceOnce sync.Once
	force := func() { forceOnce.Do(func() { close(forceClose) }) }
	defer force()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		sum := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
		fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", base64.StdEncoding.EncodeToString(sum[:]))
		if err := rw.Flush(); err != nil {
			t.Error(err)
			return
		}
		go func() {
			select {
			case <-forceClose:
				conn.Close()
			case <-peerClosed:
			}
		}()
		// Consume raw TCP bytes without processing/acknowledging close frames.
		// Thus only actual connection shutdown can release this peer.
		io.Copy(io.Discard, conn)
		close(peerClosed)
	}))
	defer server.Close()
	c := New(config.Config{OgmiosURL: server.URL})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	s, err := c.Connect(WithPublicBudget(ctx))
	if err != nil {
		t.Fatal(err)
	}
	if c.publicBudget.active.Load() != 1 {
		t.Fatal("session did not retain its public reservation")
	}
	var closes sync.WaitGroup
	for i := 0; i < 12; i++ {
		closes.Add(1)
		go func() { defer closes.Done(); s.Close() }()
	}
	done := make(chan struct{})
	go func() { closes.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		t.Error("completed session waited for unresponsive close handshake")
		force()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("session close remained blocked after peer termination")
		}
	}
	select {
	case <-peerClosed:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("actual TCP connection retained after session close")
	}
	s.Close()
	if c.publicBudget.active.Load() != 0 {
		t.Fatal("concurrent/repeated close leaked or double-released slot", c.publicBudget.active.Load())
	}
}

func TestAdmissionGateDoesNotLimitEstablishedSessions(t *testing.T) {
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	var accepted atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		socket, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer socket.CloseNow()
		accepted.Add(1)
		<-release
	}))
	defer server.Close()
	c := New(config.Config{OgmiosURL: server.URL})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	first, err := c.Connect(WithPublicBudget(ctx))
	if err != nil {
		t.Fatal(err)
	}
	// Keep the first socket live: the gate covers only the upgrade, so a
	// second established session must be admitted without waiting for Close.
	second, err := c.Connect(WithPublicBudget(ctx))
	unblock()
	defer first.Close()
	if err != nil {
		t.Fatal("handshake gate retained through established session", err)
	}
	defer second.Close()
	deadline := time.Now().Add(time.Second)
	for accepted.Load() != 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if accepted.Load() != 2 || c.publicBudget.active.Load() != 2 {
		t.Fatal("handshake gate changed established session capacity", accepted.Load(), c.publicBudget.active.Load())
	}
	first.Close()
	second.Close()
	if c.publicBudget.active.Load() != 0 {
		t.Fatal("established sessions leaked public reservations")
	}
}
