package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
)

// recoveryState reads what a finished Ogmios turn left behind: recovery
// episodes, replacement attempts, their failure outcomes and whether the port
// still holds a logical owner.
func recoveryState(t *testing.T, db *store.DB) (episodes, attempts int, transport, occupied bool) {
	t.Helper()
	if err := db.Pool.QueryRow(context.Background(), `SELECT
 (SELECT count(*) FROM provider_session_recovery_episodes),
 (SELECT count(*) FROM provider_session_recovery_attempts),
 EXISTS(SELECT FROM provider_session_recovery_attempts WHERE 'transport'=ANY(outcomes)),
 EXISTS(SELECT FROM provider_admission_ports WHERE lease_owner<>'')`).Scan(&episodes, &attempts, &transport, &occupied); err != nil {
		t.Fatal(err)
	}
	return
}

// cancelOnCheck cancels the caller just before its first SQL ownership check,
// after the WebSocket upgrade: the caller gives up on an upgraded session.
type cancelOnCheck struct {
	*store.DB
	cancel func()
	fired  atomic.Bool
}

func (s *cancelOnCheck) ProviderSession(ctx context.Context, action string, r store.ProviderSessionRequest) (store.ProviderSessionDecision, error) {
	if action == "check" && s.fired.CompareAndSwap(false, true) {
		s.cancel()
		<-ctx.Done()
	}
	return s.DB.ProviderSession(ctx, action, r)
}

// A caller that cancels its own Ogmios connection (a broker shutdown, a
// discarded pull, a dropped API request) releases the port cleanly: no
// recovery episode, no replacement reservation, no logical owner left behind.
func TestCallerCanceledOgmiosConnectionSpendsNoRecoveryBudget(t *testing.T) {
	t.Run("during-dial", func(t *testing.T) {
		db := providerSQLFixture(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		var requests atomic.Int32
		dialing := make(chan struct{})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if requests.Add(1) == 1 {
				close(dialing)
			}
			<-r.Context().Done() // never answer: the handshake is in flight
		}))
		defer server.Close()
		client := admittedClient(db, server.URL, time.Second)
		done := make(chan error, 1)
		go func() {
			s, err := client.Connect(ctx)
			if s != nil {
				s.Close()
			}
			done <- err
		}()
		select {
		case <-dialing:
		case <-time.After(3 * time.Second):
			t.Fatal("dial never reached the provider")
		}
		cancel()
		select {
		case err := <-done:
			if err == nil {
				t.Fatal("canceled dial returned a session")
			}
		case <-time.After(3 * time.Second):
			t.Fatal("canceled dial did not finish")
		}
		if episodes, attempts, transport, occupied := recoveryState(t, db); episodes != 0 || attempts != 0 || transport || occupied {
			t.Fatal("caller cancellation spent recovery budget", episodes, attempts, transport, occupied)
		}
		// The very next caller is admitted at once, not after a recovery backoff.
		next := admittedClient(db, server.URL, time.Second)
		lease, err := next.AcquireProviderSession(context.Background(), "ogmios")
		if err != nil || lease == nil || lease.recovering {
			t.Fatal("port was not released cleanly", err, lease)
		}
		lease.Close()
	})
	t.Run("after-upgrade", func(t *testing.T) {
		db := providerSQLFixture(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		closed := make(chan struct{})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			socket, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer close(closed)
			defer socket.CloseNow()
			_, _, _ = socket.Read(r.Context())
		}))
		defer server.Close()
		client := admittedClient(db, server.URL, time.Second)
		client.Admission = &cancelOnCheck{DB: db, cancel: cancel}
		s, err := client.Connect(ctx)
		if s != nil || err == nil {
			t.Fatal("canceled upgraded session escaped", s, err)
		}
		select {
		case <-closed:
		case <-time.After(3 * time.Second):
			t.Fatal("canceled session kept its socket open")
		}
		if episodes, attempts, transport, occupied := recoveryState(t, db); episodes != 0 || attempts != 0 || transport || occupied {
			t.Fatal("caller cancellation after upgrade spent recovery budget", episodes, attempts, transport, occupied)
		}
	})
}

// Real provider failures keep opening a recovery episode: a refused upgrade,
// and a handshake that runs out of time (a deadline is not a cancellation).
func TestOgmiosProviderFailureStillOpensRecovery(t *testing.T) {
	t.Run("refused-upgrade", func(t *testing.T) {
		db := providerSQLFixture(t)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		defer server.Close()
		client := admittedClient(db, server.URL, time.Second)
		s, err := client.Connect(context.Background())
		if s != nil || err == nil {
			t.Fatal("refused upgrade returned a session", s, err)
		}
		if episodes, attempts, transport, occupied := recoveryState(t, db); episodes != 1 || attempts != 1 || !transport || !occupied {
			t.Fatal("provider failure did not open recovery", episodes, attempts, transport, occupied)
		}
	})
	// A handshake that runs out its time is a provider failure, whether the
	// caller's deadline or the lease's own usable deadline (1 s here) ends it.
	for _, tc := range []struct {
		name     string
		deadline time.Duration
	}{{"caller-deadline", 500 * time.Millisecond}, {"lease-expiry", 1500 * time.Millisecond}} {
		t.Run(tc.name, func(t *testing.T) {
			db := providerSQLFixture(t)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				<-r.Context().Done()
			}))
			defer server.Close()
			client := admittedClient(db, server.URL, time.Second)
			ctx, cancel := context.WithTimeout(context.Background(), tc.deadline)
			defer cancel()
			s, err := client.Connect(ctx)
			if s != nil || err == nil {
				t.Fatal("stalled handshake returned a session", s, err)
			}
			if episodes, attempts, transport, occupied := recoveryState(t, db); episodes != 1 || attempts != 1 || !transport || !occupied {
				t.Fatal("stalled handshake did not open recovery", episodes, attempts, transport, occupied)
			}
		})
	}
}
