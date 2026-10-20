package indexer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

func acceptedFixture(t *testing.T, e *Engine, txHash, cbor string) (provider.Match, []byte) {
	t.Helper()
	m := provider.Match{TxHash: txHash, Address: historyAddress(t, "1"), DatumHash: testDatumHash(t, cbor), DatumType: "hash"}
	m.Value.Coins = "2000000"
	ctx := context.Background()
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_outputs(outref,transaction_id,output_index,address,created_slot,units,body) VALUES($1,$2,0,$3,1,'{}',$4::jsonb)`, m.UTxO().Ref.String(), m.TxHash, m.Address, store.JSON(m)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO index_sync_failures(id,chain,pipeline,entity_type,entity_key,venue_address,reason,retryable,attempts,first_failed_at,last_failed_at,body) VALUES($1,'cardano','market','market_datum',$2,$3,'market_datum_unavailable',true,1,1,1,$4::jsonb)`, "market-datum:"+m.UTxO().Ref.String(), m.UTxO().Ref.String(), m.Address, store.JSON(store.Document{"datumHash": m.DatumHash, "outref": m.UTxO().Ref.String()})); err != nil {
		t.Fatal(err)
	}
	manifest := AcceptedDatumManifest{Network: "mainnet", Cohort: "test-recorded", Evidence: "https://linear.app/yulegent/issue/NFT-157", EvidenceSHA256: strings.Repeat("a", 64), Entries: []AcceptedDatumEntry{{Outref: m.UTxO().Ref.String(), Hash: m.DatumHash, Address: m.Address}}}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	return m, raw
}

func acceptFixture(t *testing.T, e *Engine, raw []byte) {
	t.Helper()
	if _, err := e.AcceptUnavailableDatums(context.Background(), raw, true); err != nil {
		t.Fatal(err)
	}
}

func TestAcceptedManifestExactRecordedCohort(t *testing.T) {
	raw, err := os.ReadFile("../../registry/accepted-unavailable-mainnet-20261020.json")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	if hex.EncodeToString(sum[:]) != "3110b229cfdb41a736c6cff6dbb20ea0517ca2d01ae9568f74462377ce64a34c" {
		t.Fatal("recorded cohort changed without review")
	}
	m, err := ParseAcceptedDatumManifest(raw)
	if err != nil {
		t.Fatal(err)
	}
	hashes := map[string]bool{}
	for _, x := range m.Entries {
		hashes[x.Hash] = true
	}
	if len(m.Entries) != 3266 || len(hashes) != 3240 {
		t.Fatalf("wrong recorded cohort: %d/%d", len(m.Entries), len(hashes))
	}
	for _, bad := range []string{`{}`, string(raw) + `{}`, strings.Replace(string(raw), `"mainnet"`, `"preview"`, 1)} {
		if _, err := ParseAcceptedDatumManifest([]byte(bad)); err == nil {
			t.Fatal("invalid manifest accepted")
		}
	}
}

func TestAcceptedDryRunIdentityAndCacheFailClosed(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	m, raw := acceptedFixture(t, e, strings.Repeat("a", 64), "1801")
	r, err := e.AcceptUnavailableDatums(ctx, raw, false)
	if err != nil || r["awaitingBytes"] != 1 {
		t.Fatalf("dry run: %v %v", r, err)
	}
	var n int
	if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM accepted_unavailable_datums`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("dry run persisted: %d %v", n, err)
	}
	bad := strings.Replace(string(raw), m.DatumHash, strings.Repeat("b", 64), 1)
	if _, err = e.AcceptUnavailableDatums(ctx, []byte(bad), true); err == nil {
		t.Fatal("wrong hash accepted")
	}
	manifest, err := ParseAcceptedDatumManifest(raw)
	if err != nil {
		t.Fatal(err)
	}
	manifest.Entries = append(manifest.Entries, AcceptedDatumEntry{Outref: strings.Repeat("c", 64) + "#0", Hash: m.DatumHash, Address: m.Address})
	partial, _ := json.Marshal(manifest)
	if _, err = e.AcceptUnavailableDatums(ctx, partial, true); err == nil {
		t.Fatal("partial manifest accepted")
	}
	if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM accepted_unavailable_datums`).Scan(&n); err != nil || n != 0 {
		t.Fatal("failed manifest partially committed")
	}
	if _, err = e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_datums(hash,cbor) VALUES($1,'02')`, m.DatumHash); err != nil {
		t.Fatal(err)
	}
	if _, err = e.AcceptUnavailableDatums(ctx, raw, true); err == nil {
		t.Fatal("conflicting retained bytes accepted")
	}
	if _, err = e.DB.Pool.Exec(ctx, `DELETE FROM chain_history_datums WHERE hash=$1`, m.DatumHash); err != nil {
		t.Fatal(err)
	}
	acceptFixture(t, e, raw)
	r, err = e.AcceptUnavailableDatums(ctx, raw, true)
	if err != nil || r["alreadyRecorded"] != 1 {
		t.Fatalf("non-idempotent acceptance: %v %v", r, err)
	}
	if _, err = e.DB.Pool.Exec(ctx, `DELETE FROM index_sync_failures WHERE id=$1`, "market-datum:"+m.UTxO().Ref.String()); err != nil {
		t.Fatal(err)
	}
	if err = e.acceptedDatum(ctx, m); err == nil {
		t.Fatal("receipt removal lost disposition")
	}
}

func TestAcceptedPairsDormantButNewFailuresKeepTrying(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	m, raw := acceptedFixture(t, e, strings.Repeat("a", 64), "1801")
	acceptFixture(t, e, raw)
	e.Venues = []Venue{{Venue: "jpg-v3", Address: m.Address}}
	var calls atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(404) }))
	defer s.Close()
	e.Provider.Config.KupoURL = s.URL
	e.Provider.HTTP = s.Client()
	for range 3 {
		_, _, err := e.decoded(ctx, m, "jpg-v3")
		var d *deferredDatum
		if !errors.As(err, &d) || d.outref != m.UTxO().Ref.String() {
			t.Fatalf("accepted entry admitted: %v", err)
		}
	}
	w := Work{Kind: "scan-output", Address: m.Address, Venue: "jpg-v3", Match: &m}
	if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error { return e.enqueueMarketDatumJob(ctx, tx, w) }); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err := e.Queue.Recover(ctx, "market-indexer-item"); err != nil {
			t.Fatal(err)
		}
		if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error { return e.recoverMissingDatumRepairs(ctx, tx) }); err != nil {
			t.Fatal(err)
		}
		j, err := e.Queue.Claim(ctx, "market-indexer-item")
		if err != nil || j != nil {
			t.Fatalf("dormant job claimed: %v %v", j, err)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("accepted pair called provider")
	}
	for i, hash := range []string{m.DatumHash, testDatumHash(t, "02")} {
		fresh := m
		fresh.TxHash = strings.Repeat([]string{"b", "c"}[i], 64)
		fresh.DatumHash = hash
		_, _, err := e.decoded(ctx, fresh, "jpg-v3")
		if !errors.Is(err, provider.ErrDatumUnavailable) {
			t.Fatalf("new failure did not retry: %v", err)
		}
		if _, err = e.DB.Pool.Exec(ctx, `UPDATE datum_lookup_state SET next_remote_at=now()-interval '1 second' WHERE hash=$1`, hash); err != nil {
			t.Fatal(err)
		}
		_, _, err = e.decoded(ctx, fresh, "jpg-v3")
		if !errors.Is(err, provider.ErrDatumUnavailable) {
			t.Fatal(err)
		}
	}
	if calls.Load() != 4 {
		t.Fatalf("new/shared-hash retries suppressed: %d", calls.Load())
	}
	var attempts, failTime, jobs int
	if err := e.DB.Pool.QueryRow(ctx, `SELECT attempts,(SELECT last_failed_at FROM index_sync_failures WHERE id=$1),(SELECT count(*) FROM indexer_jobs WHERE idempotency_key=$1) FROM indexer_jobs WHERE idempotency_key=$1`, "market-datum:"+m.UTxO().Ref.String()).Scan(&attempts, &failTime, &jobs); err != nil || attempts != 0 || failTime != 1 || jobs != 1 {
		t.Fatalf("dormant evidence churn: %d %d %d %v", attempts, failTime, jobs, err)
	}
}

func TestAcceptedWitnessAndInlineWakeBothEnqueueOrders(t *testing.T) {
	for _, inline := range []bool{false, true} {
		for _, revealFirst := range []bool{false, true} {
			t.Run(fmt.Sprintf("inline=%v/revealFirst=%v", inline, revealFirst), func(t *testing.T) {
				e := integrationEngine(t)
				ctx := context.Background()
				m, raw := acceptedFixture(t, e, strings.Repeat("a", 64), "1801")
				e.Venues = []Venue{{Venue: "jpg-v3", Address: m.Address}}
				acceptFixture(t, e, raw)
				enqueue := func() {
					t.Helper()
					if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error {
						return e.enqueueMarketDatumJob(ctx, tx, Work{Kind: "scan-output", Address: m.Address, Venue: "jpg-v3", Match: &m})
					}); err != nil {
						t.Fatal(err)
					}
				}
				if !revealFirst {
					enqueue()
					if j, err := e.Queue.Claim(ctx, "market-indexer-item"); err != nil || j != nil {
						t.Fatal("dormant claim")
					}
				}
				bad := historyRawTx(strings.Repeat("b", 64), []any{}, []any{}, nil)
				bad["datums"] = store.Document{m.DatumHash: "02"}
				if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error {
					return e.persistHistoryBlock(ctx, tx, Block{Height: 2, Slot: 2, Hash: strings.Repeat("c", 64), Transactions: []store.Document{bad}})
				}); err == nil {
					t.Fatal("wrong reveal accepted")
				}
				outputs := []any{}
				reveal := historyRawTx(strings.Repeat("b", 64), []any{}, outputs, nil)
				if inline {
					reveal = historyRawTx(strings.Repeat("b", 64), []any{}, []any{historyRawOutput(historyAddress(t, "2"), "2000000", "", "", "1801")}, nil)
				} else {
					reveal["datums"] = store.Document{m.DatumHash: "1801"}
				}
				persistHistoryFixture(t, e, Block{Height: 2, Slot: 2, Hash: strings.Repeat("c", 64), Transactions: []store.Document{reveal}})
				if revealFirst {
					enqueue()
				}
				j, err := e.Queue.Claim(ctx, "market-indexer-item")
				if err != nil || j == nil {
					t.Fatalf("verified reveal not claimable: %v", err)
				}
				if err = e.acceptedDatum(ctx, m); err != nil {
					t.Fatal(err)
				}
				if got, err := e.historyDatum(ctx, m.DatumHash); err != nil || got != "1801" {
					t.Fatalf("cache reuse %q %v", got, err)
				}
				if j, err = e.Queue.Claim(ctx, "market-indexer-item"); err != nil || j != nil {
					t.Fatal("duplicate claim")
				}
				var recorded bool
				if err = e.DB.Pool.QueryRow(ctx, `SELECT revealed_at IS NOT NULL FROM accepted_unavailable_datums WHERE outref=$1`, m.UTxO().Ref.String()).Scan(&recorded); err != nil || !recorded {
					t.Fatal("reveal provenance missing")
				}
			})
		}
	}
}

func TestAcceptedInputDependencyAndActiveAcceptanceFence(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	m, raw := acceptedFixture(t, e, strings.Repeat("a", 64), "1801")
	if _, err := queue.Enqueue(ctx, e.DB.Pool, "market-indexer-item", Work{Kind: "scan-output", Match: &m}, "market-datum:"+m.UTxO().Ref.String(), 0); err != nil {
		t.Fatal(err)
	}
	j, err := e.Queue.Claim(ctx, "market-indexer-item")
	if err != nil || j == nil {
		t.Fatal(err)
	}
	if _, err = e.AcceptUnavailableDatums(ctx, raw, true); err == nil {
		t.Fatal("accepted a live repair claim")
	}
	if err = e.Queue.Commit(ctx, j, func(pgx.Tx) error { return nil }); err != nil {
		t.Fatal(err)
	}
	acceptFixture(t, e, raw)
	if _, err = queue.Enqueue(ctx, e.DB.Pool, "market-indexer-item", Work{Kind: "spend-tx", TxHash: strings.Repeat("b", 64)}, "spend-recorded-input", 0); err != nil {
		t.Fatal(err)
	}
	j, err = e.Queue.Claim(ctx, "market-indexer-item")
	if err != nil || j == nil {
		t.Fatal(err)
	}
	if err = e.rescheduleDatumEntry(ctx, j, m.DatumHash, m.UTxO().Ref.String(), 0, errAcceptedDatum); err != nil {
		t.Fatal(err)
	}
	if next, err := e.Queue.Claim(ctx, "market-indexer-item"); err != nil || next != nil {
		t.Fatal("input wait retried/completed")
	}
	if err = e.rescheduleDatumEntry(ctx, j, m.DatumHash, m.UTxO().Ref.String(), 0, errAcceptedDatum); !errors.Is(err, queue.ErrLostClaim) {
		t.Fatal("lost fence")
	}
	if err = e.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO chain_history_datums(hash,cbor) VALUES($1,'1801')`, m.DatumHash); err != nil {
			return err
		}
		return wakeMarketDatumJobs(ctx, tx, m.DatumHash)
	}); err != nil {
		t.Fatal(err)
	}
	if next, err := e.Queue.Claim(ctx, "market-indexer-item"); err != nil || next == nil {
		t.Fatal("verified input not woken")
	}
}

func TestAcceptedDirectMatchRequiresOriginalAuthenticatedBytes(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	m, raw := acceptedFixture(t, e, strings.Repeat("a", 64), "1801")
	acceptFixture(t, e, raw)
	for _, datum := range []any{"02", store.Document{"int": 1}} {
		bad := m
		bad.Datum = datum
		if _, _, err := e.decoded(ctx, bad, "jpg-v3"); err == nil || errors.Is(err, errUnsupportedMarketOutput) {
			t.Fatalf("unverified direct datum reached interpretation: %v", err)
		}
		if got, err := e.storedDatum(ctx, m.DatumHash); err != nil || got != "" {
			t.Fatal("unverified bytes cached")
		}
	}
	m.Datum = "1801"
	if err := e.acceptedDatum(ctx, m); err != nil {
		t.Fatal(err)
	}
	if got, err := e.storedDatum(ctx, m.DatumHash); err != nil || got != "1801" {
		t.Fatalf("authenticated direct bytes missing: %q %v", got, err)
	}
}

func TestAcceptedFullCohortClaimStillReachesNewWork(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO accepted_unavailable_datums(outref,datum_hash,address,cohort,evidence) SELECT lpad(to_hex(n),64,'0')||'#0',lpad(to_hex(n),64,'0'),'addr1test','claim-scale','local-fixture' FROM generate_series(1,3266)n; INSERT INTO indexer_jobs(queue,payload,idempotency_key,run_at) SELECT 'market-indexer-item',jsonb_build_object('match',jsonb_build_object('datum_hash',datum_hash)),'market-datum:'||outref,'2000-01-01' FROM accepted_unavailable_datums; ANALYZE accepted_unavailable_datums; ANALYZE indexer_jobs`); err != nil {
		t.Fatal(err)
	}
	if _, err := queue.Enqueue(ctx, e.DB.Pool, "market-indexer-item", Work{Kind: "spend-tx", TxHash: strings.Repeat("f", 64)}, "new-after-dormant", 0); err != nil {
		t.Fatal(err)
	}
	claimCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	start := time.Now()
	j, err := e.Queue.Claim(claimCtx, "market-indexer-item")
	if err != nil || j == nil {
		t.Fatalf("new work starved: %v", err)
	}
	var key string
	if err = e.DB.Pool.QueryRow(ctx, `SELECT idempotency_key FROM indexer_jobs WHERE id=$1::uuid`, j.ID).Scan(&key); err != nil || key != "new-after-dormant" {
		t.Fatalf("dormant work claimed: %s %v", key, err)
	}
	t.Logf("claim through 3266 dormant entries: %s", time.Since(start))
	start = time.Now()
	for range 10 {
		j, err = e.Queue.Claim(claimCtx, "market-indexer-item")
		if err != nil || j != nil {
			t.Fatalf("idle cohort claim: %v %v", j, err)
		}
	}
	t.Logf("ten idle claims with 3266 dormant entries: %s", time.Since(start))
	var total int
	if err = e.DB.Pool.QueryRow(ctx, `SELECT sum(attempts) FROM indexer_jobs WHERE idempotency_key LIKE 'market-datum:%'`).Scan(&total); err != nil || total != 0 {
		t.Fatal("dormant cohort was claimed")
	}
}

func TestAcceptedAcceptanceFencesEveryQueueIdentity(t *testing.T) {
	for _, identity := range []string{"canonical", "dependency", "payload"} {
		t.Run(identity, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			m, raw := acceptedFixture(t, e, strings.Repeat("a", 64), "1801")
			name, key, payload := "market-indexer-item", "other-key", `{}`
			var ref *string
			switch identity {
			case "canonical":
				key = "market-datum:" + m.UTxO().Ref.String()
			case "dependency":
				name = "chain-indexer-asset"
				value := m.UTxO().Ref.String()
				ref = &value
			case "payload":
				payload = string(store.JSON(Work{Kind: "scan-output", Match: &m}))
			}
			if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO indexer_jobs(queue,payload,idempotency_key,waiting_datum_outref,locked_until) VALUES($1,$2::jsonb,$3,$4,now()+interval '1 minute')`, name, payload, key, ref); err != nil {
				t.Fatal(err)
			}
			if _, err := e.AcceptUnavailableDatums(ctx, raw, true); err == nil {
				t.Fatal("active matching claim accepted")
			}
			var count int
			if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM accepted_unavailable_datums`).Scan(&count); err != nil || count != 0 {
				t.Fatal("refused claim wrote a disposition")
			}
		})
	}
}

func TestAcceptedFullRecordedManifestReconciliation(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	raw, err := os.ReadFile("../../registry/accepted-unavailable-mainnet-20261020.json")
	if err != nil {
		t.Fatal(err)
	}
	m, err := ParseAcceptedDatumManifest(raw)
	if err != nil {
		t.Fatal(err)
	}
	entries, _ := json.Marshal(m.Entries)
	if _, err = e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_outputs(outref,transaction_id,output_index,address,created_slot,units,body) SELECT outref,split_part(outref,'#',1),split_part(outref,'#',2)::integer,address,1,'{}',jsonb_build_object('transaction_id',split_part(outref,'#',1),'output_index',split_part(outref,'#',2)::integer,'address',address,'datum_hash',hash,'datum_type','hash') FROM jsonb_to_recordset($1::jsonb) d(outref text,hash text,address text)`, entries); err != nil {
		t.Fatal(err)
	}
	if _, err = e.DB.Pool.Exec(ctx, `INSERT INTO index_sync_failures(id,chain,pipeline,entity_type,entity_key,venue_address,reason,retryable,attempts,first_failed_at,last_failed_at,body) SELECT 'market-datum:'||outref,'cardano','market','market_datum',outref,address,'market_datum_unavailable',true,1,1,1,jsonb_build_object('datumHash',hash,'outref',outref) FROM jsonb_to_recordset($1::jsonb) d(outref text,hash text,address text)`, entries); err != nil {
		t.Fatal(err)
	}
	// A real queue contains unrelated unfinished work. Repeated per-entry
	// queue scans make the full operator command exceed its production budget.
	if _, err = e.DB.Pool.Exec(ctx, `INSERT INTO indexer_jobs(queue,payload,idempotency_key,waiting_datum_outref) SELECT 'market-indexer-item',jsonb_build_object('match',jsonb_build_object('transaction_id',h,'output_index',0),'metadata',repeat('x',128)),'market-datum:'||h||'#0',h||'#0' FROM (SELECT repeat('f',56)||lpad(to_hex(i),8,'0') h FROM generate_series(1,100000) i)s`); err != nil {
		t.Fatal(err)
	}
	if _, err = e.DB.Pool.Exec(ctx, `INSERT INTO indexer_jobs(queue,payload,idempotency_key,waiting_datum_hash,waiting_datum_outref) SELECT 'market-indexer-item',jsonb_build_object('match',jsonb_build_object('transaction_id',split_part(outref,'#',1),'output_index',split_part(outref,'#',2)::integer,'datum_hash',hash)),'market-datum:'||outref,hash,outref FROM jsonb_to_recordset($1::jsonb) d(outref text,hash text,address text)`, entries); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	checkCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if r, err := e.AcceptUnavailableDatums(checkCtx, raw, false); err != nil || r["awaitingBytes"] != 3266 {
		t.Fatalf("full dryrun: %v %v", r, err)
	}
	if r, err := e.AcceptUnavailableDatums(checkCtx, raw, true); err != nil || r["entries"] != 3266 {
		t.Fatalf("full apply: %v %v", r, err)
	}
	var outputs, hashes, receipts int
	if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM accepted_unavailable_datums),(SELECT count(DISTINCT datum_hash) FROM accepted_unavailable_datums),(SELECT count(*) FROM index_sync_failures WHERE resolved_at IS NULL AND retryable AND last_failed_at=1)`).Scan(&outputs, &hashes, &receipts); err != nil || outputs != 3266 || hashes != 3240 || receipts != 3266 {
		t.Fatalf("full reconciliation changed evidence: %d/%d/%d %v", outputs, hashes, receipts, err)
	}
	var jobs, claims int
	if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*),sum(claim_token) FROM indexer_jobs`).Scan(&jobs, &claims); err != nil || jobs != 103266 || claims != 0 {
		t.Fatalf("reconciliation changed queue work: %d/%d %v", jobs, claims, err)
	}
	t.Logf("full recorded cohort dryrun+apply: %s", time.Since(start))
}

func TestAcceptedRecoveryPreservesDormantInputAndReceiptEvidence(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	m, raw := acceptedFixture(t, e, strings.Repeat("a", 64), "1801")
	acceptFixture(t, e, raw)
	e.Venues = []Venue{{Venue: "jpg-v3", Address: m.Address}}
	// A pruned old output job must not be periodically recreated from its receipt.
	if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error { return e.recoverMissingDatumRepairs(ctx, tx) }); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM indexer_jobs`).Scan(&n); err != nil || n != 0 {
		t.Fatal("dormant receipt recreated work")
	}
	var id string
	if err := e.DB.Pool.QueryRow(ctx, `INSERT INTO indexer_jobs(queue,payload,idempotency_key,waiting_datum_hash,waiting_datum_outref,attempts,finished_at) VALUES('market-indexer-item','{"kind":"spend-tx"}','failed-input',$1,$2,6,now()) RETURNING id::text`, m.DatumHash, m.UTxO().Ref.String()).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO queue_failures(job_id,queue,payload,idempotency_key,failed_at) SELECT id,queue,payload,idempotency_key,now()-interval '1 hour' FROM indexer_jobs WHERE id=$1::uuid`, id); err != nil {
		t.Fatal(err)
	}
	if err := e.Queue.Recover(ctx, "market-indexer-item"); err != nil {
		t.Fatal(err)
	}
	var unresolved bool
	if err := e.DB.Pool.QueryRow(ctx, `SELECT resolved_at IS NULL FROM queue_failures WHERE job_id=$1::uuid`, id).Scan(&unresolved); err != nil || !unresolved {
		t.Fatal("dormant failure resolved by retry")
	}
	if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO chain_history_datums(hash,cbor) VALUES($1,'1801')`, m.DatumHash); err != nil {
			return err
		}
		return wakeMarketDatumJobs(ctx, tx, m.DatumHash)
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.Queue.Recover(ctx, "market-indexer-item"); err != nil {
		t.Fatal(err)
	}
	var ref, hash string
	if err := e.DB.Pool.QueryRow(ctx, `SELECT waiting_datum_outref,waiting_datum_hash FROM indexer_jobs WHERE idempotency_key='failed-input' AND finished_at IS NULL`).Scan(&ref, &hash); err != nil || ref != m.UTxO().Ref.String() || hash != m.DatumHash {
		t.Fatalf("recovery lost dependency: %q %q %v", ref, hash, err)
	}
	// Removal of cached evidence restores the disposition even after a wake.
	if _, err := e.DB.Pool.Exec(ctx, `DELETE FROM chain_history_datums WHERE hash=$1`, hash); err != nil {
		t.Fatal(err)
	}
	if j, err := e.Queue.Claim(ctx, "market-indexer-item"); err != nil || j != nil {
		t.Fatal("evidence removal restarted dormant polling")
	}
}

func TestAcceptedOutputDetachesAndOnlyVerifiedWitnessProjects(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	seedMarketAddress(t, e)
	m := marketMatch(t, "42", 1, "")
	datum := m.Datum.(string)
	m.DatumHash = testDatumHash(t, datum)
	m.Datum = nil
	m.DatumType = "hash"
	m.Spent = nil
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO accepted_unavailable_datums(outref,datum_hash,address,cohort,evidence) VALUES($1,$2,$3,'local-fixture','test')`, m.UTxO().Ref.String(), m.DatumHash, m.Address); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "ogmios.fixture" {
			return upstreamJSON(store.Document{"result": store.Document{"slot": 30000}}), nil
		}
		if strings.HasPrefix(r.URL.Path, "/datums/") {
			calls.Add(1)
			return upstreamJSON(nil), nil
		}
		return upstreamJSON([]provider.Match{m}), nil
	}))}
	if err := e.Process(ctx, claimWork(t, e, Work{Kind: "market-window", Address: m.Address, Venue: "aggro", Stream: "created"})); err != nil {
		t.Fatal(err)
	}
	j, err := e.Queue.Claim(ctx, "market-indexer-item")
	if err != nil || j == nil {
		t.Fatal("original child missing")
	}
	if err = e.Process(ctx, j); err != nil {
		t.Fatal(err)
	}
	var pending, completions, listings int
	if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT coalesce(sum(pending),0) FROM work_windows),(SELECT count(*) FROM window_completions),(SELECT count(*) FROM listings)`).Scan(&pending, &completions, &listings); err != nil || pending != 0 || completions != 1 || listings != 0 || calls.Load() != 0 {
		t.Fatalf("false projection/blocked window: %d %d %d calls=%d %v", pending, completions, listings, calls.Load(), err)
	}
	if j, err = e.Queue.Claim(ctx, "market-indexer-item"); err != nil || j != nil {
		t.Fatal("detached dormant claim")
	}
	if _, err = e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_outputs(outref,transaction_id,output_index,address,created_slot,units,body) VALUES($1,$2,$3,$4,100,'{}',$5::jsonb)`, m.UTxO().Ref.String(), m.TxHash, m.Index, m.Address, store.JSON(m)); err != nil {
		t.Fatal(err)
	}
	witness := historyRawTx(strings.Repeat("f", 64), []any{}, []any{}, nil)
	witness["datums"] = store.Document{m.DatumHash: datum}
	persistHistoryFixture(t, e, Block{Height: 2, Slot: 201, Hash: strings.Repeat("a", 64), Transactions: []store.Document{witness}})
	j, err = e.Queue.Claim(ctx, "market-indexer-item")
	if err != nil || j == nil {
		t.Fatal("witness wake missing")
	}
	if err = e.Process(ctx, j); err != nil {
		t.Fatal(err)
	}
	if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM listings`).Scan(&listings); err != nil || listings != 1 || calls.Load() != 0 {
		t.Fatalf("verified recovery: %d calls=%d %v", listings, calls.Load(), err)
	}
	if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM window_completions`).Scan(&completions); err != nil || completions != 1 {
		t.Fatal("repair duplicated parent completion")
	}
}

func TestAcceptedWitnessAndFencedRescheduleBothCommitOrders(t *testing.T) {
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
			m, manifest := acceptedFixture(t, e, strings.Repeat("a", 64), cbor)
			acceptFixture(t, e, manifest)
			work := Work{Kind: "spend-tx", TxHash: strings.Repeat("f", 64)}
			if _, err := queue.Enqueue(ctx, e.DB.Pool, "market-indexer-item", work, "witness-race", 0); err != nil {
				t.Fatal(err)
			}
			job, err := e.Queue.Claim(ctx, "market-indexer-item")
			if err != nil || job == nil {
				t.Fatalf("claim: %v %v", job, err)
			}
			if _, err := e.DB.Pool.Exec(ctx, `UPDATE indexer_jobs SET run_at=now()+interval '30 minutes',waiting_datum_hash=$2,waiting_datum_outref=$3 WHERE id=$1::uuid`, job.ID, hash, m.UTxO().Ref.String()); err != nil {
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
				go func() {
					rescheduled <- e.rescheduleDatumEntry(ctx, job, hash, m.UTxO().Ref.String(), 0, errAcceptedDatum)
				}()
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
