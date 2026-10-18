package indexer

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
)

func seedMarketAddress(t *testing.T, e *Engine) {
	t.Helper()
	installFixtureMarketRelease(e)
	e.Venues = []Venue{{Venue: "aggro", Address: "market-fixture"}}
	e.Provider.Config.KupoURL = "https://kupo.fixture"
	e.Provider.Config.OgmiosURL = "https://ogmios.fixture"
	if _, err := e.DB.Pool.Exec(context.Background(), `INSERT INTO discover_addresses(chain,address,body) VALUES('cardano','market-fixture','{"createdSlot":1,"spentSlot":1}')`); err != nil {
		t.Fatal(err)
	}
}

func TestImmutableMarketPoisonCompletesWithValidSibling(t *testing.T) {
	e := integrationEngine(t)
	seedMarketAddress(t, e)
	ctx := context.Background()
	valid := marketMatch(t, "41", 0, "")
	valid.Spent = nil
	rows := []provider.Match{valid}
	for i, datum := range []any{nil, "ff", "00"} {
		m := valid
		m.Index = uint32(i + 1)
		m.Datum = datum
		rows = append(rows, m)
	}
	unknown := valid
	unknown.Index, unknown.Datum, unknown.DatumHash = 4, nil, testDatumHash(t, valid.Datum)
	rows = append(rows, unknown)
	e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Path, "/datums/") {
			return &http.Response{StatusCode: 404, Body: http.NoBody}, nil
		}
		if r.URL.Host == "ogmios.fixture" {
			return upstreamJSON(store.Document{"result": store.Document{"slot": 30000}}), nil
		}
		if r.URL.Query().Has("unspent") {
			return upstreamJSON([]provider.Match{valid}), nil
		}
		return upstreamJSON(rows), nil
	}))}
	if err := e.Process(ctx, claimWork(t, e, Work{Kind: "market-window", Address: "market-fixture", Venue: "aggro", Stream: "created"})); err != nil {
		t.Fatal(err)
	}
	var last *queue.Job
	for i := 0; i < len(rows); i++ {
		j, err := e.Queue.Claim(ctx, "market-indexer-item")
		if err != nil || j == nil {
			t.Fatalf("missing child %v", err)
		}
		if err = e.Process(ctx, j); err != nil {
			t.Fatal(err)
		}
		last = j
	}
	if err := e.Process(ctx, last); !errors.Is(err, queue.ErrLostClaim) {
		t.Fatalf("duplicate unfenced completion: %v", err)
	}
	var listings, rejects, completions, pending, retries int
	var cursor int64
	if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM listings),(SELECT count(*) FROM index_sync_failures WHERE reason='unsupported_market_output' AND NOT retryable),(SELECT count(*) FROM window_completions),(SELECT sum(pending) FROM work_windows),(body->>'createdSlot')::bigint,(SELECT count(*) FROM indexer_jobs WHERE payload->>'window' IS NULL AND payload->>'kind'='scan-output' AND finished_at IS NULL) FROM discover_addresses WHERE address='market-fixture'`).Scan(&listings, &rejects, &completions, &pending, &cursor, &retries); err != nil {
		t.Fatal(err)
	}
	if listings != 1 || rejects != 3 || completions != 5 || pending != 0 || cursor != 30000-StabilitySlots || retries != 1 {
		t.Fatalf("poison blocked valid output: listing=%d rejected=%d completed=%d pending=%d cursor=%d", listings, rejects, completions, pending, cursor)
	}
	// Revealing the datum later repairs the independent retry without reopening
	// or decrementing the original window's completed items.
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE indexer_jobs SET run_at=now() WHERE finished_at IS NULL`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE datum_lookup_state SET next_remote_at=now()-interval '1 second' WHERE hash=$1`, unknown.DatumHash); err != nil {
		t.Fatal(err)
	}
	e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(r *http.Request) (*http.Response, error) {
		if strings.HasPrefix(r.URL.Path, "/datums/") {
			return upstreamJSON(store.Document{"datum": valid.Datum}), nil
		}
		return upstreamJSON([]provider.Match{unknown}), nil
	}))}
	j, err := e.Queue.Claim(ctx, "market-indexer-item")
	if err != nil || j == nil {
		t.Fatalf("deferred datum lost: %v", err)
	}
	if err = e.Process(ctx, j); err != nil {
		t.Fatal(err)
	}
	if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM index_sync_failures WHERE reason='market_datum_unavailable' AND retryable`).Scan(&retries); err != nil || retries != 0 {
		t.Fatalf("revealed datum retry unresolved %d %v", retries, err)
	}
}

func TestMissingProviderDatumRemainsRetryable(t *testing.T) {
	e := integrationEngine(t)
	seedMarketAddress(t, e)
	ctx := context.Background()
	m := marketMatch(t, "41", 0, "")
	m.Datum, m.DatumHash = nil, strings.Repeat("d", 64)
	e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader(""))}, nil
	}))}
	j := claimWork(t, e, Work{Kind: "scan-output", Venue: "aggro", Match: &m})
	if err := e.Process(ctx, j); err == nil {
		t.Fatal("provider failure terminally accepted")
	}
	var rejects int
	var finished bool
	if err := e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM index_sync_failures),finished_at IS NOT NULL FROM indexer_jobs WHERE id=$1`, j.ID).Scan(&rejects, &finished); err != nil || rejects != 0 || finished {
		t.Fatalf("provider failure misclassified: %d %v %v", rejects, finished, err)
	}
}

func TestMarketOverflowSubdividesAndParkDoesNotAdvance(t *testing.T) {
	for _, stream := range []string{"created", "spent"} {
		for _, recoverable := range []bool{true, false} {
			t.Run(stream+strconv.FormatBool(recoverable), func(t *testing.T) {
				e := integrationEngine(t)
				seedMarketAddress(t, e)
				ctx := context.Background()
				calls, end := 0, int64(0)
				e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(r *http.Request) (*http.Response, error) {
					if r.URL.Host == "ogmios.fixture" {
						return upstreamJSON(store.Document{"result": store.Document{"slot": 1000000}}), nil
					}
					calls++
					start, _ := strconv.ParseInt(r.URL.Query().Get(stream+"_after"), 10, 64)
					end, _ = strconv.ParseInt(r.URL.Query().Get(stream+"_before"), 10, 64)
					if recoverable && end-start <= 16000 {
						return upstreamJSON([]provider.Match{}), nil
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(strings.Repeat(" ", 8000001)))}, nil
				}))}
				if err := e.Process(ctx, claimWork(t, e, Work{Kind: "market-window", Address: "market-fixture", Venue: "aggro", Stream: stream})); err != nil {
					t.Fatal(err)
				}
				state, err := e.marketState(ctx, Work{Address: "market-fixture"})
				if err != nil {
					t.Fatal(err)
				}
				if calls <= 1 {
					t.Fatal("overflow retried unchanged")
				}
				if recoverable {
					if store.Number(state, stream+"Slot") != end || store.String(state, stream+"Gap") != "" {
						t.Fatalf("narrow cursor mismatch %s", store.JSON(state))
					}
				} else {
					var gaps, windows int
					if err = e.DB.Pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM index_sync_failures WHERE retryable AND reason='market_window_parked'),(SELECT count(*) FROM work_windows)`).Scan(&gaps, &windows); err != nil || gaps != 1 || windows != 0 || store.Number(state, stream+"Slot") != 1 || store.String(state, stream+"Gap") == "" {
						t.Fatalf("park skipped history %s gaps=%d windows=%d error=%v", store.JSON(state), gaps, windows, err)
					}
					e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(r *http.Request) (*http.Response, error) {
						if r.URL.Host == "ogmios.fixture" {
							return upstreamJSON(store.Document{"result": store.Document{"slot": 1000000}}), nil
						}
						return upstreamJSON([]provider.Match{}), nil
					}))}
					if err = e.Process(ctx, claimWork(t, e, Work{Kind: "market-window", Address: "market-fixture", Venue: "aggro", Stream: stream})); err != nil {
						t.Fatal(err)
					}
					if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM index_sync_failures WHERE retryable`).Scan(&gaps); err != nil || gaps != 0 {
						t.Fatalf("park did not resolve: %d %v", gaps, err)
					}
				}
			})
		}
	}
}
