//go:build darwin || linux

package provider

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/benelferink/nft-market/backend/internal/testdb"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
)

// This unsigned, noncanonical CBOR body is synthetic. It is only evaluated by
// the loopback peer; no transaction is signed, submitted or sent to a provider.
const physicalFixtureCBOR = "84a503192710020a018000800801a0f5f6"

type physicalPoint struct {
	Slot int64  `json:"slot"`
	Hash string `json:"id"`
}

var physicalCheckpoint = physicalPoint{Slot: 9876, Hash: strings.Repeat("ab", 32)}

type physicalQualificationPeer struct {
	allowOverlap                                      bool // This test-only mode deliberately supplies no upstream capacity fence.
	holdEvaluation                                    atomic.Bool
	evaluationHeld, releaseEvaluation, evaluationSent chan struct{}
	active, peak, upgrades, rejected                  atomic.Int32
	proofs                                            atomic.Int32
	occupied                                          atomic.Bool // Explicit simulated upstream single-session enforcement.
	accountingOccupied                                atomic.Bool // Deliberately independent from physical EOF.
	mu                                                sync.Mutex
	points                                            []physicalPoint
	bodies                                            []string
}

func (p *physicalQualificationPeer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.upgrades.Add(1)
	if p.accountingOccupied.Load() || (!p.allowOverlap && !p.occupied.CompareAndSwap(false, true)) {
		p.rejected.Add(1)
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, `{"message":"Connection limit exceeded"}`)
		return
	}
	if !p.allowOverlap {
		defer p.occupied.Store(false)
	}
	socket, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer socket.CloseNow()
	n := p.active.Add(1)
	defer p.active.Add(-1)
	for {
		old := p.peak.Load()
		if n <= old || p.peak.CompareAndSwap(old, n) {
			break
		}
	}
	socket.SetReadLimit(1 << 20)
	for {
		_, raw, err := socket.Read(r.Context())
		if err != nil {
			return
		}
		var request struct {
			ID     int    `json:"id"`
			Method string `json:"method"`
			Params struct {
				Points      []physicalPoint `json:"points"`
				Transaction struct {
					CBOR string `json:"cbor"`
				} `json:"transaction"`
			} `json:"params"`
		}
		if json.Unmarshal(raw, &request) != nil {
			return
		}
		var result any
		switch request.Method {
		case "queryNetwork/genesisConfiguration":
			p.proofs.Add(1)
			result = store.Document{"networkMagic": 764824073}
		case "findIntersection":
			if len(request.Params.Points) != 1 {
				return
			}
			point := request.Params.Points[0]
			p.mu.Lock()
			p.points = append(p.points, point)
			p.mu.Unlock()
			result = store.Document{"intersection": point}
		case "evaluateTransaction":
			body := request.Params.Transaction.CBOR
			tx, err := cardano.ParseTransaction(body)
			if err != nil {
				return
			}
			p.mu.Lock()
			p.bodies = append(p.bodies, body)
			p.mu.Unlock()
			result = store.Document{"bodyHash": tx.Hash}
		default:
			return
		}
		held := request.Method == "evaluateTransaction" && p.holdEvaluation.CompareAndSwap(true, false)
		if held {
			close(p.evaluationHeld)
			select {
			case <-p.releaseEvaluation:
			case <-r.Context().Done():
				return
			}
		}
		if socket.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"id": request.ID, "result": result})) != nil {
			return
		}
		if held {
			close(p.evaluationSent)
		}
	}
}
func physicalRoundTrip(ctx context.Context, session *Session) error {
	result, err := session.Call(ctx, "findIntersection", store.Document{"points": []physicalPoint{physicalCheckpoint}})
	if err != nil {
		return err
	}
	point, ok := result["intersection"].(map[string]any)
	if !ok || store.Number(point, "slot") != physicalCheckpoint.Slot || store.String(point, "id") != physicalCheckpoint.Hash {
		return errors.New("retained checkpoint identity changed")
	}
	tx, err := cardano.ParseTransaction(physicalFixtureCBOR)
	if err != nil {
		return err
	}
	result, err = session.Call(ctx, "evaluateTransaction", store.Document{"transaction": store.Document{"cbor": physicalFixtureCBOR}})
	if err != nil {
		return err
	}
	if store.String(result, "bodyHash") != tx.Hash {
		return errors.New("original body hash changed")
	}
	return nil
}

type pausedPhysicalAdmission struct {
	*store.DB
	armed  atomic.Bool
	once   sync.Once
	resume chan struct{}
}

func (a *pausedPhysicalAdmission) RecordProviderMetric(ctx context.Context, port store.AdmissionPort, kind string, count int) error {
	err := a.DB.RecordProviderMetric(ctx, port, kind, count)
	if err == nil && kind == "message" && a.armed.Load() {
		a.once.Do(func() { fmt.Println("NFT203_BEFORE_WRITE"); <-a.resume })
	}
	return err
}

// Invoked only by this test binary's parent. It opens a real SQL-admitted socket
// and acknowledges both identity checks before the parent stops/kills it.
func TestPhysicalQualificationProcessHelper(t *testing.T) {
	if os.Getenv("NFT203_PHYSICAL_CHILD") != "yes" {
		t.Skip("physical qualification subprocess only")
	}
	raw := os.Getenv("TEST_DATABASE_URL")
	u, err := url.Parse(raw)
	endpoint := os.Getenv("NFT203_PEER_URL")
	peer, peerErr := url.Parse(endpoint)
	if err != nil || !config.Loopback(u.Hostname()) || u.Path != "/aggro_go_ci" || u.RawQuery != "" || peerErr != nil || !config.Loopback(peer.Hostname()) || peer.User != nil || peer.RawQuery != "" {
		t.Fatal("unsafe physical qualification target")
	}
	db := &store.DB{Pool: testdb.OpenExisting(t)}
	defer db.Close()
	client := admittedClient(db, endpoint, 2*time.Second)
	paused := &pausedPhysicalAdmission{DB: db, resume: make(chan struct{})}
	client.Admission = paused
	session, err := client.Connect(WithAdmissionClass(context.Background(), AdmissionIngestion))
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if err = physicalRoundTrip(context.Background(), session); err != nil {
		t.Fatal(err)
	}
	fmt.Println("NFT203_READY")
	commands := bufio.NewScanner(os.Stdin)
	for commands.Scan() {
		switch commands.Text() {
		case "paused-call", "response-call":
			paused.armed.Store(commands.Text() == "paused-call")
			go func() {
				_, err := session.Call(context.Background(), "evaluateTransaction", store.Document{"transaction": store.Document{"cbor": physicalFixtureCBOR}})
				if !errors.Is(err, ErrAdmissionLeaseLost) {
					t.Error("resumed holder emitted or lost its fence", err)
					return
				}
				fmt.Println("NFT203_FENCED")
			}()
		case "resume-write":
			close(paused.resume)
		case "check":
			_, err = session.Call(context.Background(), "evaluateTransaction", store.Document{"transaction": store.Document{"cbor": physicalFixtureCBOR}})
			if !errors.Is(err, ErrAdmissionLeaseLost) {
				t.Fatal("stale holder sent or lost its fence", err)
			}
			fmt.Println("NFT203_FENCED")
		case "exit":
			return
		default:
			t.Fatal("unknown physical qualification command")
		}
	}
	if err = commands.Err(); err != nil {
		t.Fatal(err)
	}
}

type physicalHolder struct {
	cmd    *exec.Cmd
	input  io.WriteCloser
	events chan string
	done   chan struct{}
	err    error
}

func startPhysicalHolder(t *testing.T, ctx context.Context, endpoint string) *physicalHolder {
	t.Helper()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(binary, "-test.run=^TestPhysicalQualificationProcessHelper$", "-test.timeout=20s")
	command.Env = []string{"NFT203_PHYSICAL_CHILD=yes", "NFT203_PEER_URL=" + endpoint, "TEST_DATABASE_URL=" + os.Getenv("TEST_DATABASE_URL")}
	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	command.Stderr = command.Stdout
	input, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	holder := &physicalHolder{cmd: command, input: input, events: make(chan string, 4), done: make(chan struct{})}
	if err = command.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		scanner := bufio.NewScanner(output)
		for scanner.Scan() {
			if strings.HasPrefix(scanner.Text(), "NFT203_") {
				holder.events <- scanner.Text()
			}
		}
		close(holder.events)
	}()
	go func() { holder.err = command.Wait(); close(holder.done) }()
	t.Cleanup(func() {
		input.Close()
		select {
		case <-holder.done:
			return
		default:
		}
		_ = command.Process.Kill()
		select {
		case <-holder.done:
		case <-time.After(2 * time.Second):
			t.Error("owned physical holder did not exit after kill")
		}
	})
	holder.await(t, ctx, "NFT203_READY")
	return holder
}
func (h *physicalHolder) await(t *testing.T, ctx context.Context, want string) {
	t.Helper()
	select {
	case event := <-h.events:
		if event != want {
			t.Fatalf("physical holder event %q, want %q", event, want)
		}
	case <-ctx.Done():
		t.Fatal("physical holder event deadline", ctx.Err())
	}
}
func waitPhysicalCondition(t *testing.T, ctx context.Context, label string, ready func() bool) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for !ready() {
		select {
		case <-ctx.Done():
			t.Fatal(label, ctx.Err())
		case <-ticker.C:
		}
	}
}
func seedPhysicalCheckpoint(t *testing.T, db *store.DB) []byte {
	t.Helper()
	if _, err := db.Pool.Exec(context.Background(), `INSERT INTO chain_history_cursor(chain,height,slot,block_hash,covered_slot,watch_hash,updated_at) VALUES('cardano',42,$1,$2,$1,repeat('cd',32),0)`, physicalCheckpoint.Slot, physicalCheckpoint.Hash); err != nil {
		t.Fatal(err)
	}
	return readPhysicalCheckpoint(t, db)
}
func readPhysicalCheckpoint(t *testing.T, db *store.DB) []byte {
	t.Helper()
	var raw []byte
	if err := db.Pool.QueryRow(context.Background(), `SELECT row_to_json(c) FROM operations.chain_history_cursor c WHERE chain='cardano'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	return raw
}

type physicalLease struct {
	Port  store.AdmissionPort
	Owner string
	Token int64
}

func readPhysicalLease(t *testing.T, db *store.DB) physicalLease {
	t.Helper()
	var lease physicalLease
	if err := db.Pool.QueryRow(context.Background(), `SELECT network,provider,port_id,lease_owner,lease_token FROM provider_admission_ports WHERE provider='ogmios'`).Scan(&lease.Port.Network, &lease.Port.Provider, &lease.Port.ID, &lease.Owner, &lease.Token); err != nil {
		t.Fatal(err)
	}
	return lease
}
func waitNaturalPhysicalExpiry(t *testing.T, ctx context.Context, db *store.DB) {
	t.Helper()
	var remaining float64
	if err := db.Pool.QueryRow(ctx, `SELECT greatest(0,extract(epoch FROM expires_at-clock_timestamp()))::double precision FROM provider_admission_ports WHERE provider='ogmios'`).Scan(&remaining); err != nil {
		t.Fatal(err)
	}
	timer := time.NewTimer(time.Duration(remaining*float64(time.Second)) + 20*time.Millisecond)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	var expired bool
	if err := db.Pool.QueryRow(ctx, `SELECT expires_at<=clock_timestamp() FROM provider_admission_ports WHERE provider='ogmios'`).Scan(&expired); err != nil || !expired {
		t.Fatal("natural lease expiry not observed", expired, err)
	}
}
func assertPhysicalBackpressure(t *testing.T, db *store.DB, endpoint string, peer *physicalQualificationPeer) {
	t.Helper()
	attempts := peer.upgrades.Load()
	type result struct {
		session *Session
		err     error
		elapsed time.Duration
	}
	results := make(chan result, 3)
	for i := 0; i < 3; i++ {
		go func() {
			client := admittedClient(db, endpoint, time.Second)
			client.Config.ProviderAdmission.QueueWait = 80 * time.Millisecond
			ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
			defer cancel()
			start := time.Now()
			session, err := client.Connect(WithAdmissionClass(ctx, AdmissionTransaction))
			results <- result{session, err, time.Since(start)}
		}()
	}
	for i := 0; i < 3; i++ {
		response := <-results
		if response.session != nil {
			response.session.Close()
			t.Fatal("blocked owner opened a physical session")
		}
		var capacity AdmissionError
		if !errors.As(response.err, &capacity) || capacity.RetryAfter <= 0 || response.elapsed > time.Second {
			t.Fatal("backpressure was not bounded typed capacity", response.err)
		}
	}
	if peer.upgrades.Load() != attempts {
		t.Fatal("blocked replicas amplified physical upgrades", attempts, peer.upgrades.Load())
	}
}
func assertPhysicalContinuity(t *testing.T, db *store.DB, peer *physicalQualificationPeer, before []byte, want int) {
	t.Helper()
	if string(readPhysicalCheckpoint(t, db)) != string(before) {
		t.Fatal("recovery changed the durable history checkpoint")
	}
	peer.mu.Lock()
	defer peer.mu.Unlock()
	if len(peer.points) != want || len(peer.bodies) != want {
		t.Fatal("unexpected replay or lost checkpoint/body call", len(peer.points), len(peer.bodies), want)
	}
	for _, point := range peer.points {
		if point != physicalCheckpoint {
			t.Fatal("reconnect changed checkpoint")
		}
	}
	for _, body := range peer.bodies {
		if body != physicalFixtureCBOR {
			t.Fatal("reconnect changed exact original CBOR")
		}
	}
	if peer.peak.Load() != 1 {
		t.Fatal("physical peers overlapped", peer.peak.Load())
	}
}

func TestPhysicalQualificationOSCrashAutomaticallyRecovers(t *testing.T) {
	db := providerSQLFixture(t)
	before := seedPhysicalCheckpoint(t, db)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	peer := &physicalQualificationPeer{}
	server := httptest.NewServer(peer)
	t.Cleanup(server.Close)
	holder := startPhysicalHolder(t, ctx, server.URL)
	original := readPhysicalLease(t, db)
	if err := holder.cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-holder.done:
		if holder.err == nil {
			t.Fatal("SIGKILL appeared graceful")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	waitPhysicalCondition(t, ctx, "crashed peer EOF", func() bool { return peer.active.Load() == 0 })
	waitNaturalPhysicalExpiry(t, ctx, db)
	type result struct {
		session *Session
		err     error
	}
	results := make(chan result, 3)
	for range 3 {
		go func() {
			client := admittedClient(db, server.URL, 2*time.Second)
			client.Config.ProviderAdmission.QueueWait = 100 * time.Millisecond
			session, err := client.Connect(WithAdmissionClass(ctx, AdmissionIngestion))
			results <- result{session, err}
		}()
	}
	var session *Session
	for range 3 {
		r := <-results
		if r.err == nil {
			if session != nil {
				r.session.Close()
				t.Fatal("multiple recovery candidates became usable")
			}
			session = r.session
		} else {
			var capacity AdmissionError
			if !errors.As(r.err, &capacity) {
				t.Fatal("untyped recovery backpressure", r.err)
			}
		}
	}
	if session == nil {
		t.Fatal("no crash recovery candidate connected")
	}
	defer session.Close()
	current := readPhysicalLease(t, db)
	if current.Token <= original.Token || current.Owner == original.Owner {
		t.Fatal("crash did not advance owner fence")
	}
	if err := physicalRoundTrip(ctx, session); err != nil {
		t.Fatal(err)
	}
	assertPhysicalContinuity(t, db, peer, before, 2)
	var episodes, manual int
	if err := db.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM provider_session_recovery_episodes WHERE predecessor_token=$1 AND predecessor_owner=$2 AND state='resolved' AND attempts=1),(SELECT count(*) FROM provider_session_recoveries)`, original.Token, original.Owner).Scan(&episodes, &manual); err != nil || episodes != 1 || manual != 0 {
		t.Fatal("crash recovery lost durable outcome or required manual confirmation", episodes, manual, err)
	}
	if peer.proofs.Load() != 1 || peer.upgrades.Load() != 2 {
		t.Fatal("recovery identity used an extra connection", peer.proofs.Load(), peer.upgrades.Load())
	}
	t.Log("SIGKILL + natural expiry: one of three replicas recovered automatically, same-socket network proof, persisted recovery, same checkpoint/body and zero manual confirmations")
}

func TestPhysicalQualificationFrozenHolderRecoversAfterSharedCooldown(t *testing.T) {
	db := providerSQLFixture(t)
	before := seedPhysicalCheckpoint(t, db)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	peer := &physicalQualificationPeer{}
	server := httptest.NewServer(peer)
	t.Cleanup(server.Close)
	holder := startPhysicalHolder(t, ctx, server.URL)
	original := readPhysicalLease(t, db)
	if _, err := fmt.Fprintln(holder.input, "paused-call"); err != nil {
		t.Fatal(err)
	}
	holder.await(t, ctx, "NFT203_BEFORE_WRITE")
	if err := holder.cmd.Process.Signal(syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	waitNaturalPhysicalExpiry(t, ctx, db)
	if peer.active.Load() != 1 {
		t.Fatal("SQL expiry proved physical close unexpectedly", peer.active.Load())
	}
	candidate := admittedClient(db, server.URL, 2*time.Second)
	rejected, err := candidate.Connect(WithAdmissionClass(ctx, AdmissionIngestion))
	if rejected != nil {
		rejected.Close()
		t.Fatal("simulated upstream accepted overlap")
	}
	var status HTTPError
	if !errors.As(err, &status) || status.Status != http.StatusTooManyRequests {
		t.Fatal("occupied upstream did not preserve429", err)
	}
	assertPhysicalBackpressure(t, db, server.URL, peer)
	if peer.rejected.Load() != 1 || peer.peak.Load() != 1 {
		t.Fatal("replacement amplified or overlapped", peer.rejected.Load(), peer.peak.Load())
	}
	if err := holder.cmd.Process.Signal(syscall.SIGCONT); err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintln(holder.input, "resume-write"); err != nil {
		t.Fatal(err)
	}
	holder.await(t, ctx, "NFT203_FENCED")
	waitPhysicalCondition(t, ctx, "resumed old socket closed", func() bool { return peer.active.Load() == 0 })
	if _, err := fmt.Fprintln(holder.input, "exit"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-holder.done:
		if holder.err != nil {
			t.Fatal(holder.err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	// Wait the actual persisted30s cooldown, not a fixture clock rewrite. A new
	// Client must use that DB deadline instead of resetting a local retry loop.
	var remaining float64
	if err := db.Pool.QueryRow(ctx, `SELECT greatest(0,extract(epoch FROM greatest(p.cooldown_until,p.expires_at,e.next_retry_at)-clock_timestamp()))::double precision FROM provider_admission_ports p JOIN provider_session_recovery_episodes e USING(network,provider,port_id) WHERE e.resolved_at IS NULL`).Scan(&remaining); err != nil || remaining < 0 || remaining > 31 {
		t.Fatal("invalid persisted cooldown", remaining, err)
	}
	timer := time.NewTimer(time.Duration(remaining*float64(time.Second)) + 30*time.Millisecond)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	restarted := admittedClient(db, server.URL, 2*time.Second)
	session, err := restarted.Connect(WithAdmissionClass(ctx, AdmissionIngestion))
	if err != nil {
		t.Fatal("client restart did not recover automatically", err)
	}
	defer session.Close()
	if err = physicalRoundTrip(ctx, session); err != nil {
		t.Fatal(err)
	}
	assertPhysicalContinuity(t, db, peer, before, 2)
	var episodes, manual int
	if err = db.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM provider_session_recovery_episodes WHERE predecessor_token=$1 AND predecessor_owner=$2 AND state='resolved' AND attempts=2),(SELECT count(*) FROM provider_session_recoveries)`, original.Token, original.Owner).Scan(&episodes, &manual); err != nil || episodes != 1 || manual != 0 {
		t.Fatal("recovery lost persistent failure/backoff", episodes, manual, err)
	}
	if peer.proofs.Load() != 1 {
		t.Fatal("recovered without one same-socket proof", peer.proofs.Load())
	}
	t.Log("SIGSTOP between lease validation and wire dispatch: upstream hard-cap rejected one replacement; SQL cooldown survived client restart; SIGCONT old call stayed fenced; automatic retry after actual30s resumed exact checkpoint/body")
}

func TestPhysicalQualificationAccountingDelayDoesNotAmplify429(t *testing.T) {
	db := providerSQLFixture(t)
	before := seedPhysicalCheckpoint(t, db)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	peer := &physicalQualificationPeer{}
	server := httptest.NewServer(peer)
	t.Cleanup(server.Close)
	client := admittedClient(db, server.URL, 2*time.Second)
	session, err := client.Connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = physicalRoundTrip(ctx, session); err != nil {
		session.Close()
		t.Fatal(err)
	}
	session.Close()
	waitPhysicalCondition(t, ctx, "orderly peer EOF", func() bool { return peer.active.Load() == 0 })
	// A local EOF cannot prove when an upstream provider retires its accounting
	// slot. Model that uncertainty explicitly; this does not measure a provider.
	peer.accountingOccupied.Store(true)
	next := admittedClient(db, server.URL, 2*time.Second)
	denied, err := next.Connect(ctx)
	if denied != nil {
		denied.Close()
		t.Fatal("accounting rejection opened socket")
	}
	var status HTTPError
	if !errors.As(err, &status) || status.Status != http.StatusTooManyRequests {
		t.Fatal("modeled accounting rejection lost429", err)
	}
	assertPhysicalBackpressure(t, db, server.URL, peer)
	if peer.rejected.Load() != 1 || peer.upgrades.Load() != 2 || peer.active.Load() != 0 {
		t.Fatal("accounting429 amplified or confused physical ownership", peer.rejected.Load(), peer.upgrades.Load(), peer.active.Load())
	}
	var remaining float64
	if err = db.Pool.QueryRow(ctx, `SELECT extract(epoch FROM cooldown_until-clock_timestamp())::double precision FROM provider_admission_ports WHERE provider='ogmios'`).Scan(&remaining); err != nil || remaining < 25 || remaining > 30 {
		t.Fatal("shared30s cooldown changed", remaining, err)
	}
	assertPhysicalContinuity(t, db, peer, before, 1)
	t.Log("local EOF and simulated occupied provider accounting are separate; one429 installed unchanged shared30s cooldown;3replicas made zero further upgrades; real provider accounting delay remains unknown")
}

// Unlike the hard-cap fixture above, this peer accepts both physical sockets.
// The assertion is logical fencing, not remote closure or provider capacity.
func TestPhysicalQualificationPermissivePeerFencesFrozenHolder(t *testing.T) {
	db := providerSQLFixture(t)
	before := seedPhysicalCheckpoint(t, db)
	tx, err := cardano.ParseTransaction(physicalFixtureCBOR)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Pool.Exec(context.Background(), `INSERT INTO indexer_jobs(queue,payload,idempotency_key) VALUES('qualification-only',jsonb_build_object('bodyHash',$1::text,'unsignedCBOR',$2::text),'frozen-holder-retained-intent')`, tx.Hash, physicalFixtureCBOR); err != nil {
		t.Fatal(err)
	}
	readIntent := func() string {
		var raw []byte
		if err := db.Pool.QueryRow(context.Background(), `SELECT row_to_json(j) FROM indexer_jobs j WHERE idempotency_key='frozen-holder-retained-intent'`).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	intent := readIntent()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	peer := &physicalQualificationPeer{allowOverlap: true, evaluationHeld: make(chan struct{}), releaseEvaluation: make(chan struct{}), evaluationSent: make(chan struct{})}
	server := httptest.NewServer(peer)
	t.Cleanup(server.Close)
	// Unblock the owned handler even if an assertion fails before its release.
	var release sync.Once
	t.Cleanup(func() { release.Do(func() { close(peer.releaseEvaluation) }) })
	holder := startPhysicalHolder(t, ctx, server.URL)
	original := readPhysicalLease(t, db)
	peer.holdEvaluation.Store(true)
	if _, err = fmt.Fprintln(holder.input, "response-call"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-peer.evaluationHeld:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err = holder.cmd.Process.Signal(syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	// First establish that the socket survives natural expiry: Signal returning
	// alone does not confirm the child has stopped. Only then buffer the genuine
	// response for the frozen receiver. No fixture SQL clock is rewritten.
	waitNaturalPhysicalExpiry(t, ctx, db)
	if peer.active.Load() != 1 {
		t.Fatal("frozen physical holder vanished")
	}
	release.Do(func() { close(peer.releaseEvaluation) })
	select {
	case <-peer.evaluationSent:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	candidate := admittedClient(db, server.URL, 8*time.Second)
	session, err := candidate.Connect(WithAdmissionClass(ctx, AdmissionIngestion))
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	current := readPhysicalLease(t, db)
	if current.Owner == original.Owner || current.Token <= original.Token || peer.active.Load() != 2 || peer.peak.Load() != 2 || peer.rejected.Load() != 0 {
		t.Fatal("expected overlapping sockets with a new logical owner", peer.active.Load(), peer.peak.Load(), peer.rejected.Load())
	}
	stale := store.ProviderSessionRequest{Port: original.Port, Owner: original.Owner, Token: original.Token, Class: 0, Wait: time.Second, Hold: 2 * time.Second, Grace: 2 * time.Second}
	decision, err := db.ProviderSession(ctx, "check", stale)
	if err != nil || decision.Allowed {
		t.Fatal("old token retained SQL authority", err)
	}
	if err = db.ProviderSessionOutcome(ctx, stale, "ready"); !errors.Is(err, store.ErrProviderSessionOutcomeStale) {
		t.Fatal("stale ready outcome committed")
	}
	if _, err = db.ProviderSession(ctx, "release", stale); err != nil {
		t.Fatal(err)
	}
	if got := readPhysicalLease(t, db); got != current {
		t.Fatal("stale release changed successor")
	}
	if err = holder.cmd.Process.Signal(syscall.SIGCONT); err != nil {
		t.Fatal(err)
	}
	holder.await(t, ctx, "NFT203_FENCED") // Buffered stale response is not returned as success.
	if _, err = fmt.Fprintln(holder.input, "check"); err != nil {
		t.Fatal(err)
	}
	holder.await(t, ctx, "NFT203_FENCED") // A new stale call cannot reach the peer.
	if _, err = fmt.Fprintln(holder.input, "exit"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-holder.done:
		if holder.err != nil {
			t.Fatal(holder.err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	waitPhysicalCondition(t, ctx, "old peer closed after resume", func() bool { return peer.active.Load() == 1 })
	if got := readPhysicalLease(t, db); got != current {
		t.Fatal("old holder cleanup changed successor")
	}
	if err = physicalRoundTrip(ctx, session); err != nil {
		t.Fatal(err)
	}
	if string(readPhysicalCheckpoint(t, db)) != string(before) || readIntent() != intent {
		t.Fatal("retained checkpoint or unsigned intent changed")
	}
	peer.mu.Lock()
	points, bodies := append([]physicalPoint(nil), peer.points...), append([]string(nil), peer.bodies...)
	peer.mu.Unlock()
	if len(points) != 2 || len(bodies) != 3 {
		t.Fatal("unexpected stale dispatch or lost successful call", len(points), len(bodies))
	}
	for _, point := range points {
		if point != physicalCheckpoint {
			t.Fatal("checkpoint changed")
		}
	}
	for _, body := range bodies {
		if body != physicalFixtureCBOR {
			t.Fatal("original CBOR changed")
		}
	}
	var resolved, ready, manual int
	if err = db.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM provider_session_recovery_episodes WHERE predecessor_token=$1 AND predecessor_owner=$2 AND state='resolved' AND attempts=1),(SELECT count(*) FROM provider_session_recovery_attempts WHERE outcomes=ARRAY['ready']::text[]),(SELECT count(*) FROM provider_session_recoveries)`, original.Token, original.Owner).Scan(&resolved, &ready, &manual); err != nil || resolved != 1 || ready != 1 || manual != 0 {
		t.Fatal("unexpected recovery state", resolved, ready, manual, err)
	}
	if peer.upgrades.Load() != 2 || peer.proofs.Load() != 1 || peer.rejected.Load() != 0 {
		t.Fatal("unexpected native simulation calls", peer.upgrades.Load(), peer.proofs.Load(), peer.rejected.Load())
	}
	session.Close()
	waitPhysicalCondition(t, ctx, "all owned peers closed", func() bool { return peer.active.Load() == 0 })
	t.Log("permissive loopback peer: two overlapping sockets; stale buffered response/call/ready/release fenced, one automatic successor, retained checkpoint/unsigned intent unchanged, child reaped and both peers closed; no native provider or ingestion commit proof")
}
