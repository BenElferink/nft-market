package provider

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
)

type observedReservation struct {
	*store.DB
	reserved func()
}

func (s observedReservation) ProviderSession(ctx context.Context, action string, r store.ProviderSessionRequest) (store.ProviderSessionDecision, error) {
	d, err := s.DB.ProviderSession(ctx, action, r)
	if err == nil && action == "take" && d.Allowed {
		s.reserved()
	}
	return d, err
}

func TestUndialedOgmiosCancellationDoesNotCreateRecovery(t *testing.T) {
	for _, mode := range []string{"handshake-gate", "cooldown", "late-grant"} {
		t.Run(mode, func(t *testing.T) {
			db := providerSQLFixture(t)
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				w.WriteHeader(http.StatusServiceUnavailable)
			}))
			defer server.Close()
			client := admittedClient(db, server.URL, time.Second)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			reserved := make(chan struct{})
			client.Admission = observedReservation{db, func() {
				if mode == "late-grant" {
					cancel()
				}
				close(reserved)
			}}
			if mode == "handshake-gate" {
				unlock, err := client.lockHandshake(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				defer unlock()
			} else if mode == "cooldown" {
				client.handshakeAfter = time.Now().Add(time.Minute)
			}
			done := make(chan error, 1)
			go func() {
				s, err := client.Connect(ctx)
				if s != nil {
					s.Close()
				}
				done <- err
			}()
			select {
			case <-reserved:
			case <-time.After(3 * time.Second):
				t.Fatal("SQL ownership was not reserved")
			}
			cancel()
			select {
			case err := <-done:
				if !errors.Is(err, context.Canceled) && !errors.Is(err, ErrAdmissionLeaseLost) {
					t.Fatal("cancellation lost", err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("canceled connection did not finish")
			}
			var episodes, attempts int
			var occupied bool
			if err := db.Pool.QueryRow(context.Background(), `SELECT
 (SELECT count(*) FROM provider_session_recovery_episodes),
 (SELECT count(*) FROM provider_session_recovery_attempts),
 EXISTS(SELECT FROM provider_admission_ports WHERE lease_owner<>'')`).Scan(&episodes, &attempts, &occupied); err != nil {
				t.Fatal(err)
			}
			if requests.Load() != 0 || episodes != 0 || attempts != 0 || occupied {
				t.Fatal("undialed cancellation fabricated recovery", requests.Load(), episodes, attempts, occupied)
			}
		})
	}
}

func TestUndialedRecoveryReservationRemainsCharged(t *testing.T) {
	db := providerSQLFixture(t)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	client := admittedClient(db, server.URL, time.Second)
	seedAbandonedRecovery(t, db, client)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client.Admission = observedReservation{db, cancel}
	s, err := client.Connect(ctx)
	if s != nil || err == nil || requests.Load() != 0 {
		t.Fatal("canceled recovery reached upstream", s, err, requests.Load())
	}
	var replacements int
	var outcome, state string
	var occupied bool
	if err := db.Pool.QueryRow(context.Background(), `SELECT
 (SELECT count(*) FROM provider_session_recovery_attempts a JOIN provider_session_recovery_episodes e ON e.id=a.episode_id WHERE a.token<>e.predecessor_token),
 (SELECT outcomes[1] FROM provider_session_recovery_attempts ORDER BY token DESC LIMIT 1),
 (SELECT state FROM provider_session_recovery_episodes WHERE resolved_at IS NULL),
 EXISTS(SELECT FROM provider_admission_ports WHERE lease_owner<>'')`).Scan(&replacements, &outcome, &state, &occupied); err != nil {
		t.Fatal(err)
	}
	if replacements != 1 || outcome != "abandoned" || state != "retrying" || !occupied {
		t.Fatal("reserved replacement lost its charge/fence", replacements, outcome, state, occupied)
	}
}

func TestCanceledRecoveryProofDoesNotEscalateProtocolFailure(t *testing.T) {
	db := providerSQLFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var requests atomic.Int32
	closed := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		socket, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer socket.CloseNow()
		defer close(closed)
		if _, _, err := socket.Read(r.Context()); err != nil {
			return
		}
		cancel()
		_, _, _ = socket.Read(r.Context())
	}))
	defer server.Close()
	client := admittedClient(db, server.URL, time.Second)
	seedAbandonedRecovery(t, db, client)
	s, err := client.Connect(ctx)
	if s != nil || !errors.Is(err, ErrAdmissionUnavailable) || requests.Load() != 1 {
		t.Fatal("canceled proof escaped", s, err, requests.Load())
	}
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("canceled proof retained its peer")
	}
	var state string
	var escalated, protocol, transport bool
	if err := db.Pool.QueryRow(context.Background(), `SELECT state,escalated_at IS NOT NULL,
 EXISTS(SELECT FROM provider_session_recovery_attempts WHERE 'protocol'=ANY(outcomes)),
 EXISTS(SELECT FROM provider_session_recovery_attempts WHERE 'transport'=ANY(outcomes))
 FROM provider_session_recovery_episodes WHERE resolved_at IS NULL`).Scan(&state, &escalated, &protocol, &transport); err != nil {
		t.Fatal(err)
	}
	if state != "retrying" || escalated || protocol || !transport {
		t.Fatal("canceled proof became protocol escalation", state, escalated, protocol, transport)
	}
}
