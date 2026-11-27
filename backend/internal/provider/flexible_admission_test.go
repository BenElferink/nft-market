package provider

import (
	"context"
	"crypto/rand"
	"encoding/hex"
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

func flexibleClient(db *store.DB, endpoint string, hold time.Duration) *Client {
	c := New(config.Config{Public: config.Public{Network: "mainnet", NetworkMagic: 764824073}, OgmiosURL: endpoint,
		ProviderAdmission: config.ProviderAdmission{Required: true, Plan: "flexible", SessionHold: hold, QueueWait: 3 * time.Second}})
	c.ConfigureAdmission(db)
	return c
}

// heldPeer accepts Ogmios WebSockets and keeps them open until the client
// closes, counting the most that were open at once.
func heldPeer(active, maxActive *atomic.Int32) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		socket, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer socket.CloseNow()
		n := active.Add(1)
		defer active.Add(-1)
		for {
			m := maxActive.Load()
			if n <= m || maxActive.CompareAndSwap(m, n) {
				break
			}
		}
		_, _, _ = socket.Read(r.Context())
	}
}

func episodeCounts(t *testing.T, db *store.DB) (open, total int) {
	t.Helper()
	if err := db.Pool.QueryRow(context.Background(), `SELECT count(*) FILTER (WHERE resolved_at IS NULL),count(*) FROM provider_session_recovery_episodes`).Scan(&open, &total); err != nil {
		t.Fatal(err)
	}
	return
}

// Deploy overlap on Flexible: an old and a new broker (two clients) hold up to
// five sessions at once without waiting on each other; a sixth waits for a
// release instead of failing (#365).
func TestFlexibleOgmiosDeployOverlapHoldsFiveSessions(t *testing.T) {
	db := providerSQLFixture(t)
	var active, maxActive atomic.Int32
	server := httptest.NewServer(heldPeer(&active, &maxActive))
	defer server.Close()
	old, next := flexibleClient(db, server.URL, 8*time.Second), flexibleClient(db, server.URL, 8*time.Second)
	sessions := make([]*Session, 0, 5)
	for i := 0; i < 5; i++ {
		c := old
		if i%2 == 1 {
			c = next
		}
		started := time.Now()
		s, err := c.Connect(context.Background())
		if err != nil {
			t.Fatal("session", i, err)
		}
		if time.Since(started) > time.Second {
			t.Fatal("overlapping session waited", i, time.Since(started))
		}
		sessions = append(sessions, s)
	}
	if got := maxActive.Load(); got != 5 {
		t.Fatal("concurrent sessions", got)
	}
	sixth := make(chan error, 1)
	go func() {
		s, err := next.Connect(context.Background())
		if s != nil {
			defer s.Close()
		}
		sixth <- err
	}()
	select {
	case err := <-sixth:
		t.Fatal("a sixth connection was admitted beyond the plan limit", err)
	case <-time.After(500 * time.Millisecond):
	}
	sessions[0].Close()
	select {
	case err := <-sixth:
		if err != nil {
			t.Fatal("sixth session after a release", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("a released slot was not reused")
	}
	for _, s := range sessions[1:] {
		s.Close()
	}
	if got := maxActive.Load(); got > 5 {
		t.Fatal("exceeded the plan limit", got)
	}
	if open, total := episodeCounts(t, db); open != 0 || total != 0 {
		t.Fatal("overlap opened recovery episodes", open, total)
	}
}

// A burst of crashed owners (taken, never released) is replaced as soon as each
// slot's hold and grace pass: well past Free's 6-per-hour and 24-per-day caps,
// with no episode and no five-minute escalation. An episode the Free routine
// left open is resolved by the first Flexible take of its slot.
func TestFlexibleOgmiosReplacementBurstHasNoBudget(t *testing.T) {
	db := providerSQLFixture(t)
	free := admittedClient(db, "http://127.0.0.1:1", time.Second)
	seedAbandonedRecovery(t, db, free)
	port, err := free.admissionPort("ogmios")
	if err != nil {
		t.Fatal(err)
	}
	// A Free take of the expired owner opens the episode and reserves a
	// candidate, which then expires too: the state #364 left in production.
	candidate := store.ProviderSessionRequest{Port: port, Owner: strings.Repeat("c", 32), Wait: time.Second, Hold: time.Second, Grace: 2 * time.Second}
	if d, err := db.ProviderSession(context.Background(), "take", candidate); err != nil || !d.Allowed || !d.Recovering {
		t.Fatal("Free recovery candidate", d, err)
	}
	if _, err = db.Pool.Exec(context.Background(), `UPDATE provider_admission_ports SET usable_until=clock_timestamp()-interval '1 second',expires_at=clock_timestamp()-interval '1 millisecond' WHERE provider='ogmios'`); err != nil {
		t.Fatal(err)
	}
	if open, _ := episodeCounts(t, db); open != 1 {
		t.Fatal("seed episode", open)
	}
	take := func() (store.ProviderSessionDecision, error) {
		var nonce [16]byte
		_, _ = rand.Read(nonce[:])
		r := store.ProviderSessionRequest{Port: port, Owner: hex.EncodeToString(nonce[:]), Hold: 100 * time.Millisecond, Grace: 2 * time.Second, Slots: 5}
		return db.ProviderSession(context.Background(), "take", r)
	}
	const crashes = 30
	started := time.Now()
	for granted := 0; granted < crashes; {
		d, err := take()
		if err != nil {
			t.Fatal(err)
		}
		if d.Allowed {
			granted++ // the owner "crashes": never checks, never releases
			continue
		}
		if d.RetryAfter <= 0 || d.RetryAfter > 8*time.Second {
			t.Fatal("unbounded retry", d.RetryAfter)
		}
		time.Sleep(d.RetryAfter)
		if time.Since(started) > 30*time.Second {
			t.Fatal("replacement burst stalled", granted)
		}
	}
	// 30 replacements over five slots need six rounds of hold+grace (~2.1 s).
	if elapsed := time.Since(started); elapsed > 20*time.Second {
		t.Fatal("replacements were throttled", elapsed)
	}
	if open, total := episodeCounts(t, db); open != 0 || total != 1 {
		t.Fatal("Flexible kept or opened recovery episodes", open, total)
	}
}

// A provider failure on Flexible records no episode and only defers the next
// take briefly, through the port's shared cooldown.
func TestFlexibleOgmiosFailureBacksOffBriefly(t *testing.T) {
	db := providerSQLFixture(t)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	client := flexibleClient(db, server.URL, time.Second)
	if s, err := client.Connect(context.Background()); s != nil || err == nil {
		t.Fatal("refused upgrade returned a session", s, err)
	}
	started := time.Now()
	if s, err := client.Connect(context.Background()); s != nil || err == nil {
		t.Fatal("refused upgrade returned a session", s, err)
	}
	waited := time.Since(started)
	if waited < time.Second || waited > 3*time.Second || requests.Load() != 2 {
		t.Fatal("failure backoff not short and bounded", waited, requests.Load())
	}
	if open, total := episodeCounts(t, db); open != 0 || total != 0 {
		t.Fatal("Flexible failure opened recovery", open, total)
	}
}

// Free is unchanged: the same refused upgrade still opens a recovery episode,
// and the Free client never touches a derived slot row.
func TestFreeOgmiosAdmissionUnchangedBesideFlexible(t *testing.T) {
	db := providerSQLFixture(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	client := admittedClient(db, server.URL, time.Second)
	if client.Config.ProviderAdmission.Defaults().OgmiosConnections() != 1 {
		t.Fatal("Free admits more than one Ogmios connection")
	}
	if s, err := client.Connect(context.Background()); s != nil || err == nil {
		t.Fatal("refused upgrade returned a session", s, err)
	}
	var rows int
	if err := db.Pool.QueryRow(context.Background(), `SELECT count(*) FROM provider_admission_ports WHERE provider='ogmios'`).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if open, _ := episodeCounts(t, db); open != 1 || rows != 1 {
		t.Fatal("Free admission changed", open, rows)
	}
}
