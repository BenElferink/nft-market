package indexer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/jackc/pgx/v5"
)

func TestSpentHydrationPartitionsWithoutPartialProgress(t *testing.T) {
	for _, recoverable := range []bool{true, false} {
		t.Run(strconv.FormatBool(recoverable), func(t *testing.T) {
			e := integrationEngine(t)
			seedMarketAddress(t, e)
			ctx := context.Background()
			hash := strings.Repeat("b", 64)
			m := marketMatch(t, "41", 0, hash)
			j := claimWork(t, e, Work{Kind: "spend-tx", TxHash: hash, Address: m.Address, Match: &m})
			calls := 0
			e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(r *http.Request) (*http.Response, error) {
				calls++
				if recoverable && r.URL.Query().Has("created_before") {
					return upstreamJSON([]provider.Match{m}), nil
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(strings.Repeat(" ", 8000001)))}, nil
			}))}
			rows, err := e.spentMatches(ctx, m.Address, m.Spent.Slot, hash)
			if recoverable {
				if err != nil || len(rows) != 1 || calls != 3 {
					t.Fatalf("partition/dedup failed: rows=%d calls=%d error=%v", len(rows), calls, err)
				}
			} else {
				if !errors.Is(err, provider.ErrMatchOverflow) || rows != nil {
					t.Fatalf("partial hydration accepted: %d %v", len(rows), err)
				}
				e.recordFailure(ctx, j, err)
				var pending, retryable bool
				var cursor int64
				if err = e.DB.Pool.QueryRow(ctx, `SELECT finished_at IS NULL,(SELECT bool_and(retryable) FROM index_sync_failures),(SELECT (body->>'spentSlot')::bigint FROM discover_addresses WHERE address='market-fixture') FROM indexer_jobs WHERE id=$1`, j.ID).Scan(&pending, &retryable, &cursor); err != nil || !pending || !retryable || cursor != 1 {
					t.Fatalf("hydration gap advanced: %v %v %d %v", pending, retryable, cursor, err)
				}
				if _, err = e.DB.Pool.Exec(ctx, `UPDATE indexer_jobs SET locked_until=now()-interval '1 second' WHERE id=$1`, j.ID); err != nil {
					t.Fatal(err)
				}
				e.recordFailure(ctx, j, provider.ErrMatchOverflow)
				var attempts int
				if err = e.DB.Pool.QueryRow(ctx, `SELECT attempts FROM index_sync_failures WHERE id=$1`, "market-spend-gap:"+hash).Scan(&attempts); err != nil || attempts != 1 {
					t.Fatalf("expired claim changed failure record: attempts=%d error=%v", attempts, err)
				}
				if err = e.Queue.Commit(ctx, j, func(_ pgx.Tx) error { return nil }); !errors.Is(err, queue.ErrLostClaim) {
					t.Fatalf("expired diagnostic writer changed progress %v", err)
				}
			}
		})
	}
}

func TestDenseUnrelatedSpentRowsDoNotConsumeTargetBudget(t *testing.T) {
	e := integrationEngine(t)
	seedMarketAddress(t, e)
	hash := strings.Repeat("b", 64)
	m := marketMatch(t, "41", 0, hash)
	rows := make([]provider.Match, 10002)
	for i := range rows {
		other := m
		other.TxHash = fmt.Sprintf("%064x", i+1)
		spent := *m.Spent
		spent.TxHash = strings.Repeat("f", 64)
		other.Spent = &spent
		rows[i] = other
	}
	rows[len(rows)-1] = m
	calls := 0
	e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(r *http.Request) (*http.Response, error) {
		calls++
		if !r.URL.Query().Has("created_before") {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(strings.Repeat(" ", 8000001)))}, nil
		}
		return upstreamJSON(rows), nil
	}))}
	got, err := e.spentMatches(context.Background(), m.Address, m.Spent.Slot, hash)
	if err != nil || len(got) != 1 || calls != 3 {
		t.Fatalf("unrelated density stalled small target: rows=%d calls=%d error=%v", len(got), calls, err)
	}
}
