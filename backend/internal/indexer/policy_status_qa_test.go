package indexer

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

func TestPolicyStatusQAUnknownPreservesConcurrentNativeFacts(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	e.Provider.Config.KoiosURL = "https://koios.fixture"
	p, wire := policyFixture(t, []any{5, 30000000})
	seedCollection(t, e, p, 0, 0)
	status := policyStatus(p, wire, "mainnet", time.Now())
	e.Provider.HTTP = &http.Client{Transport: mockUpstreams(func(*http.Request) (*http.Response, error) {
		// Native ingestion commits after selection, while the optional request
		// is in flight. Its classification must survive the empty response.
		if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error { return savePolicyStatus(ctx, tx, p, status) }); err != nil {
			return nil, err
		}
		return upstreamJSON([]store.Document{}), nil
	})}
	if err := e.Process(ctx, claimWork(t, e, Work{Kind: "policy-status"})); err != nil {
		t.Fatal(err)
	}
	row, err := e.DB.Collection(ctx, p)
	if err != nil || row["policyLocked"] != true || row["policyExpiresAt"] != status["policyExpiresAt"] || row["policyCheckedAt"] != status["policyCheckedAt"] {
		t.Fatalf("concurrent verified status was erased: %v %v", row, err)
	}
}

func TestPolicyStatusQAOutageRejectsStaleClaim(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	e.Provider.Config.KoiosURL = "https://koios.fixture"
	p := strings.Repeat("a", 56)
	seedCollection(t, e, p, 0, 0)
	job := claimWork(t, e, Work{Kind: "policy-status"})
	e.Provider.HTTP = &http.Client{Transport: mockUpstreams(func(*http.Request) (*http.Response, error) {
		if _, err := e.DB.Pool.Exec(ctx, `UPDATE indexer_jobs SET claim_token=claim_token+1 WHERE id=$1`, job.ID); err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	if err := e.Process(ctx, job); !errors.Is(err, queue.ErrLostClaim) {
		t.Fatalf("stale claim deferred its successor: %v", err)
	}
	var attempts, failures int
	var finished bool
	if err := e.DB.Pool.QueryRow(ctx, `SELECT attempts,finished_at IS NOT NULL,(SELECT count(*) FROM queue_failures) FROM indexer_jobs WHERE id=$1`, job.ID).Scan(&attempts, &finished, &failures); err != nil {
		t.Fatal(err)
	}
	row, err := e.DB.Collection(ctx, p)
	if err != nil || attempts != 1 || finished || failures != 0 || row["policyCheckedAt"] != nil {
		t.Fatalf("stale request mutated state: attempts=%d finished=%v failures=%d row=%v err=%v", attempts, finished, failures, row, err)
	}
}

func TestPolicyStatusQACancellationDoesNotClassifyOrDefer(t *testing.T) {
	e := integrationEngine(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e.Provider.Config.KoiosURL = "https://koios.fixture"
	p := strings.Repeat("a", 56)
	seedCollection(t, e, p, 0, 0)
	job := claimWork(t, e, Work{Kind: "policy-status"})
	e.Provider.HTTP = &http.Client{Transport: mockUpstreams(func(*http.Request) (*http.Response, error) {
		cancel()
		return nil, context.Canceled
	})}
	if err := e.Process(ctx, job); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation became an optional retry: %v", err)
	}
	ctx = context.Background()
	var attempts int
	var token int64
	var finished bool
	if err := e.DB.Pool.QueryRow(ctx, `SELECT attempts,claim_token,finished_at IS NOT NULL FROM indexer_jobs WHERE id=$1`, job.ID).Scan(&attempts, &token, &finished); err != nil {
		t.Fatal(err)
	}
	row, err := e.DB.Collection(ctx, p)
	if err != nil || attempts != 1 || token != job.Token || finished || row["policyCheckedAt"] != nil {
		t.Fatalf("canceled lookup mutated state: attempts=%d token=%d finished=%v row=%v err=%v", attempts, token, finished, row, err)
	}
}

func TestPolicyStatusQADisabledLookupDoesNotStampEvidence(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	seedCollection(t, e, p, 0, 0)
	if err := e.Process(ctx, claimWork(t, e, Work{Kind: "policy-status"})); err != nil {
		t.Fatal(err)
	}
	row, err := e.DB.Collection(ctx, p)
	if err != nil || row["policyCheckedAt"] != nil {
		t.Fatal("disabled lookup fabricated a check", row, err)
	}
}

func TestPolicyStatusQAFailedBatchCannotStartFreshGeneration(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	e.Provider.Config.KoiosURL = "https://koios.fixture"
	seedCollection(t, e, strings.Repeat("a", 56), 0, 0)
	if _, err := queue.Enqueue(ctx, e.DB.Pool, "chain-indexer-policy", Work{Kind: "policy-status"}, "failed-policy", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE indexer_jobs SET max_attempts=1 WHERE idempotency_key='failed-policy'`); err != nil {
		t.Fatal(err)
	}
	job, err := e.Queue.Claim(ctx, "chain-indexer-policy")
	if err != nil || job == nil {
		t.Fatal(job, err)
	}
	if err = e.Queue.Fail(ctx, job, errors.New("deterministic fixture failure")); err != nil {
		t.Fatal(err)
	}
	if err = e.DB.WithTx(ctx, func(tx pgx.Tx) error { return e.enqueuePolicyStatuses(ctx, tx, "") }); err != nil {
		t.Fatal(err)
	}
	var pending int
	if err = e.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM indexer_jobs WHERE finished_at IS NULL`).Scan(&pending); err != nil || pending != 0 {
		t.Fatal("exhausted work restarted", pending, err)
	}
}
