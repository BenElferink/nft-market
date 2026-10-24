package provider

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
)

func providerSQLFixture(t *testing.T) *store.DB {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL absent; real PostgreSQL provider integration not run")
	}
	u, e := url.Parse(raw)
	if e != nil || !config.Loopback(u.Hostname()) || u.Path != "/aggro_go_ci" || u.RawQuery != "" {
		t.Fatal("provider integration requires unmodified loopback aggro_go_ci")
	}
	ctx := context.Background()
	db, e := store.Open(ctx, config.Config{DatabaseURL: raw})
	if e != nil {
		t.Fatal(e)
	}
	conn, e := db.Pool.Acquire(ctx)
	if e != nil {
		db.Close()
		t.Fatal(e)
	}
	host, _, e := net.SplitHostPort(conn.Conn().PgConn().Conn().RemoteAddr().String())
	if e != nil || !config.Loopback(host) {
		conn.Release()
		db.Close()
		t.Fatal("unsafe provider integration peer")
	}
	for {
		var locked bool
		if e = conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(714903518)`).Scan(&locked); e != nil {
			conn.Release()
			db.Close()
			t.Fatal(e)
		}
		if locked {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Cleanup(func() { conn.Exec(ctx, `SELECT pg_advisory_unlock(714903518)`); conn.Release(); db.Close() })
	if _, e = conn.Exec(ctx, `DROP SCHEMA IF EXISTS console_auth CASCADE; DROP SCHEMA IF EXISTS console_observe CASCADE; DROP SCHEMA public CASCADE; CREATE SCHEMA public`); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Migrate(ctx); e != nil {
		t.Fatal(e)
	}
	return db
}
func admittedClient(db *store.DB, endpoint string, hold time.Duration) *Client {
	c := New(config.Config{Public: config.Public{Network: "mainnet", NetworkMagic: 764824073}, OgmiosURL: endpoint, ProviderAdmission: config.ProviderAdmission{Required: true, SessionHold: hold, QueueWait: 3 * time.Second}})
	c.ConfigureAdmission(db)
	return c
}
func websocketPeer(active, maxActive, calls *atomic.Int32) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		socket, e := websocket.Accept(w, r, nil)
		if e != nil {
			return
		}
		defer socket.CloseNow()
		n := active.Add(1)
		defer active.Add(-1)
		for {
			old := maxActive.Load()
			if n <= old || maxActive.CompareAndSwap(old, n) {
				break
			}
		}
		for {
			_, b, e := socket.Read(r.Context())
			if e != nil {
				return
			}
			calls.Add(1)
			var request struct {
				ID int `json:"id"`
			}
			if json.Unmarshal(b, &request) != nil {
				return
			}
			if e = socket.Write(r.Context(), websocket.MessageText, store.JSON(map[string]any{"id": request.ID, "result": map[string]any{"slot": 123}})); e != nil {
				return
			}
		}
	}
}
func TestGlobalOgmiosLeaseClosesBeforeNextReplicaAndFencesCalls(t *testing.T) {
	db := providerSQLFixture(t)
	var active, peak, calls atomic.Int32
	server := httptest.NewServer(websocketPeer(&active, &peak, &calls))
	defer server.Close()
	c1, c2 := admittedClient(db, server.URL, 250*time.Millisecond), admittedClient(db, server.URL, 250*time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	first, e := c1.Connect(WithAdmissionClass(ctx, AdmissionIngestion))
	if e != nil {
		t.Fatal(e)
	}
	defer first.Close()
	if _, e = first.Call(ctx, "queryNetwork/tip", map[string]any{}); e != nil {
		t.Fatal(e)
	}
	connected := make(chan *Session, 1)
	failed := make(chan error, 1)
	go func() {
		s, e := c2.Connect(WithAdmissionClass(ctx, AdmissionTransaction))
		if e != nil {
			failed <- e
			return
		}
		connected <- s
	}()
	select {
	case s := <-connected:
		s.Close()
		t.Fatal("replica skipped active lease/reconnect quarantine")
	case e := <-failed:
		t.Fatal(e)
	case <-time.After(400 * time.Millisecond):
	}
	if _, e = first.Call(ctx, "queryNetwork/tip", map[string]any{}); !errors.Is(e, ErrAdmissionLeaseLost) {
		t.Fatal("expired holder issued a protocol call", e)
	}
	select {
	case s := <-connected:
		s.Close()
	case e := <-failed:
		t.Fatal(e)
	case <-ctx.Done():
		t.Fatal("fresh transaction never received the next turn")
	}
	if peak.Load() != 1 || calls.Load() != 1 {
		t.Fatal("physical session overlap or fenced write", peak.Load(), calls.Load())
	}
}
func TestKupo429DoesNotAmplifyAcrossReplicas(t *testing.T) {
	db := providerSQLFixture(t)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1); w.WriteHeader(429) }))
	defer server.Close()
	for i := 0; i < 3; i++ {
		c := New(config.Config{Public: config.Public{Network: "mainnet"}, KupoURL: server.URL, ProviderAdmission: config.ProviderAdmission{Required: true}})
		c.ConfigureAdmission(db)
		var out any
		var e error
		if i < 2 {
			_, e = c.Matches(WithPublicBudget(context.Background()), "*", url.Values{"unspent": {""}, "order": {"oldest_first"}})
		} else {
			e = c.Request(WithPublicBudget(context.Background()), "GET", server.URL+"/checkpoints", "", nil, &out, 100)
		}
		var capacity AdmissionError
		if !errors.As(e, &capacity) {
			t.Fatal("provider throttling did not expose retry-after", e)
		}
	}
	if requests.Load() != 1 {
		t.Fatal("replicas amplified a shared429", requests.Load())
	}
}
func TestAdmissionDatabaseFailureFailsClosedBeforeProviderIO(t *testing.T) {
	db := providerSQLFixture(t)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1); fmt.Fprint(w, `{}`) }))
	defer server.Close()
	c := New(config.Config{Public: config.Public{Network: "mainnet"}, KupoURL: server.URL, ProviderAdmission: config.ProviderAdmission{Required: true}})
	c.ConfigureAdmission(db)
	// An actual SQL failure (not a stub) cannot turn into an unadmitted request.
	if _, e := db.Pool.Exec(context.Background(), `DROP FUNCTION provider_request_reserve(text,text,text,smallint,integer)`); e != nil {
		t.Fatal(e)
	}
	var out any
	e := c.Request(context.Background(), "GET", server.URL+"/checkpoints", "", nil, &out, 100)
	if !errors.Is(e, ErrAdmissionUnavailable) || requests.Load() != 0 {
		t.Fatal("SQL outage bypassed global admission", e, requests.Load())
	}
	if strings.Contains(e.Error(), "provider_request_reserve") {
		t.Fatal("database details leaked", e)
	}
}

// This child opens a real socket and then waits. Its parent kills it without
// running a defer, proving OS peer closure and SQL ownership are different.
func TestProviderAdmissionCrashHelper(t *testing.T) {
	if os.Getenv("NFT183_CRASH_CHILD") != "yes" {
		t.Skip("child process helper")
	}
	db, e := store.Open(context.Background(), config.Config{DatabaseURL: os.Getenv("TEST_DATABASE_URL")})
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	c := admittedClient(db, os.Getenv("NFT183_FIXTURE_ENDPOINT"), 8*time.Second)
	s, e := c.Connect(WithAdmissionClass(context.Background(), AdmissionIngestion))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	fmt.Println("NFT183_CONNECTED")
	select {}
}
func TestCrashedProcessRequiresOwnerConfirmedPhysicalTermination(t *testing.T) {
	db := providerSQLFixture(t)
	var active, peak, calls atomic.Int32
	server := httptest.NewServer(websocketPeer(&active, &peak, &calls))
	defer server.Close()
	child := exec.Command(os.Args[0], "-test.run=^TestProviderAdmissionCrashHelper$")
	child.Env = append(os.Environ(), "NFT183_CRASH_CHILD=yes", "NFT183_FIXTURE_ENDPOINT="+server.URL)
	stdout, e := child.StdoutPipe()
	if e != nil {
		t.Fatal(e)
	}
	child.Stderr = child.Stdout
	if e = child.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() { child.Process.Kill(); child.Wait() }()
	ready := make(chan bool, 1)
	go func() {
		scan := bufio.NewScanner(stdout)
		for scan.Scan() {
			if scan.Text() == "NFT183_CONNECTED" {
				ready <- true
				return
			}
		}
		ready <- false
	}()
	select {
	case ok := <-ready:
		if !ok {
			t.Fatal("child did not open a physical session")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("child start deadline")
	}
	// Freeze the process with its real upstream socket still open. SQL expiry
	// must fence it without granting a second physical session.
	if e = child.Process.Signal(syscall.SIGSTOP); e != nil {
		t.Fatal(e)
	}
	if _, e = db.Pool.Exec(context.Background(), `UPDATE provider_admission_ports SET usable_until=clock_timestamp()-interval '1 second',expires_at=clock_timestamp()-interval '1 millisecond' WHERE provider='ogmios'`); e != nil {
		t.Fatal(e)
	}
	frozenReplica := admittedClient(db, server.URL, 250*time.Millisecond)
	frozenReplica.Config.ProviderAdmission.QueueWait = 100 * time.Millisecond
	if s, e := frozenReplica.Connect(WithAdmissionClass(context.Background(), AdmissionTransaction)); e == nil {
		s.Close()
		t.Fatal("frozen peer was overlapped after SQL expiry")
	}
	if active.Load() != 1 || peak.Load() != 1 {
		t.Fatal("frozen process lost or multiplied its physical peer", active.Load(), peak.Load())
	}
	if e = child.Process.Kill(); e != nil {
		t.Fatal(e)
	}
	child.Wait()
	deadline := time.Now().Add(time.Second)
	for active.Load() != 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if active.Load() != 0 {
		t.Fatal("OS crash did not close the physical peer")
	}
	// Advance only the isolated fixture's DB deadline; no live clock/config changes.
	if _, e = db.Pool.Exec(context.Background(), `UPDATE provider_admission_ports SET usable_until=clock_timestamp()-interval '1 second',expires_at=clock_timestamp()-interval '1 millisecond' WHERE provider='ogmios'`); e != nil {
		t.Fatal(e)
	}
	replica := admittedClient(db, server.URL, 250*time.Millisecond)
	replica.Config.ProviderAdmission.QueueWait = 100 * time.Millisecond
	if s, e := replica.Connect(WithAdmissionClass(context.Background(), AdmissionTransaction)); e == nil {
		s.Close()
		t.Fatal("expired unacknowledged crash lease was automatically reused")
	}
	var p store.AdmissionPort
	var owner string
	var token int64
	if e = db.Pool.QueryRow(context.Background(), `SELECT network,provider,port_id,lease_owner,lease_token FROM provider_admission_ports WHERE provider='ogmios'`).Scan(&p.Network, &p.Provider, &p.ID, &owner, &token); e != nil {
		t.Fatal(e)
	}
	// Both observations above are required evidence; expiry alone was insufficient.
	ok, e := db.ConfirmProviderSessionTerminated(context.Background(), p, owner, token, strings.Repeat("b", 64))
	if e != nil || !ok {
		t.Fatal("confirmed local recovery failed", ok, e)
	}
	replica.Config.ProviderAdmission.QueueWait = 3 * time.Second
	s, e := replica.Connect(WithAdmissionClass(context.Background(), AdmissionTransaction))
	if e != nil {
		t.Fatal(e)
	}
	s.Close()
	if peak.Load() != 1 {
		t.Fatal("crash recovery overlapped physical peers", peak.Load())
	}
	var receipts int
	if e = db.Pool.QueryRow(context.Background(), `SELECT count(*) FROM provider_session_recoveries WHERE confirmation_sha256=$1`, strings.Repeat("b", 64)).Scan(&receipts); e != nil || receipts != 1 {
		t.Fatal("recovery lost confirmation receipt", receipts, e)
	}
}

type failedReleaseAdmission struct{ *store.DB }

func (db failedReleaseAdmission) ProviderSession(ctx context.Context, action string, r store.ProviderSessionRequest) (store.ProviderSessionDecision, error) {
	if action == "release" {
		return store.ProviderSessionDecision{}, errors.New("fixture lost SQL release response")
	}
	return db.DB.ProviderSession(ctx, action, r)
}
func TestFailedReleaseKeepsOwnershipAndRequiresConfirmedRecovery(t *testing.T) {
	db := providerSQLFixture(t)
	var active, peak, calls atomic.Int32
	server := httptest.NewServer(websocketPeer(&active, &peak, &calls))
	defer server.Close()
	c := admittedClient(db, server.URL, 250*time.Millisecond)
	c.Admission = failedReleaseAdmission{db}
	s, e := c.Connect(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	s.Close()
	if e = s.lease.Close(); !errors.Is(e, ErrAdmissionUnavailable) {
		t.Fatal("repeated Close forgot the failed release", e)
	}
	if _, e = db.Pool.Exec(context.Background(), `UPDATE provider_admission_ports SET usable_until=clock_timestamp()-interval '1 second',expires_at=clock_timestamp()-interval '1 millisecond' WHERE provider='ogmios'`); e != nil {
		t.Fatal(e)
	}
	replica := admittedClient(db, server.URL, 250*time.Millisecond)
	replica.Config.ProviderAdmission.QueueWait = 100 * time.Millisecond
	if next, e := replica.Connect(context.Background()); e == nil {
		next.Close()
		t.Fatal("lost SQL release was treated as a free slot")
	}
	metrics, e := db.ProviderAdmissionMetrics(context.Background())
	if e != nil || len(metrics) != 1 || store.Number(metrics[0], "blockedExpiredSessions") != 1 {
		t.Fatal("blocked expired lease not visible", metrics, e)
	}
}
func TestUnconfirmedTransportCloseDoesNotReleaseSQLLease(t *testing.T) {
	db := providerSQLFixture(t)
	c := admittedClient(db, "http://127.0.0.1:65534", 250*time.Millisecond)
	lease, e := c.AcquireProviderSession(context.Background(), "ogmios")
	if e != nil {
		t.Fatal(e)
	}
	lease.OnExpireChecked(func() error { return errors.New("physical transport termination not confirmed") })
	if e = lease.Close(); !errors.Is(e, ErrAdmissionUnavailable) {
		t.Fatal("unconfirmed transport close was successful", e)
	}
	var owner string
	if e = db.Pool.QueryRow(context.Background(), `SELECT lease_owner FROM provider_admission_ports WHERE provider='ogmios'`).Scan(&owner); e != nil || owner == "" {
		t.Fatal("physical termination failure released SQL ownership", owner, e)
	}
}

func TestQueriedMatchesUsesGlobalSQLQuotaAcrossReplicas(t *testing.T) {
	db := providerSQLFixture(t)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Query().Get("order") != "oldest_first" || r.URL.Query().Get("created_after") != "100" {
			t.Error("admission changed query filters", r.URL.RawQuery)
		}
		w.Write([]byte(`[]`))
	}))
	defer server.Close()
	clients := []*Client{}
	for i := 0; i < 7; i++ {
		c := New(config.Config{Public: config.Public{Network: "mainnet"}, KupoURL: server.URL, ProviderAdmission: config.ProviderAdmission{Required: true}})
		c.ConfigureAdmission(db)
		clients = append(clients, c)
	}
	start := make(chan struct{})
	results := make(chan error, len(clients))
	for i, c := range clients {
		go func(i int, c *Client) {
			<-start
			// All classes return immediately on capacity. Three public plus one
			// ingestion and one transaction reservation fit the reciprocal Free cap.
			class := AdmissionPublic
			if i == 0 {
				class = AdmissionIngestion
			}
			if i == 1 {
				class = AdmissionTransaction
			}
			// Bound protected callers to one attempt within this sliding second.
			c.Config.ProviderAdmission.QueueWait = 50 * time.Millisecond
			_, err := c.Matches(WithAdmissionClass(context.Background(), class), "*", url.Values{"unspent": {""}, "order": {"oldest_first"}, "created_after": {"100"}})
			results <- err
		}(i, c)
	}
	close(start)
	var accepted, rejected int
	for range clients {
		err := <-results
		var capacity AdmissionError
		switch {
		case err == nil:
			accepted++
		case errors.As(err, &capacity):
			rejected++
		default:
			t.Fatal(err)
		}
	}
	if accepted != 5 || rejected != 2 || requests.Load() != 5 {
		t.Fatalf("queried matches escaped global5RPS: admitted=%d rejected=%d actual=%d", accepted, rejected, requests.Load())
	}
	var calls int64
	if err := db.Pool.QueryRow(context.Background(), `SELECT protocol_calls FROM provider_admission_ports WHERE provider='kupo'`).Scan(&calls); err != nil || calls != 5 {
		t.Fatal("SQL did not meter actual queried calls", calls, err)
	}
}
