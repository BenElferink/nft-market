package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
)

// Seed only a local SQL contract fixture; the process/signal cases separately
// exercise real peer closure and natural elapsed deadlines.
func seedAbandonedRecovery(t *testing.T, db *store.DB, client *Client) {
	t.Helper()
	port, err := client.admissionPort("ogmios")
	if err != nil {
		t.Fatal(err)
	}
	r := store.ProviderSessionRequest{Port: port, Owner: strings.Repeat("a", 32), Class: 0, Wait: time.Second, Hold: time.Second, Grace: 2 * time.Second}
	d, err := db.ProviderSession(context.Background(), "take", r)
	if err != nil || !d.Allowed {
		t.Fatal("local predecessor reservation", d, err)
	}
	if _, err = db.Pool.Exec(context.Background(), `UPDATE provider_admission_ports SET usable_until=clock_timestamp()-interval '1 second',expires_at=clock_timestamp()-interval '1 millisecond' WHERE provider='ogmios'`); err != nil {
		t.Fatal(err)
	}
}

func recoveryIdentityPeer(result json.RawMessage, calls *atomic.Int32, closed chan struct{}) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		socket, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer socket.CloseNow()
		defer close(closed)
		for {
			_, raw, err := socket.Read(r.Context())
			if err != nil {
				return
			}
			var request struct {
				ID     int    `json:"id"`
				Method string `json:"method"`
			}
			if json.Unmarshal(raw, &request) != nil || request.Method != "queryNetwork/genesisConfiguration" {
				return
			}
			if socket.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"id": request.ID, "result": result})) != nil {
				return
			}
		}
	}
}

func TestAutomaticRecoveryRefusesUnprovedNetworkIdentity(t *testing.T) {
	for name, raw := range map[string]string{
		"wrong-network": `{"networkMagic":1}`,
		"missing":       `{}`,
		"string":        `{"networkMagic":"764824073"}`,
		"fraction":      `{"networkMagic":764824073.1}`,
		"overflow":      `{"networkMagic":4294967296}`,
	} {
		t.Run(name, func(t *testing.T) {
			db := providerSQLFixture(t)
			var calls atomic.Int32
			closed := make(chan struct{})
			server := httptest.NewServer(recoveryIdentityPeer(json.RawMessage(raw), &calls, closed))
			defer server.Close()
			client := admittedClient(db, server.URL, 2*time.Second)
			seedAbandonedRecovery(t, db, client)
			session, err := client.Connect(context.Background())
			if session != nil {
				session.Close()
				t.Fatal("unproved candidate escaped")
			}
			if !errors.Is(err, ErrAdmissionUnavailable) {
				t.Fatal("identity failure lost typed dependency state", err)
			}
			select {
			case <-closed:
			case <-time.After(time.Second):
				t.Fatal("refused candidate socket stayed open")
			}
			var state string
			var unresolved, delayed bool
			if err = db.Pool.QueryRow(context.Background(), `SELECT state,resolved_at IS NULL,next_retry_at>clock_timestamp()+interval '4 minutes' FROM provider_session_recovery_episodes`).Scan(&state, &unresolved, &delayed); err != nil || state != "escalated" || !unresolved || !delayed || calls.Load() != 1 {
				t.Fatal("identity refusal lost durable escalation/backoff", state, unresolved, delayed, calls.Load(), err)
			}
		})
	}
}

type deniedRecoveryOutcome struct{ *store.DB }

func (d deniedRecoveryOutcome) ProviderSessionOutcome(ctx context.Context, r store.ProviderSessionRequest, kind string) error {
	tx, err := d.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SET LOCAL ROLE aggro_api`); err != nil {
		return err
	}
	var ok bool
	return tx.QueryRow(ctx, `SELECT provider_ogmios_session_outcome($1,$2,$3,$4,$5,$6)`, r.Port.Network, r.Port.Provider, r.Port.ID, r.Owner, r.Token, kind).Scan(&ok)
}

func TestAutomaticRecoveryClosesCandidateWhenReadyPersistenceIsDenied(t *testing.T) {
	db := providerSQLFixture(t)
	if _, err := db.Pool.Exec(context.Background(), `DO $$ BEGIN IF NOT EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_api') THEN CREATE ROLE aggro_api NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE; END IF; END $$; SELECT provider_admission_reconcile_grants(); REVOKE EXECUTE ON FUNCTION provider_ogmios_session_outcome(text,text,text,text,bigint,text) FROM aggro_api`); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	closed := make(chan struct{})
	server := httptest.NewServer(recoveryIdentityPeer(json.RawMessage(`{"networkMagic":764824073}`), &calls, closed))
	defer server.Close()
	client := admittedClient(db, server.URL, 2*time.Second)
	seedAbandonedRecovery(t, db, client)
	client.Admission = deniedRecoveryOutcome{db}
	session, err := client.Connect(context.Background())
	if session != nil {
		session.Close()
		t.Fatal("candidate escaped without a committed ready outcome")
	}
	if !errors.Is(err, ErrAdmissionUnavailable) || strings.Contains(err.Error(), "permission denied") || strings.Contains(err.Error(), "provider_ogmios_session_outcome") {
		t.Fatal("ready denial lost secrecy/failure state", err)
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("denied candidate socket stayed open")
	}
	var unresolved bool
	if err = db.Pool.QueryRow(context.Background(), `SELECT resolved_at IS NULL FROM provider_session_recovery_episodes`).Scan(&unresolved); err != nil || !unresolved || calls.Load() != 1 {
		t.Fatal("uncommitted recovery was reported resolved", unresolved, calls.Load(), err)
	}
}

func TestAutomaticRecoveryMissingMigrationStopsBeforeProviderIO(t *testing.T) {
	db := providerSQLFixture(t)
	if _, err := db.Pool.Exec(context.Background(), `DROP FUNCTION provider_ogmios_session_admit(text,text,text,text,text,smallint,bigint,integer,integer,integer)`); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	client := admittedClient(db, server.URL, 2*time.Second)
	session, err := client.Connect(context.Background())
	if session != nil || !errors.Is(err, ErrAdmissionUnavailable) || calls.Load() != 0 || strings.Contains(err.Error(), "provider_ogmios_session_admit") {
		t.Fatal("missing migration failed open or leaked SQL", session, err, calls.Load())
	}
}

func TestInitialHandshakeOutcomeDenialRetainsOwnerUntilAutomaticRecovery(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			db := providerSQLFixture(t)
			if _, err := db.Pool.Exec(context.Background(), `DO $$ BEGIN IF NOT EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_api') THEN CREATE ROLE aggro_api NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE; END IF; END $$; SELECT provider_admission_reconcile_grants(); REVOKE EXECUTE ON FUNCTION provider_ogmios_session_outcome(text,text,text,text,bigint,text) FROM aggro_api`); err != nil {
				t.Fatal(err)
			}
			var unavailable atomic.Bool
			unavailable.Store(true)
			var requests, proofs atomic.Int32
			closed := make(chan struct{})
			identity := recoveryIdentityPeer(json.RawMessage(`{"networkMagic":764824073}`), &proofs, closed)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if unavailable.Load() {
					w.WriteHeader(status)
					return
				}
				identity(w, r)
			}))
			defer server.Close()
			client := admittedClient(db, server.URL, 100*time.Millisecond)
			client.Admission = deniedRecoveryOutcome{db}
			session, err := client.Connect(context.Background())
			if session != nil {
				session.Close()
				t.Fatal("failed initial handshake escaped")
			}
			if !errors.Is(err, ErrAdmissionUnavailable) {
				t.Fatal("denied failure lost dependency classification", err)
			}
			original := readPhysicalLease(t, db)
			if original.Owner == "" {
				t.Fatal("denied failure persistence released its logical owner")
			}
			client.Config.ProviderAdmission.QueueWait = 50 * time.Millisecond
			if retry, err := client.Connect(context.Background()); retry != nil || err == nil || requests.Load() != 1 {
				if retry != nil {
					retry.Close()
				}
				t.Fatal("denied outcome allowed untracked retry", retry, err, requests.Load())
			}
			unavailable.Store(false)
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			waitNaturalPhysicalExpiry(t, ctx, db)
			restarted := admittedClient(db, server.URL, 2*time.Second)
			recovered, err := restarted.Connect(ctx)
			if err != nil {
				t.Fatal("restored writer did not recover automatically", err)
			}
			recovered.Close()
			var resolved int
			if err = db.Pool.QueryRow(ctx, `SELECT count(*) FROM provider_session_recovery_episodes WHERE predecessor_owner=$1 AND predecessor_token=$2 AND state='resolved'`, original.Owner, original.Token).Scan(&resolved); err != nil || resolved != 1 || proofs.Load() != 1 || requests.Load() != 2 {
				t.Fatal("automatic retry lost predecessor or used extra provider calls", resolved, proofs.Load(), requests.Load(), err)
			}
		})
	}
}
