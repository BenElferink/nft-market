package indexer

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/coder/websocket"
)

const workerFixtureSlot int64 = 100000000

// This subprocess uses exactly the engines/pool/admission/supervisor used by
// the command. It never loads production configuration or calls a live provider.
func TestContinuousWorkerProcessFixture(t *testing.T) {
	if os.Getenv("NFT188_WORKER_CHILD") != "1" {
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	c := config.Config{DatabaseURL: os.Getenv("TEST_DATABASE_URL"), DatabaseMaxConnections: 4, HistorySource: "ogmios", Public: config.Public{Network: "mainnet", NetworkMagic: 764824073}, OgmiosURL: os.Getenv("NFT188_PROVIDER_URL"), KupoURL: os.Getenv("NFT188_PROVIDER_URL"), RequestTimeout: 20 * time.Second}
	db, err := store.Open(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	newEngine := func(workload string) *Engine {
		p := provider.New(c)
		p.Workload = workload
		p.ConfigureAdmission(db)
		return &Engine{DB: db, Provider: p, Queue: queue.Queue{DB: db}}
	}
	chain, market := newEngine("fixture-chain"), newEngine("fixture-market")
	if os.Getenv("NFT216_CLOUD_RUN_DRAIN") == "1" {
		err = RunContinuousWithDrain(ctx, chain, market, 7*time.Second)
	} else {
		err = RunContinuous(ctx, chain, market)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func workerFixtureProvider(t *testing.T) (*httptest.Server, *atomic.Int32, *atomic.Int32) {
	t.Helper()
	var active, peak atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/checkpoints" {
			json.NewEncoder(w).Encode([]provider.Point{{Slot: workerFixtureSlot, Hash: strings.Repeat("c", 64)}})
			return
		}
		if strings.HasPrefix(r.URL.Path, "/matches/") {
			json.NewEncoder(w).Encode([]any{})
			return
		}
		if !websocketUpgrade(r) {
			var request store.Document
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				http.Error(w, "fixture request", 400)
				return
			}
			answer := workerFixtureRPC(request)
			json.NewEncoder(w).Encode(store.Document{"jsonrpc": "2.0", "id": request["id"], "result": answer})
			return
		}
		socket, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer socket.CloseNow()
		current := active.Add(1)
		defer active.Add(-1)
		for previous := peak.Load(); current > previous && !peak.CompareAndSwap(previous, current); previous = peak.Load() {
		}
		point := workerFixtureSlot
		for {
			_, raw, err := socket.Read(r.Context())
			if err != nil {
				return
			}
			var request store.Document
			if err = json.Unmarshal(raw, &request); err != nil {
				return
			}
			var answer store.Document
			switch request["method"] {
			case "findIntersection":
				params := mapOf(request["params"])
				points, _ := params["points"].([]any)
				if len(points) != 1 {
					t.Error("fixture expected one exact intersection")
					return
				}
				p := mapOf(points[0])
				point = store.Number(p, "slot")
				answer = store.Document{"intersection": p, "tip": store.Document{"slot": workerFixtureSlot + 5000, "id": strings.Repeat("f", 64)}}
			case "nextBlock":
				height, slot, hash, ancestor := int64(3), workerFixtureSlot+5000, strings.Repeat("d", 64), strings.Repeat("b", 64)
				if point == workerFixtureSlot {
					height, slot, hash, ancestor = 2, workerFixtureSlot+1, strings.Repeat("b", 64), strings.Repeat("c", 64)
				}
				point = slot
				transactions := []any{}
				if height == 2 {
					transactions = append(transactions, historyRawTx(strings.Repeat("e", 64), []any{}, []any{}, store.Document{strings.Repeat("a", 56): store.Document{"01": "1"}}))
				}
				answer = store.Document{"direction": "forward", "block": store.Document{"height": height, "slot": slot, "id": hash, "ancestor": ancestor, "transactions": transactions}, "tip": store.Document{"slot": workerFixtureSlot + 5000, "id": strings.Repeat("f", 64)}}
			default:
				answer = workerFixtureRPC(request)
			}
			response, _ := json.Marshal(store.Document{"jsonrpc": "2.0", "id": request["id"], "result": answer})
			if socket.Write(r.Context(), websocket.MessageText, response) != nil {
				return
			}
		}
	}))
	t.Cleanup(server.Close)
	return server, &peak, &active
}

func websocketUpgrade(r *http.Request) bool {
	return strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
}
func workerFixtureRPC(request store.Document) store.Document {
	if request["method"] == "queryNetwork/genesisConfiguration" {
		return store.Document{"networkMagic": 764824073}
	}
	return store.Document{"slot": workerFixtureSlot + 5000, "id": strings.Repeat("f", 64)}
}

type fixtureWorkerProcess struct {
	command *exec.Cmd
	output  bytes.Buffer
}

func startFixtureWorker(t *testing.T, ctx context.Context, url string) *fixtureWorkerProcess {
	t.Helper()
	p := &fixtureWorkerProcess{command: exec.CommandContext(ctx, os.Args[0], "-test.run=^TestContinuousWorkerProcessFixture$")}
	p.command.Env = append(os.Environ(), "NFT188_WORKER_CHILD=1", "NFT188_PROVIDER_URL="+url, "GOMAXPROCS=1", "GOMEMLIMIT=1536MiB")
	p.command.Stdout = &p.output
	p.command.Stderr = &p.output
	if err := p.command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if p.command.ProcessState == nil {
			p.command.Process.Kill()
			p.command.Wait()
		}
	})
	return p
}

func (p *fixtureWorkerProcess) stop(t *testing.T) {
	t.Helper()
	if err := p.command.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := p.command.Wait(); err != nil {
		t.Fatalf("worker exit %v\n%s", err, p.output.String())
	}
	if usage, ok := p.command.ProcessState.SysUsage().(*syscall.Rusage); ok {
		t.Logf("local fixture process user=%s system=%s peakRSSplatformUnits=%d", p.command.ProcessState.UserTime(), p.command.ProcessState.SystemTime(), usage.Maxrss)
	}
}

func waitWorkerFixture(t *testing.T, ctx context.Context, db *store.DB, query string, args ...any) {
	t.Helper()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		var done bool
		if err := db.Pool.QueryRow(ctx, query, args...).Scan(&done); err != nil {
			t.Fatal(err)
		}
		if done {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("worker fixture condition did not finish: %s: %v", query, ctx.Err())
		case <-ticker.C:
		}
	}
}

func TestContinuousWorkerTwoProcessesProgressWithoutHTTPAndHandoff(t *testing.T) {
	testContinuousWorkerTwoProcessesProgressWithoutHTTPAndHandoff(t)
}
func TestCloudRunContinuousWorkerTwoProcessesProgressAndSIGTERM(t *testing.T) {
	t.Setenv("NFT216_CLOUD_RUN_DRAIN", "1")
	testContinuousWorkerTwoProcessesProgressWithoutHTTPAndHandoff(t)
}
func testContinuousWorkerTwoProcessesProgressWithoutHTTPAndHandoff(t *testing.T) {
	e := integrationEngine(t)
	e.Provider.Config.HistorySource = "ogmios"
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_cursor(chain,height,slot,block_hash,watch_hash,covered_slot,updated_at) VALUES('cardano',1,$1,$2,$3,$1,0)`, workerFixtureSlot, strings.Repeat("c", 64), e.historyWatchHash()); err != nil {
		t.Fatal(err)
	}
	server, peak, _ := workerFixtureProvider(t)
	first := startFixtureWorker(t, ctx, server.URL)
	waitWorkerFixture(t, ctx, e.DB, `SELECT EXISTS(SELECT FROM chain_history_cursor WHERE height=2) AND EXISTS(SELECT FROM indexer_jobs WHERE queue='market-indexer' AND finished_at IS NOT NULL)`)
	var firstOwner string
	if err := e.DB.Pool.QueryRow(ctx, `SELECT owner FROM worker_leases WHERE name='chain-source:mainnet'`).Scan(&firstOwner); err != nil {
		t.Fatal(err)
	}
	second := startFixtureWorker(t, ctx, server.URL)
	waitWorkerFixture(t, ctx, e.DB, `SELECT count(*)=2 FROM worker_processes`)
	var owner string
	if err := e.DB.Pool.QueryRow(ctx, `SELECT owner FROM worker_leases WHERE name='chain-source:mainnet'`).Scan(&owner); err != nil || owner != firstOwner {
		t.Fatalf("overlap replaced live source %s %s %v", firstOwner, owner, err)
	}
	first.stop(t)
	waitWorkerFixture(t, ctx, e.DB, `SELECT owner<>$1 AND lease_until>clock_timestamp() FROM worker_leases WHERE name='chain-source:mainnet'`, firstOwner)
	waitWorkerFixture(t, ctx, e.DB, `SELECT EXISTS(SELECT FROM worker_processes WHERE process_id<>$1 AND metrics->>'ready'='true')`, firstOwner)
	second.stop(t)
	if peak.Load() > 1 {
		t.Fatalf("Free Ogmios connection cap exceeded: %d", peak.Load())
	}
	var height int64
	var quantity string
	if err := e.DB.Pool.QueryRow(ctx, `SELECT height,(SELECT quantity::text FROM chain_history_assets WHERE unit=$1) FROM chain_history_cursor WHERE chain='cardano'`, strings.Repeat("a", 56)+"01").Scan(&height, &quantity); err != nil {
		t.Fatal(err)
	}
	if height != 2 || quantity != "1" {
		t.Fatalf("handoff changed committed evidence height=%d quantity=%s", height, quantity)
	}
	var ready int
	if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM worker_processes WHERE metrics->>'ready'='true'`).Scan(&ready); err != nil || ready != 0 {
		t.Fatalf("stopped worker remained ready %d %v", ready, err)
	}
	t.Logf("two process fixture progressed chain+market with zero application HTTP; peak provider sessions=%d; checkpoint height=%d", peak.Load(), height)
}

// Opt in only when the caller owns this exact disposable PostgreSQL process.
// The restart removes advisory locks, so run this test alone, not alongside
// other fixture packages. It never touches a cloud or developer database.
func TestContinuousWorkerDatabaseRestartPreservesCheckpoint(t *testing.T) {
	ctl, data := os.Getenv("NFT188_TEST_PG_CTL"), os.Getenv("NFT188_TEST_PG_DATA")
	if ctl == "" || data == "" {
		t.Skip("disposable PostgreSQL process control absent; database restart not run")
	}
	if filepath.Clean(data) != "/private/tmp/nft188-pg16/data" || !filepath.IsAbs(ctl) || !strings.Contains(os.Getenv("TEST_DATABASE_URL"), "@127.0.0.1:55688/aggro_go_ci") {
		t.Fatal("database restart requires the exact disposable NFT-188 PostgreSQL fixture")
	}
	e := integrationEngine(t)
	e.Provider.Config.HistorySource = "ogmios"
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_cursor(chain,height,slot,block_hash,watch_hash,covered_slot,updated_at) VALUES('cardano',1,$1,$2,$3,$1,0)`, workerFixtureSlot, strings.Repeat("c", 64), e.historyWatchHash()); err != nil {
		t.Fatal(err)
	}
	server, peak, active := workerFixtureProvider(t)
	first := startFixtureWorker(t, ctx, server.URL)
	waitWorkerFixture(t, ctx, e.DB, `SELECT EXISTS(SELECT FROM chain_history_cursor WHERE height=2) AND EXISTS(SELECT FROM indexer_jobs WHERE queue='market-indexer' AND finished_at IS NOT NULL)`)
	control := func(args ...string) {
		t.Helper()
		if output, err := exec.CommandContext(ctx, ctl, append([]string{"-D", data}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("disposable postgres control: %v %s", err, output)
		}
	}
	control("-m", "fast", "stop")
	// A database failure must stop the process, not leave one pipeline alive.
	if err := first.command.Wait(); err == nil {
		t.Fatalf("database outage was hidden: %s", first.output.String())
	}
	control("-l", "/private/tmp/nft188-pg16/postgres.log", "-o", "-h 127.0.0.1 -p 55688 -k /private/tmp/nft188-pg16", "start")
	for active.Load() != 0 {
		if !pause(ctx, 25*time.Millisecond) {
			t.Fatal("old physical provider connection remained open")
		}
	}
	// This is the schema-owner connection. Runtime workers cannot clear an
	// unreleased session. Observe process/socket termination, then record that
	// local receipt through the same owner-only recovery routine.
	rows, err := e.DB.Pool.Query(ctx, `SELECT network,provider,port_id,lease_owner,lease_token FROM provider_admission_ports WHERE lease_owner<>''`)
	if err != nil {
		t.Fatal(err)
	}
	type recovery struct {
		port  store.AdmissionPort
		owner string
		token int64
	}
	var pending []recovery
	for rows.Next() {
		var r recovery
		if err = rows.Scan(&r.port.Network, &r.port.Provider, &r.port.ID, &r.owner, &r.token); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		pending = append(pending, r)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range pending {
		waitWorkerFixture(t, ctx, e.DB, `SELECT expires_at<=clock_timestamp() FROM provider_admission_ports WHERE network=$1 AND provider=$2 AND port_id=$3`, r.port.Network, r.port.Provider, r.port.ID)
		receipt := sha256.Sum256([]byte("NFT-188 disposable fixture: process exit observed; server active physical sockets=0; owner=" + r.owner))
		ok, err := e.DB.ConfirmProviderSessionTerminated(ctx, r.port, r.owner, r.token, hex.EncodeToString(receipt[:]))
		if err != nil || !ok {
			t.Fatalf("confirmed local termination recovery=%v error=%v", ok, err)
		}
	}
	// Model the persisted source deadline passing; the provider termination gate
	// above is independent and cannot be bypassed by this source replacement.
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE worker_leases SET lease_until=clock_timestamp()-interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	if _, err := queue.Enqueue(ctx, e.DB.Pool, "market-indexer", Work{Kind: "market-start"}, "restart-progress", 0); err != nil {
		t.Fatal(err)
	}
	second := startFixtureWorker(t, ctx, server.URL)
	waitWorkerFixture(t, ctx, e.DB, `SELECT EXISTS(SELECT FROM indexer_jobs WHERE idempotency_key='restart-progress' AND finished_at IS NOT NULL)`)
	second.stop(t)
	var height int64
	var quantity string
	if err := e.DB.Pool.QueryRow(ctx, `SELECT height,(SELECT quantity::text FROM chain_history_assets WHERE unit=$1) FROM chain_history_cursor WHERE chain='cardano'`, strings.Repeat("a", 56)+"01").Scan(&height, &quantity); err != nil || height != 2 || quantity != "1" {
		t.Fatalf("database restart lost/duplicated committed evidence height=%d quantity=%s error=%v", height, quantity, err)
	}
	if peak.Load() > 1 {
		t.Fatalf("provider cap exceeded during restart: %d", peak.Load())
	}
	t.Logf("database restart retained checkpoint and exact mint quantity; confirmed %d unreleased physical session recovery receipts", len(pending))
}
