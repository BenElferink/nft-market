package indexer

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

func TestUnavailableOutputDetachesWithoutBlockingWindow(t *testing.T) {
	for _, stream := range []string{"created", "spent"} {
		for _, state := range []string{"provider-outage", "outage-cooldown", "in-flight"} {
			t.Run(stream+"/"+state, func(t *testing.T) {
				e := integrationEngine(t)
				seedMarketAddress(t, e)
				ctx := context.Background()
				spendHash := strings.Repeat("b", 64)
				old := marketMatch(t, "41", 0, spendHash)
				target := marketMatch(t, "42", 1, "")
				target.Spent = nil
				if stream == "spent" {
					target.TxHash = spendHash
				}
				datum := target.Datum.(string)
				target.DatumHash = testDatumHash(t, datum)
				target.Datum = nil
				target.DatumType = "hash"
				cause := "upstream HTTP status 503"
				if state != "provider-outage" {
					lease := "NULL"
					kind := "outage"
					cause = errDatumProviderOutage.Error()
					if state == "in-flight" {
						lease = "now()+interval '2 minutes'"
						kind = ""
						cause = errDatumProbeInProgress.Error()
					}
					if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO datum_lookup_state(hash,next_remote_at,failure_kind,lease_until) VALUES($1,now()+interval '5 minutes',NULLIF($2,''),`+lease+`)`, target.DatumHash, kind); err != nil {
						t.Fatal(err)
					}
				}
				datumCalls := 0
				e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(r *http.Request) (*http.Response, error) {
					if r.URL.Host == "ogmios.fixture" {
						return upstreamJSON(store.Document{"result": store.Document{"slot": 30000}}), nil
					}
					if strings.HasPrefix(r.URL.Path, "/datums/") {
						datumCalls++
						response := upstreamJSON(nil)
						response.StatusCode = 503
						return response, nil
					}
					if strings.Contains(r.URL.Path, spendHash) {
						return upstreamJSON([]provider.Match{target}), nil
					}
					if stream == "spent" {
						return upstreamJSON([]provider.Match{old}), nil
					}
					return upstreamJSON([]provider.Match{target}), nil
				}))}
				if err := e.Process(ctx, claimWork(t, e, Work{Kind: "market-window", Address: old.Address, Venue: "aggro", Stream: stream})); err != nil {
					t.Fatal(err)
				}
				j, err := e.Queue.Claim(ctx, "market-indexer-item")
				if err != nil || j == nil {
					t.Fatalf("child claim: %v", err)
				}
				if err = e.Process(ctx, j); err != nil {
					t.Fatal(err)
				}
				key := "market-datum:" + target.UTxO().Ref.String()
				var finished bool
				var pending, completions, repairs, book, sales int
				var last, waiting, kind string
				var misses int
				var delay time.Duration
				err = e.DB.Pool.QueryRow(ctx, `SELECT finished_at IS NOT NULL,(SELECT coalesce(sum(pending),0) FROM work_windows),(SELECT count(*) FROM window_completions),(SELECT count(*) FROM indexer_jobs WHERE idempotency_key=$2),(SELECT count(*) FROM listings),(SELECT count(*) FROM sales) FROM indexer_jobs WHERE id=$1::uuid`, j.ID, key).Scan(&finished, &pending, &completions, &repairs, &book, &sales)
				if err != nil || !finished || pending != 0 || completions != 1 || repairs != 1 || book != 0 || sales != 0 {
					t.Fatalf("window/projection state: finished=%v pending=%d completions=%d repairs=%d book=%d sales=%d err=%v", finished, pending, completions, repairs, book, sales, err)
				}
				err = e.DB.Pool.QueryRow(ctx, `SELECT last_error,waiting_datum_hash,run_at-now() FROM indexer_jobs WHERE idempotency_key=$1 AND finished_at IS NULL`, key).Scan(&last, &waiting, &delay)
				if err != nil || last != cause || waiting != target.DatumHash || delay < 4*time.Minute || delay > 5*time.Minute {
					t.Fatalf("cause/retry changed: last=%q waiting=%q delay=%s err=%v", last, waiting, delay, err)
				}
				if err = e.DB.Pool.QueryRow(ctx, `SELECT coalesce(failure_kind,''),misses FROM datum_lookup_state WHERE hash=$1`, target.DatumHash).Scan(&kind, &misses); err != nil || misses != 0 || ((state != "in-flight") != (kind == "outage")) {
					t.Fatalf("lookup classification changed: %q %d %v", kind, misses, err)
				}
				// Replayed original delivery cannot complete the window or duplicate repairs.
				if err = e.Process(ctx, j); !errors.Is(err, queue.ErrLostClaim) {
					t.Fatalf("completed delivery accepted: %v", err)
				}
				if state == "provider-outage" && datumCalls != 1 || state != "provider-outage" && datumCalls != 0 {
					t.Fatalf("unexpected remote calls: %d", datumCalls)
				}
				if _, err = e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_outputs(outref,transaction_id,output_index,address,created_slot,units,body) VALUES($1,$2,$3,$4,100,'{}',$5::jsonb)`, target.UTxO().Ref.String(), target.TxHash, target.Index, target.Address, store.JSON(target)); err != nil {
					t.Fatal(err)
				}
				witness := historyRawTx(strings.Repeat("f", 64), []any{}, []any{}, nil)
				witness["datums"] = store.Document{target.DatumHash: datum}
				persistHistoryFixture(t, e, Block{Height: 2, Slot: 201, Hash: strings.Repeat("a", 64), Transactions: []store.Document{witness}})
				repair, err := e.Queue.Claim(ctx, "market-indexer-item")
				if err != nil || repair == nil {
					t.Fatalf("witness failed to wake repair: %v", err)
				}
				if err = e.Process(ctx, repair); err != nil {
					t.Fatal(err)
				}
				var unresolved, complete int
				err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM listings),(SELECT count(*) FROM index_sync_failures WHERE id=$1 AND resolved_at IS NULL),(SELECT count(*) FROM window_completions)`, key).Scan(&book, &unresolved, &complete)
				if err != nil || book != 1 || unresolved != 0 || complete != 1 {
					t.Fatalf("genuine recovery/projection failed: book=%d unresolved=%d complete=%d err=%v", book, unresolved, complete, err)
				}
			})
		}
	}
}

func TestUnavailableSpentInputStillGatesSettlement(t *testing.T) {
	e := integrationEngine(t)
	seedMarketAddress(t, e)
	ctx := context.Background()
	hash := strings.Repeat("b", 64)
	old := marketMatch(t, "41", 0, hash)
	old.DatumHash = testDatumHash(t, old.Datum)
	old.Datum = nil
	old.DatumType = "hash"
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO datum_lookup_state(hash,next_remote_at,failure_kind) VALUES($1,now()+interval '5 minutes','outage')`, old.DatumHash); err != nil {
		t.Fatal(err)
	}
	produced := old
	produced.TxHash, produced.Address, produced.Spent = hash, historyAddress(t, "2"), nil
	produced.DatumHash = ""
	e.Provider.HTTP = &http.Client{Transport: mockUpstreams(func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, hash) {
			return upstreamJSON([]provider.Match{produced}), nil
		}
		return upstreamJSON([]provider.Match{old}), nil
	})}
	j := claimWork(t, e, Work{Kind: "spend-tx", Address: old.Address, Venue: "aggro", TxHash: hash, Match: &old})
	err := e.Process(ctx, j)
	var deferred *deferredDatum
	if !errors.As(err, &deferred) || deferred.cause != errDatumProviderOutage {
		t.Fatalf("unresolved input not gated: %v", err)
	}
	var finished bool
	var projections, repairs int
	err = e.DB.Pool.QueryRow(ctx, `SELECT finished_at IS NOT NULL,(SELECT count(*) FROM sales)+(SELECT count(*) FROM activity)+(SELECT count(*) FROM spent_market_outputs),(SELECT count(*) FROM indexer_jobs WHERE idempotency_key LIKE 'market-datum:%') FROM indexer_jobs WHERE id=$1::uuid`, j.ID).Scan(&finished, &projections, &repairs)
	if err != nil || finished || projections != 0 || repairs != 0 {
		t.Fatalf("input completed without proof: finished=%v projections=%d repairs=%d err=%v", finished, projections, repairs, err)
	}
	// Expected failures retain the original claim and its settlement responsibility.
	if err = e.rescheduleDatum(ctx, j, deferred.hash, datumOutageCheck, deferred.cause); err != nil {
		t.Fatal(err)
	}
}

func TestOutageDetachmentPreservesExistingRepairAndLocalWake(t *testing.T) {
	for _, existing := range []bool{false, true} {
		name := "local-preimage-already-present"
		if existing {
			name = "existing-claimed-repair"
		}
		t.Run(name, func(t *testing.T) {
			e := integrationEngine(t)
			ctx := context.Background()
			m := marketMatch(t, "41", 0, "")
			datum := m.Datum.(string)
			m.DatumHash = testDatumHash(t, datum)
			m.Datum = nil
			w := Work{Kind: "scan-output", Address: m.Address, Venue: "aggro", Match: &m}
			key := "market-datum:" + m.UTxO().Ref.String()
			if existing {
				if _, err := queue.Enqueue(ctx, e.DB.Pool, "market-indexer-item", w, key, 3600); err != nil {
					t.Fatal(err)
				}
				if _, err := e.DB.Pool.Exec(ctx, `UPDATE indexer_jobs SET last_error='earlier cause',waiting_datum_hash=$2,locked_until=now()+interval '1 minute',claim_token=4,attempts=2 WHERE idempotency_key=$1`, key, m.DatumHash); err != nil {
					t.Fatal(err)
				}
			} else if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO chain_history_datums(hash,cbor) VALUES($1,$2)`, m.DatumHash, datum); err != nil {
				t.Fatal(err)
			}
			var before []byte
			if existing {
				if err := e.DB.Pool.QueryRow(ctx, `SELECT to_jsonb(j) FROM indexer_jobs j WHERE idempotency_key=$1`, key).Scan(&before); err != nil {
					t.Fatal(err)
				}
			}
			cause := &deferredDatum{hash: m.DatumHash, cause: errDatumProviderOutage}
			if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error { return e.enqueueMarketDatum(ctx, tx, w, cause) }); err != nil {
				t.Fatal(err)
			}
			if existing {
				var after []byte
				if err := e.DB.Pool.QueryRow(ctx, `SELECT to_jsonb(j) FROM indexer_jobs j WHERE idempotency_key=$1`, key).Scan(&after); err != nil {
					t.Fatal(err)
				}
				if string(before) != string(after) {
					t.Fatal("detachment changed existing claim/cause/retry")
				}
			} else {
				j, err := e.Queue.Claim(ctx, "market-indexer-item")
				if err != nil || j == nil {
					t.Fatalf("available preimage delayed repair: %v", err)
				}
			}
		})
	}
}

func TestOutageDetachedRepairReusesWitnessThatPrecedesJobVisibility(t *testing.T) {
	e := integrationEngine(t)
	seedMarketAddress(t, e)
	ctx := context.Background()
	m := marketMatch(t, "41", 0, "")
	m.Spent = nil
	datum := m.Datum.(string)
	m.DatumHash = testDatumHash(t, datum)
	m.Datum = nil
	m.DatumType = "hash"
	if err := provider.ValidateDatum(m.DatumHash, datum); err != nil {
		t.Fatal(err)
	}
	// A BEFORE INSERT trigger deterministically places authenticated witness bytes
	// after enqueue's local read but before the new repair is visible to its wake.
	_, err := e.DB.Pool.Exec(ctx, `CREATE FUNCTION application.nft151_witness_before_insert() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN INSERT INTO chain_history_datums(hash,cbor) VALUES(TG_ARGV[0],TG_ARGV[1]); UPDATE indexer_jobs SET run_at=now() WHERE waiting_datum_hash=TG_ARGV[0] AND finished_at IS NULL; RETURN NEW; END $$`)
	if err != nil {
		t.Fatal(err)
	}
	trigger := `CREATE TRIGGER nft151_reveal BEFORE INSERT ON indexer_jobs FOR EACH ROW WHEN (NEW.idempotency_key LIKE 'market-datum:%') EXECUTE FUNCTION application.nft151_witness_before_insert('` + m.DatumHash + `','` + datum + `')`
	if _, err = e.DB.Pool.Exec(ctx, trigger); err != nil {
		t.Fatal(err)
	}
	w := Work{Kind: "scan-output", Address: m.Address, Venue: "aggro", Match: &m}
	key := "market-datum:" + m.UTxO().Ref.String()
	if err = e.DB.WithTx(ctx, func(tx pgx.Tx) error {
		return e.enqueueMarketDatum(ctx, tx, w, &deferredDatum{hash: m.DatumHash, cause: errDatumProviderOutage})
	}); err != nil {
		t.Fatal(err)
	}
	var delay time.Duration
	if err = e.DB.Pool.QueryRow(ctx, `SELECT run_at-now() FROM indexer_jobs WHERE idempotency_key=$1`, key).Scan(&delay); err != nil || delay < 4*time.Minute || delay > 5*time.Minute {
		t.Fatalf("bounded handoff retry changed: %s %v", delay, err)
	}
	// Advance only the disposable test job's clock; the production retry policy
	// remains five minutes and shared provider cooldown is never changed.
	if _, err = e.DB.Pool.Exec(ctx, `UPDATE indexer_jobs SET run_at=now() WHERE idempotency_key=$1`, key); err != nil {
		t.Fatal(err)
	}
	datumCalls := 0
	e.Provider.HTTP = &http.Client{Transport: mockUpstreams(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Path, "/datums/") {
			datumCalls++
			t.Error("ordinary retry ignored local witness")
		}
		return upstreamJSON([]provider.Match{m}), nil
	})}
	j, err := e.Queue.Claim(ctx, "market-indexer-item")
	if err != nil || j == nil {
		t.Fatalf("ordinary eligible claim: %v", err)
	}
	if err = e.Process(ctx, j); err != nil {
		t.Fatal(err)
	}
	var listings, unresolved int
	if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM listings),(SELECT count(*) FROM index_sync_failures WHERE id=$1 AND resolved_at IS NULL)`, key).Scan(&listings, &unresolved); err != nil || listings != 1 || unresolved != 0 || datumCalls != 0 {
		t.Fatalf("retained witness lost: listings=%d unresolved=%d remoteCalls=%d err=%v", listings, unresolved, datumCalls, err)
	}
}
