package indexer

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/blake2b"
)

func TestDatumBackoffSchedule(t *testing.T) {
	hash := strings.Repeat("a", 64)
	for misses, base := range []time.Duration{30 * time.Minute, 2 * time.Hour, 6 * time.Hour, 24 * time.Hour, 24 * time.Hour} {
		got := datumBackoff(hash, misses)
		if got < base-base/10 || got > base+base/10 || got != datumBackoff(hash, misses) {
			t.Fatalf("misses=%d backoff=%s", misses, got)
		}
	}
}

func testDatumHash(t *testing.T, datum any) string {
	t.Helper()
	text, ok := datum.(string)
	if !ok {
		t.Fatal("fixture datum is not CBOR text")
	}
	bytes, err := hex.DecodeString(text)
	if err != nil {
		t.Fatal(err)
	}
	sum := blake2b.Sum256(bytes)
	return hex.EncodeToString(sum[:])
}

func TestDatumProviderOutageUsesDistinctDurableCooldown(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	hash := strings.Repeat("a", 64)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	e.Provider.Config.KupoURL = server.URL
	e.Provider.HTTP = server.Client()
	_, err := e.historyDatum(ctx, hash)
	var deferred *deferredDatum
	if !errors.As(err, &deferred) || errors.Is(err, provider.ErrDatumUnavailable) || calls.Load() != 1 {
		t.Fatalf("provider outage misclassified or repeated: %v calls=%d", err, calls.Load())
	}
	var kind string
	var misses int
	var delay time.Duration
	if err := e.DB.Pool.QueryRow(ctx, `SELECT failure_kind,misses,next_remote_at-now() FROM datum_lookup_state WHERE hash=$1`, hash).Scan(&kind, &misses, &delay); err != nil || kind != "outage" || misses != 0 || delay < 4*time.Minute {
		t.Fatalf("outage cooldown lost: kind=%s misses=%d delay=%s err=%v", kind, misses, delay, err)
	}
	_, err = e.historyDatum(ctx, hash)
	if !errors.As(err, &deferred) || errors.Is(err, provider.ErrDatumUnavailable) || calls.Load() != 1 {
		t.Fatalf("outage cooldown retried remotely: %v calls=%d", err, calls.Load())
	}
}

func TestVerifiedRemoteDatumPersistsAndBypassesProvider(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	cbor := "80"
	bytes, _ := hex.DecodeString(cbor)
	sum := blake2b.Sum256(bytes)
	hash := hex.EncodeToString(sum[:])
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"datum":"80"}`))
	}))
	defer server.Close()
	e.Provider.Config.KupoURL = server.URL
	e.Provider.HTTP = server.Client()
	for range 2 {
		if got, err := e.historyDatum(ctx, hash); err != nil || got != cbor {
			t.Fatalf("verified datum: %q %v", got, err)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("remote datum was not persisted: %d calls", calls.Load())
	}
}

func TestConfirmedMissingDatumDeduplicatesRemoteLookup(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	hash := strings.Repeat("a", 64)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()
	e.Provider.Config.KupoURL = server.URL
	e.Provider.HTTP = server.Client()
	for range 2 {
		if _, err := e.historyDatum(ctx, hash); !errors.Is(err, provider.ErrDatumUnavailable) {
			t.Fatalf("confirmed absence was lost: %v", err)
		}
	}
	var misses int
	var kind string
	var delay time.Duration
	if err := e.DB.Pool.QueryRow(ctx, `SELECT misses,failure_kind,next_remote_at-now() FROM datum_lookup_state WHERE hash=$1`, hash).Scan(&misses, &kind, &delay); err != nil || misses != 1 || kind != "missing" || delay < 27*time.Minute || delay > 33*time.Minute || calls.Load() != 1 {
		t.Fatalf("confirmed absence did not deduplicate: misses=%d kind=%q delay=%s calls=%d err=%v", misses, kind, delay, calls.Load(), err)
	}
}

func TestMissingDatumCooldownAndFencedItemReschedule(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	hash := strings.Repeat("b", 64)
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO datum_lookup_state(hash,misses,next_remote_at) VALUES($1,2,now()+interval '6 hours')`, hash); err != nil {
		t.Fatal(err)
	}
	if _, err := e.historyDatum(ctx, hash); err == nil || !errors.Is(err, provider.ErrDatumUnavailable) {
		t.Fatalf("cooldown did not suppress remote lookup: %v", err)
	}
	w := Work{Kind: "scan-output", Match: &provider.Match{TxHash: strings.Repeat("c", 64), DatumHash: hash}}
	if _, err := queue.Enqueue(ctx, e.DB.Pool, "market-indexer-item", w, "market-datum:test", 0); err != nil {
		t.Fatal(err)
	}
	j, err := e.Queue.Claim(ctx, "market-indexer-item")
	if err != nil || j == nil {
		t.Fatalf("claim: %v %v", j, err)
	}
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE indexer_jobs SET attempts=max_attempts WHERE id=$1::uuid`, j.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.rescheduleMissingDatum(ctx, j, &missingDatum{hash: hash}); err != nil {
		t.Fatal(err)
	}
	var attempts int
	var delay time.Duration
	if err := e.DB.Pool.QueryRow(ctx, `SELECT attempts,run_at-now() FROM indexer_jobs WHERE id=$1::uuid AND finished_at IS NULL`, j.ID).Scan(&attempts, &delay); err != nil || attempts != 0 || delay < 29*time.Minute {
		t.Fatalf("item exhausted or lost: attempts=%d delay=%s err=%v", attempts, delay, err)
	}
	if err := e.rescheduleMissingDatum(ctx, j, &missingDatum{hash: hash}); !errors.Is(err, queue.ErrLostClaim) {
		t.Fatalf("stale claim rescheduled work: %v", err)
	}
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_datums(hash,cbor) VALUES($1,'80')`, hash); err != nil {
		t.Fatal(err)
	}
	if got, err := e.historyDatum(ctx, hash); err != nil || got != "80" {
		t.Fatalf("local datum did not bypass remote cooldown: %q %v", got, err)
	}
}

func TestUnrelatedWitnessStoresDatumAndWakesRepair(t *testing.T) {
	e := integrationEngine(t)
	e.Provider.Config.HistorySource = "ogmios"
	ctx := context.Background()
	address := historyAddress(t, "1")
	e.Venues = []Venue{{Venue: "jpg-v3", Address: address}}
	cbor := "80"
	bytes, _ := hex.DecodeString(cbor)
	sum := blake2b.Sum256(bytes)
	hash := hex.EncodeToString(sum[:])
	m := provider.Match{TxHash: strings.Repeat("c", 64), Address: address, DatumHash: hash}
	m.Value.Coins = "2000000"
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_outputs(outref,transaction_id,output_index,address,created_slot,units,body) VALUES($1,$2,0,$3,1,'{}',$4::jsonb)`, m.UTxO().Ref.String(), m.TxHash, address, store.JSON(m)); err != nil {
		t.Fatal(err)
	}
	w := Work{Kind: "scan-output", Address: address, Venue: "jpg-v3", Match: &m}
	if _, err := queue.Enqueue(ctx, e.DB.Pool, "market-indexer-item", w, "market-datum:"+m.UTxO().Ref.String(), 1800); err != nil {
		t.Fatal(err)
	}
	// A spend can need a datum from a produced output absent from its payload.
	// Its durable waiting hash must still be woken by an unrelated witness.
	if _, err := queue.Enqueue(ctx, e.DB.Pool, "market-indexer-item", Work{Kind: "spend-tx", TxHash: strings.Repeat("f", 64)}, "spend-wait", 0); err != nil {
		t.Fatal(err)
	}
	spendJob, err := e.Queue.Claim(ctx, "market-indexer-item")
	if err != nil || spendJob == nil {
		t.Fatalf("spend claim: %v %v", spendJob, err)
	}
	if err := e.rescheduleMissingDatum(ctx, spendJob, &missingDatum{hash: hash}); err != nil {
		t.Fatal(err)
	}
	tx := historyRawTx(strings.Repeat("d", 64), []any{}, []any{}, nil)
	tx["datums"] = store.Document{hash: cbor}
	if err := e.DB.WithTx(ctx, func(q pgx.Tx) error {
		return e.persistHistoryBlock(ctx, q, Block{Height: 2, Slot: 2, Hash: strings.Repeat("e", 64), Transactions: []store.Document{tx}})
	}); err != nil {
		t.Fatal(err)
	}
	var stored string
	var ready bool
	var retained int
	if err := e.DB.Pool.QueryRow(ctx, `SELECT cbor FROM chain_history_datums WHERE hash=$1`, hash).Scan(&stored); err != nil || stored != cbor {
		t.Fatalf("unrelated witness lost: %q %v", stored, err)
	}
	if err := e.DB.Pool.QueryRow(ctx, `SELECT run_at<=now() FROM indexer_jobs WHERE idempotency_key=$1`, "market-datum:"+m.UTxO().Ref.String()).Scan(&ready); err != nil || !ready {
		t.Fatalf("repair not woken: %v %v", ready, err)
	}
	if err := e.DB.Pool.QueryRow(ctx, `SELECT run_at<=now() AND waiting_datum_hash=$2 FROM indexer_jobs WHERE id=$1::uuid`, spendJob.ID, hash).Scan(&ready); err != nil || !ready {
		t.Fatalf("spend waiter not woken: %v %v", ready, err)
	}
	if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM chain_history_transactions`).Scan(&retained); err != nil || retained != 0 {
		t.Fatalf("unrelated transaction was retained: %d %v", retained, err)
	}
}

func TestPrunedDatumRepairRecoversFromRetainedOutput(t *testing.T) {
	e := integrationEngine(t)
	seedMarketAddress(t, e)
	ctx := context.Background()
	m := marketMatch(t, "41", 0, "")
	m.Spent = nil
	m.DatumHash = testDatumHash(t, m.Datum)
	m.Datum = nil
	outref := m.UTxO().Ref.String()
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_outputs(outref,transaction_id,output_index,address,created_slot,units,body) VALUES($1,$2,$3,$4,1,'{}',$5::jsonb)`, outref, m.TxHash, m.Index, m.Address, store.JSON(m)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO index_sync_failures(id,chain,pipeline,entity_type,entity_key,venue_address,reason,retryable,attempts,first_failed_at,last_failed_at,body) VALUES($1,'cardano','market','market_datum',$2,$3,'market_datum_unavailable',true,1,1,1,$4::jsonb)`, "market-datum:"+outref, outref, m.Address, store.JSON(store.Document{"datumHash": m.DatumHash})); err != nil {
		t.Fatal(err)
	}
	if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error { return e.recoverMissingDatumRepairs(ctx, tx) }); err != nil {
		t.Fatal(err)
	}
	var payload []byte
	var delayed bool
	if err := e.DB.Pool.QueryRow(ctx, `SELECT payload,run_at>now() FROM indexer_jobs WHERE idempotency_key=$1 AND finished_at IS NULL`, "market-datum:"+outref).Scan(&payload, &delayed); err != nil {
		t.Fatal(err)
	}
	var w Work
	if err := json.Unmarshal(payload, &w); err != nil {
		t.Fatal(err)
	}
	if !delayed || w.Kind != "scan-output" || w.Venue != "aggro" || w.Window != "" || w.Policy != "" || w.Match == nil || w.Match.DatumHash != m.DatumHash {
		t.Fatalf("pruned repair was not detached and delayed: %+v delayed=%v", w, delayed)
	}
}

func TestWorkerDefersDatumWithoutQueueFailure(t *testing.T) {
	for _, test := range []struct {
		name, kind string
		status     int
		minimum    time.Duration
	}{
		{name: "missing", kind: "missing", status: http.StatusNotFound, minimum: 29 * time.Minute},
		{name: "outage", kind: "outage", status: http.StatusServiceUnavailable, minimum: 4 * time.Minute},
	} {
		t.Run(test.name, func(t *testing.T) {
			e := integrationEngine(t)
			seedMarketAddress(t, e)
			ctx := context.Background()
			m := marketMatch(t, "41", 0, "")
			m.Spent = nil
			m.DatumHash = testDatumHash(t, m.Datum)
			m.Datum = nil
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.WriteHeader(test.status)
			}))
			defer server.Close()
			e.Provider.Config.KupoURL = server.URL
			e.Provider.HTTP = server.Client()
			key := "worker-datum:" + test.name
			work := Work{Kind: "scan-output", Venue: "aggro", Address: m.Address, Match: &m}
			if _, err := queue.Enqueue(ctx, e.DB.Pool, "market-indexer-item", work, key, 0); err != nil {
				t.Fatal(err)
			}
			workerCtx, stop := context.WithCancel(ctx)
			done := make(chan struct{})
			go func() { defer close(done); e.worker(workerCtx, "market-indexer-item") }()
			defer func() { stop(); <-done }()
			deadline := time.Now().Add(5 * time.Second)
			var attempts, queueFailures, syncFailures int
			var delay time.Duration
			var lastError, waitingHash, stateKind string
			var active, unlocked bool
			for {
				err := e.DB.Pool.QueryRow(ctx, `SELECT attempts,run_at-now(),COALESCE(last_error,''),COALESCE(waiting_datum_hash,''),finished_at IS NULL,locked_until IS NULL FROM indexer_jobs WHERE idempotency_key=$1`, key).Scan(&attempts, &delay, &lastError, &waitingHash, &active, &unlocked)
				if err != nil {
					t.Fatal(err)
				}
				if lastError != "" && unlocked {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("worker did not defer datum: attempts=%d error=%q", attempts, lastError)
				}
				time.Sleep(10 * time.Millisecond)
			}
			stop()
			<-done
			if err := e.DB.Pool.QueryRow(ctx, `SELECT failure_kind FROM datum_lookup_state WHERE hash=$1`, m.DatumHash).Scan(&stateKind); err != nil {
				t.Fatal(err)
			}
			if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM queue_failures),(SELECT count(*) FROM index_sync_failures)`).Scan(&queueFailures, &syncFailures); err != nil {
				t.Fatal(err)
			}
			if !active || attempts != 0 || delay < test.minimum || waitingHash != m.DatumHash || stateKind != test.kind || queueFailures != 0 || syncFailures != 0 || calls.Load() != 1 {
				t.Fatalf("worker did not preserve item: active=%v attempts=%d delay=%s waiting=%q state=%q queueFailures=%d syncFailures=%d calls=%d error=%q", active, attempts, delay, waitingHash, stateKind, queueFailures, syncFailures, calls.Load(), lastError)
			}
		})
	}
}

func TestWitnessAndFencedRescheduleBothCommitOrders(t *testing.T) {
	for _, witnessFirst := range []bool{true, false} {
		name := "reschedule-first"
		if witnessFirst {
			name = "witness-first"
		}
		t.Run(name, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			cbor := "80"
			hash := testDatumHash(t, cbor)
			work := Work{Kind: "spend-tx", TxHash: strings.Repeat("f", 64)}
			if _, err := queue.Enqueue(ctx, e.DB.Pool, "market-indexer-item", work, "witness-race", 0); err != nil {
				t.Fatal(err)
			}
			job, err := e.Queue.Claim(ctx, "market-indexer-item")
			if err != nil || job == nil {
				t.Fatalf("claim: %v %v", job, err)
			}
			if _, err := e.DB.Pool.Exec(ctx, `UPDATE indexer_jobs SET run_at=now()+interval '30 minutes',waiting_datum_hash=$2 WHERE id=$1::uuid`, job.ID, hash); err != nil {
				t.Fatal(err)
			}
			blocker, err := e.DB.Pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer blocker.Rollback(ctx)
			if _, err := blocker.Exec(ctx, `SELECT id FROM indexer_jobs WHERE id=$1::uuid FOR UPDATE`, job.ID); err != nil {
				t.Fatal(err)
			}
			witness, err := e.DB.Pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer witness.Rollback(ctx)
			if _, err := witness.Exec(ctx, `INSERT INTO chain_history_datums(hash,cbor) VALUES($1,$2)`, hash, cbor); err != nil {
				t.Fatal(err)
			}
			rescheduled := make(chan error, 1)
			woken := make(chan error, 1)
			startReschedule := func() {
				go func() { rescheduled <- e.rescheduleMissingDatum(ctx, job, &missingDatum{hash: hash}) }()
				waitForDatumJobLock(t, e, "SELECT claim_token=$2", job.ID)
			}
			startWitness := func() {
				go func() { woken <- wakeMarketDatumJobs(ctx, witness, hash) }()
				waitForDatumJobLock(t, e, "UPDATE indexer_jobs SET run_at=now()", job.ID)
			}
			if witnessFirst {
				startWitness()
				startReschedule()
			} else {
				startReschedule()
				startWitness()
			}
			if err := blocker.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			if witnessFirst {
				if err := <-woken; err != nil {
					t.Fatal(err)
				}
				if err := witness.Commit(ctx); err != nil {
					t.Fatal(err)
				}
				if err := <-rescheduled; err != nil {
					t.Fatal(err)
				}
			} else {
				if err := <-rescheduled; err != nil {
					t.Fatal(err)
				}
				if err := <-woken; err != nil {
					t.Fatal(err)
				}
				if err := witness.Commit(ctx); err != nil {
					t.Fatal(err)
				}
			}
			var ready bool
			var attempts int
			if err := e.DB.Pool.QueryRow(ctx, `SELECT run_at<=now(),attempts FROM indexer_jobs WHERE id=$1::uuid AND finished_at IS NULL`, job.ID).Scan(&ready, &attempts); err != nil || !ready || attempts != 0 {
				t.Fatalf("witness wake lost: ready=%v attempts=%d err=%v", ready, attempts, err)
			}
		})
	}
}

func waitForDatumJobLock(t *testing.T, e *Engine, query string, jobID string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var waiting bool
		if err := e.DB.Pool.QueryRow(context.Background(), `SELECT EXISTS(SELECT FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock' AND query LIKE $1)`, "%"+query+"%").Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("job %s did not wait for %s lock", jobID, query)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestDatumProbeDeadlineFitsInsideLease(t *testing.T) {
	e := integrationEngine(t)
	e.Provider.Config.KupoURL = "https://kupo.fixture.invalid"
	e.Provider.HTTP = &http.Client{Transport: mockUpstreams(func(r *http.Request) (*http.Response, error) {
		deadline, ok := r.Context().Deadline()
		if !ok || time.Until(deadline) > 2*time.Minute || time.Until(deadline) < time.Minute {
			t.Fatal("remote probe can outlive its hash lease")
		}
		return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody}, nil
	})}
	if _, err := e.historyDatum(context.Background(), strings.Repeat("b", 64)); !errors.Is(err, provider.ErrDatumUnavailable) {
		t.Fatal(err)
	}
}

func TestDatumRepairUsesNewestRetainedJobAndHistoryIndex(t *testing.T) {
	e := integrationEngine(t)
	seedMarketAddress(t, e)
	ctx := context.Background()
	m := marketMatch(t, "42", 0, "")
	m.Spent = nil
	datum := m.Datum.(string)
	m.DatumHash = testDatumHash(t, datum)
	m.Datum = nil
	key := "market-datum:" + m.UTxO().Ref.String()
	// No history output: recovery must use the newest finished job payload.
	old := Work{Kind: "scan-output", Venue: "old", Address: m.Address, Match: &m}
	latest := Work{Kind: "scan-output", Venue: "aggro", Address: m.Address, Match: &m, Window: "old-window", Item: "old-item", Policy: "old-policy", GapID: "old-gap", Epoch: 9}
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO indexer_jobs(queue,payload,idempotency_key,created_at,finished_at) VALUES('market-indexer-item',$2::jsonb,$1,now()-interval '2 hours',now()-interval '1 hour'),('market-indexer-item',$3::jsonb,$1,now()-interval '1 hour',now())`, key, store.JSON(old), store.JSON(latest)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO index_sync_failures(id,chain,pipeline,entity_type,entity_key,venue_address,reason,retryable,attempts,first_failed_at,last_failed_at,body) VALUES($1,'cardano','market','market_datum',$2,$3,'market_datum_unavailable',true,1,1,1,$4::jsonb)`, key, m.UTxO().Ref.String(), m.Address, store.JSON(store.Document{"datumHash": m.DatumHash})); err != nil {
		t.Fatal(err)
	}
	if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error {
		// Force PostgreSQL to consider usable indexes without depending on fixture size.
		if _, err := tx.Exec(ctx, `SET LOCAL enable_seqscan=off`); err != nil {
			return err
		}
		var plan []byte
		if err := tx.QueryRow(ctx, "EXPLAIN (FORMAT JSON) "+missingDatumRepairsQuery, time.Now().UnixMilli(), []string{m.Address}).Scan(&plan); err != nil {
			return err
		}
		if !strings.Contains(string(plan), `"Index Name": "indexer_jobs_datum_repair_history"`) {
			t.Fatalf("latest payload lookup cannot use history index: %s", plan)
		}
		return e.recoverMissingDatumRepairs(ctx, tx)
	}); err != nil {
		t.Fatal(err)
	}
	// Re-entry must leave the active replacement alone, even if a datum is revealed.
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_datums(hash,cbor) VALUES($1,$2)`, m.DatumHash, datum); err != nil {
		t.Fatal(err)
	}
	if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error { return e.recoverMissingDatumRepairs(ctx, tx) }); err != nil {
		t.Fatal(err)
	}
	var payload []byte
	var delayed, unresolved bool
	var count int
	if err := e.DB.Pool.QueryRow(ctx, `SELECT payload,run_at>now() FROM indexer_jobs WHERE idempotency_key=$1 AND finished_at IS NULL`, key).Scan(&payload, &delayed); err != nil {
		t.Fatal(err)
	}
	var got Work
	if err := json.Unmarshal(payload, &got); err != nil {
		t.Fatal(err)
	}
	if !delayed || got.Venue != "aggro" || got.Kind != "scan-output" || got.Match == nil || got.Match.UTxO().Ref.String() != m.UTxO().Ref.String() || got.Window != "" || got.Item != "" || got.Policy != "" || got.GapID != "" || got.Epoch != 0 {
		t.Fatalf("newest payload not detached and delayed: %+v delayed=%v", got, delayed)
	}
	if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM indexer_jobs WHERE idempotency_key=$1 AND finished_at IS NULL`, key).Scan(&count); err != nil || count != 1 {
		t.Fatalf("duplicate recovery: %d %v", count, err)
	}
	if err := e.DB.Pool.QueryRow(ctx, `SELECT resolved_at IS NULL FROM index_sync_failures WHERE id=$1`, key).Scan(&unresolved); err != nil || !unresolved {
		t.Fatalf("adoption resolved failure prematurely: %v %v", unresolved, err)
	}
}
