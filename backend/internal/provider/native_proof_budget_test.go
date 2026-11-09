package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
)

type nativeBudgetAdmission struct {
	*store.DB
	grants atomic.Int32
	usable atomic.Int64
}

func (a *nativeBudgetAdmission) ProviderSession(ctx context.Context, action string, r store.ProviderSessionRequest) (store.ProviderSessionDecision, error) {
	d, err := a.DB.ProviderSession(ctx, action, r)
	if err == nil && action == "take" && d.Allowed {
		a.grants.Add(1)
		a.usable.Store(int64(d.UsableFor))
	}
	return d, err
}

func TestNativeProofLateAdmissionPreservesTransportBudget(t *testing.T) {
	for _, operation := range []string{"startup", "stability"} {
		t.Run(operation, func(t *testing.T) {
			db := providerSQLFixture(t)
			point := Point{Slot: 100, Hash: strings.Repeat("a", 64)}
			tip := Point{Slot: 3000, Hash: strings.Repeat("b", 64)}
			var upgrades, calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				upgrades.Add(1)
				// Real SQL admission consumes about seven seconds below. A healthy
				// upgrade needs another1.5s, crossing the old whole-operation8s.
				timer := time.NewTimer(1500 * time.Millisecond)
				defer timer.Stop()
				select {
				case <-timer.C:
				case <-r.Context().Done():
					return
				}
				socket, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer socket.CloseNow()
				for {
					_, raw, err := socket.Read(r.Context())
					if err != nil {
						return
					}
					var request store.Document
					if json.Unmarshal(raw, &request) != nil {
						t.Error("invalid proof request")
						return
					}
					calls.Add(1)
					var result any
					switch request["method"] {
					case "queryNetwork/genesisConfiguration":
						result = store.Document{"networkMagic": 764824073}
					case "findIntersection":
						params, _ := request["params"].(map[string]any)
						points, _ := params["points"].([]any)
						if len(points) != 1 {
							t.Error("proof changed candidate count")
							return
						}
						p, _ := points[0].(map[string]any)
						if store.Number(p, "slot") != point.Slot || store.String(p, "id") != point.Hash {
							t.Error("proof changed exact candidate")
							return
						}
						result = store.Document{"intersection": store.Document{"slot": point.Slot, "id": point.Hash}, "tip": store.Document{"slot": tip.Slot, "id": tip.Hash}}
					default:
						t.Error("unexpected proof operation")
						return
					}
					if socket.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"id": request["id"], "result": result})) != nil {
						return
					}
				}
			}))
			defer server.Close()
			holder := admittedClient(db, server.URL, 5*time.Second)
			lease, err := holder.AcquireProviderSession(context.Background(), "ogmios")
			if err != nil {
				t.Fatal(err)
			}
			defer lease.Close()
			client := New(nativeStartupConfig(t, server.URL))
			client.Config.ProviderAdmission = config.ProviderAdmission{Required: true, QueueWait: 10 * time.Second, SessionHold: 3 * time.Second}
			observed := &nativeBudgetAdmission{DB: db}
			client.Admission = observed
			started := time.Now()
			if operation == "startup" {
				err = client.VerifyNativeStartup(context.Background())
			} else {
				var got Point
				got, err = client.VerifyChainStability(context.Background(), point)
				if err == nil && got != tip {
					t.Fatal("authenticated tip changed", got)
				}
			}
			if err != nil {
				t.Fatal("healthy proof lost transport budget to SQL queueing", err)
			}
			wantCalls := int32(1)
			if operation == "stability" {
				wantCalls = 2
			}
			if time.Since(started) <= 8*time.Second || time.Since(started) > 13*time.Second || upgrades.Load() != 1 || calls.Load() != wantCalls || observed.grants.Load() != 1 || observed.usable.Load() <= 0 || observed.usable.Load() > int64(3*time.Second) {
				t.Fatal("proof widened transport/connection bounds", time.Since(started), upgrades.Load(), calls.Load(), observed.grants.Load(), time.Duration(observed.usable.Load()))
			}
			assertNativeBudgetUnoccupied(t, db)
		})
	}
}

func assertNativeBudgetUnoccupied(t *testing.T, db *store.DB) {
	t.Helper()
	var episodes, attempts int
	var occupied bool
	if err := db.Pool.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM provider_session_recovery_episodes), (SELECT count(*) FROM provider_session_recovery_attempts), EXISTS(SELECT FROM provider_admission_ports WHERE lease_owner<>'')`).Scan(&episodes, &attempts, &occupied); err != nil {
		t.Fatal(err)
	}
	if episodes != 0 || attempts != 0 || occupied {
		t.Fatal("healthy proof created recovery or retained ownership", episodes, attempts, occupied)
	}
}

func TestNativeProofBudgetKeepsQueueCallerAndHoldBounds(t *testing.T) {
	for _, operation := range []string{"startup", "stability"} {
		for _, mode := range []string{"queue-expiry", "caller-expiry", "hold-expiry"} {
			t.Run(operation+"/"+mode, func(t *testing.T) {
				db := providerSQLFixture(t)
				var upgrades, calls atomic.Int32
				closed := make(chan struct{}, 1)
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					upgrades.Add(1)
					socket, err := websocket.Accept(w, r, nil)
					if err != nil {
						return
					}
					defer socket.CloseNow()
					defer func() { closed <- struct{}{} }()
					if _, _, err := socket.Read(r.Context()); err == nil {
						calls.Add(1)
						// A healthy established socket with an intentionally stalled
						// response must still end at its actual lease deadline.
						_, _, _ = socket.Read(r.Context())
					}
				}))
				defer server.Close()
				client := New(nativeStartupConfig(t, server.URL))
				client.Config.ProviderAdmission = config.ProviderAdmission{Required: true, QueueWait: 60 * time.Millisecond, SessionHold: 250 * time.Millisecond}
				observed := &nativeBudgetAdmission{DB: db}
				client.Admission = observed
				var holder *AdmissionLease
				if mode != "hold-expiry" {
					var err error
					holder, err = admittedClient(db, server.URL, time.Second).AcquireProviderSession(context.Background(), "ogmios")
					if err != nil {
						t.Fatal(err)
					}
					defer holder.Close()
				}
				ctx := context.Background()
				if mode == "caller-expiry" {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, 25*time.Millisecond)
					defer cancel()
				}
				started := time.Now()
				var err error
				if operation == "startup" {
					err = client.VerifyNativeStartup(ctx)
				} else {
					var tip Point
					tip, err = client.VerifyChainStability(ctx, Point{Slot: 100, Hash: strings.Repeat("a", 64)})
					if tip != (Point{}) {
						t.Fatal("unfinished proof returned a tip", tip)
					}
				}
				if err == nil || time.Since(started) > time.Second {
					t.Fatal("native proof ignored bounded failure", err, time.Since(started))
				}
				if mode == "hold-expiry" {
					select {
					case <-closed:
					case <-time.After(time.Second):
						t.Fatal("actual lease expiry retained its peer")
					}
					if upgrades.Load() != 1 || calls.Load() != 1 || observed.grants.Load() != 1 || observed.usable.Load() > int64(250*time.Millisecond) {
						t.Fatal("hold expiry widened transport or retried", upgrades.Load(), calls.Load(), observed.grants.Load(), time.Duration(observed.usable.Load()))
					}
				} else {
					if upgrades.Load() != 0 || calls.Load() != 0 || observed.grants.Load() != 0 {
						t.Fatal("expired admission opened transport", upgrades.Load(), calls.Load(), observed.grants.Load())
					}
					if err := holder.Close(); err != nil {
						t.Fatal(err)
					}
				}
				assertNativeBudgetUnoccupied(t, db)
				var waiters int
				if err := db.Pool.QueryRow(context.Background(), `SELECT count(*) FROM provider_admission_waiters`).Scan(&waiters); err != nil || waiters != 0 {
					t.Fatal("failed proof retained an admission waiter", waiters, err)
				}
			})
		}
	}
}

func TestNativeProofInvalidBudgetStopsBeforeAdmission(t *testing.T) {
	db := providerSQLFixture(t)
	var upgrades atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upgrades.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	for _, operation := range []string{"startup", "stability"} {
		for _, policy := range []config.ProviderAdmission{
			{Required: true, QueueWait: -time.Second},
			{Required: true, QueueWait: 15*time.Second + time.Millisecond},
			{Required: true, SessionHold: 99 * time.Millisecond},
			{Required: true, SessionHold: 8*time.Second + time.Millisecond},
		} {
			client := New(nativeStartupConfig(t, server.URL))
			client.Config.ProviderAdmission = policy
			observed := &nativeBudgetAdmission{DB: db}
			client.Admission = observed
			var err error
			if operation == "startup" {
				err = client.VerifyNativeStartup(context.Background())
			} else {
				_, err = client.VerifyChainStability(context.Background(), Point{Slot: 100, Hash: strings.Repeat("a", 64)})
			}
			if err == nil || upgrades.Load() != 0 || observed.grants.Load() != 0 {
				t.Fatal("invalid operation budget admitted transport", operation, policy, err, upgrades.Load(), observed.grants.Load())
			}
		}
	}
	assertNativeBudgetUnoccupied(t, db)
}
