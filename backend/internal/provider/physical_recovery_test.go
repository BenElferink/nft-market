//go:build darwin || linux

package provider

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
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
	active, peak, upgrades, rejected atomic.Int32
	accountingOccupied               atomic.Bool // Deliberately independent from physical EOF.
	mu                               sync.Mutex
	points                           []physicalPoint
	bodies                           []string
}

func (p *physicalQualificationPeer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.upgrades.Add(1)
	if p.accountingOccupied.Load() {
		p.rejected.Add(1)
		w.WriteHeader(http.StatusTooManyRequests)
		fmt.Fprint(w, `{"message":"Connection limit exceeded"}`)
		return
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
		if socket.Write(r.Context(), websocket.MessageText, store.JSON(store.Document{"id": request.ID, "result": result})) != nil {
			return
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
	db, err := store.Open(context.Background(), config.Config{DatabaseURL: raw})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	client := admittedClient(db, endpoint, 2*time.Second)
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
	if err := db.Pool.QueryRow(context.Background(), `SELECT row_to_json(c) FROM public.chain_history_cursor c WHERE chain='cardano'`).Scan(&raw); err != nil {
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

func TestPhysicalQualificationOSCrashNeedsObservedRecovery(t *testing.T) {
	db := providerSQLFixture(t)
	before := seedPhysicalCheckpoint(t, db)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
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
	waitPhysicalCondition(t, ctx, "OS crash peer EOF", func() bool { return peer.active.Load() == 0 })
	receipt := sha256.Sum256(store.JSON(store.Document{"pid": holder.cmd.Process.Pid, "owner": original.Owner, "token": original.Token, "peerClosed": true, "processExited": true, "observedAt": time.Now().UTC()}))
	// Physical EOF before expiry still cannot bypass the SQL fence.
	if recovered, err := db.ConfirmProviderSessionTerminated(ctx, original.Port, original.Owner, original.Token, hex.EncodeToString(receipt[:])); err != nil || recovered {
		t.Fatal("unexpired owner recovered", recovered, err)
	}
	waitNaturalPhysicalExpiry(t, ctx, db)
	if current := readPhysicalLease(t, db); current.Owner != original.Owner || current.Token != original.Token {
		t.Fatal("crash expiry replaced durable ownership")
	}
	assertPhysicalBackpressure(t, db, server.URL, peer)
	if recovered, err := db.ConfirmProviderSessionTerminated(ctx, original.Port, original.Owner, original.Token+1, hex.EncodeToString(receipt[:])); err != nil || recovered {
		t.Fatal("wrong recovery token accepted", recovered, err)
	}
	recovered, err := db.ConfirmProviderSessionTerminated(ctx, original.Port, original.Owner, original.Token, hex.EncodeToString(receipt[:]))
	if err != nil || !recovered {
		t.Fatal("observed local crash recovery failed", recovered, err)
	}
	client := admittedClient(db, server.URL, 2*time.Second)
	session, err := client.Connect(WithAdmissionClass(ctx, AdmissionIngestion))
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	current := readPhysicalLease(t, db)
	if current.Token <= original.Token || current.Owner == original.Owner {
		t.Fatal("recovery did not fence a new owner")
	}
	if recovered, err = db.ConfirmProviderSessionTerminated(ctx, original.Port, original.Owner, original.Token, hex.EncodeToString(receipt[:])); err != nil || recovered {
		t.Fatal("stale receipt recovered new owner", recovered, err)
	}
	if err = physicalRoundTrip(ctx, session); err != nil {
		t.Fatal(err)
	}
	assertPhysicalContinuity(t, db, peer, before, 2)
	var receipts int
	if err = db.Pool.QueryRow(ctx, `SELECT count(*) FROM provider_session_recoveries WHERE owner=$1 AND token=$2 AND confirmation_sha256=$3`, original.Owner, original.Token, hex.EncodeToString(receipt[:])).Scan(&receipts); err != nil || receipts != 1 {
		t.Fatal("exact recovery receipt not recorded", receipts, err)
	}
	t.Log("SIGKILL: OS peer EOF observed; natural SQL expiry retained owner; exact observed recovery resumed identical checkpoint and CBOR/hash; peak physical peers1")
}

func TestPhysicalQualificationFrozenHolderRetainsPeerAfterExpiry(t *testing.T) {
	db := providerSQLFixture(t)
	before := seedPhysicalCheckpoint(t, db)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	peer := &physicalQualificationPeer{}
	server := httptest.NewServer(peer)
	t.Cleanup(server.Close)
	holder := startPhysicalHolder(t, ctx, server.URL)
	original := readPhysicalLease(t, db)
	if err := holder.cmd.Process.Signal(syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	waitNaturalPhysicalExpiry(t, ctx, db)
	if peer.active.Load() != 1 {
		t.Fatal("frozen holder's physical peer closed with SQL expiry", peer.active.Load())
	}
	assertPhysicalBackpressure(t, db, server.URL, peer)
	if current := readPhysicalLease(t, db); current.Owner != original.Owner || current.Token != original.Token {
		t.Fatal("frozen expiry replaced SQL ownership")
	}
	var recoveries int
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM provider_session_recoveries`).Scan(&recoveries); err != nil || recoveries != 0 {
		t.Fatal("frozen owner fabricated physical recovery", recoveries, err)
	}
	if err := holder.cmd.Process.Signal(syscall.SIGCONT); err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprintln(holder.input, "check"); err != nil {
		t.Fatal(err)
	}
	holder.await(t, ctx, "NFT203_FENCED")
	waitPhysicalCondition(t, ctx, "resumed watchdog physical close", func() bool { return peer.active.Load() == 0 })
	select {
	case <-holder.done:
		t.Fatal("holder exited instead of remaining alive after fencing", holder.err)
	default:
	}
	if _, err := fmt.Fprintln(holder.input, "exit"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-holder.done:
		if holder.err != nil {
			t.Fatal("resumed helper exit", holder.err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	client := admittedClient(db, server.URL, 2*time.Second)
	session, err := client.Connect(WithAdmissionClass(ctx, AdmissionIngestion))
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	if err = physicalRoundTrip(ctx, session); err != nil {
		t.Fatal(err)
	}
	assertPhysicalContinuity(t, db, peer, before, 2)
	t.Log("SIGSTOP: physical peer stayed open beyond natural SQL usable+grace expiry; replicas stayed fenced; SIGCONT old call was rejected before wire and watchdog closed/released; identical point/body resumed")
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
