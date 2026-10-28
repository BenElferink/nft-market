package loadqualification

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/benelferink/nft-market/backend/internal/indexer"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

func mixedJobIndex(j *queue.Job) (int, bool) {
	if j == nil || j.Queue != "local-load-qualification" {
		return 0, false
	}
	var payload struct {
		Local bool `json:"localFixture"`
		Index *int `json:"mixedIndex"`
	}
	d := json.NewDecoder(bytes.NewReader(j.Payload))
	d.DisallowUnknownFields()
	if d.Decode(&payload) != nil || d.Decode(new(any)) != io.EOF || !payload.Local || payload.Index == nil || *payload.Index < 0 || *payload.Index >= 8 {
		return 0, false
	}
	return *payload.Index, true
}

func (m *mixedFixture) queueWork(ctx context.Context, q queue.Queue) (int, error) {
	e := &m.evidence.Indexing
	e.Jobs = 8
	finished := map[int]bool{}
	for len(finished) < 8 {
		j, err := q.Claim(ctx, "local-load-qualification")
		if err != nil {
			return len(finished), err
		}
		if j == nil {
			timer := time.NewTimer(250 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return len(finished), ctx.Err()
			case <-timer.C:
			}
			continue
		}
		i, ok := mixedJobIndex(j)
		if !ok || finished[i] {
			return len(finished), errors.New("mixed job identity differs")
		}
		var key string
		if q.DB.Pool.QueryRow(ctx, `SELECT idempotency_key FROM indexer_jobs WHERE id=$1::uuid`, j.ID).Scan(&key) != nil || key != fmt.Sprintf("local-load-%d", i) {
			return len(finished), errors.New("mixed job key differs")
		}
		if i == 0 && j.Attempts == 1 {
			if e.RetryFailures != 0 {
				return len(finished), errors.New("mixed retry exceeded one failure")
			}
			e.FirstAttempt = j.Attempts
			if err = q.Fail(ctx, j, errors.New("synthetic local mixed retry")); err != nil {
				return len(finished), err
			}
			var at, observed time.Time
			var attempts int
			var unlocked bool
			var message string
			if q.DB.Pool.QueryRow(ctx, `SELECT run_at,clock_timestamp(),attempts,locked_until IS NULL,last_error FROM indexer_jobs WHERE id=$1::uuid AND finished_at IS NULL AND claim_token=$2`, j.ID, j.Token).Scan(&at, &observed, &attempts, &unlocked, &message) != nil || attempts != 1 || !unlocked || message != "synthetic local mixed retry" || !at.After(observed) {
				return len(finished), errors.New("mixed failure not persisted")
			}
			at = at.UTC()
			e.RetryAt = &at
			e.RetryFailures = 1
			e.FailurePersisted = true
			continue
		}
		if i == 0 {
			var claimed, scheduled time.Time
			// Claim's native now() is preserved as locked_until - Visibility;
			// a later client read cannot mask an admission before the deadline.
			if e.RetryAt == nil || j.Attempts != 2 || q.DB.Pool.QueryRow(ctx, `SELECT locked_until-make_interval(secs=>$3),run_at FROM indexer_jobs WHERE id=$1::uuid AND claim_token=$2 AND finished_at IS NULL`, j.ID, j.Token, queue.Visibility(j.Queue)).Scan(&claimed, &scheduled) != nil || !scheduled.Equal(*e.RetryAt) || claimed.Before(*e.RetryAt) {
				return len(finished), errors.New("mixed retry deadline violated")
			}
			claimed = claimed.UTC()
			e.ClaimedRetryAt = &claimed
			e.RetryAttempt = 2
			e.NotBeforeDeadline = true
		} else if j.Attempts != 1 {
			return len(finished), errors.New("mixed job unexpectedly retried")
		}
		index := 8 + i
		err = q.Commit(ctx, j, func(tx pgx.Tx) error {
			listing := m.spec.listing(index, m.wallets)
			listing["priceLovelace"] = mixedUpdatedPrice
			if err := store.UpsertListing(ctx, tx, listing, "local-load-fixture"); err != nil {
				return err
			}
			v := m.spec.identity(index, m.wallets)
			return indexer.PersistEvent(ctx, tx, store.Document{"id": mixedEffectID(i), "chain": "cardano", "kind": "update-price", "policyId": v.Policy, "unit": v.Unit, "name": v.Name, "image": "", "venue": "aggro", "amountLovelace": mixedUpdatedPrice, "previousAmountLovelace": mixedPrice, "atMs": int64(8000 + i), "at": time.UnixMilli(int64(8000 + i)).UTC().Format(time.RFC3339Nano), "localFixture": "mixed-indexing"})
		})
		if err != nil {
			return len(finished), err
		}
		called := false
		err = q.Commit(ctx, j, func(pgx.Tx) error { called = true; return errors.New("duplicate mixed callback must never run") })
		if !errors.Is(err, queue.ErrLostClaim) || called {
			return len(finished), errors.New("mixed duplicate callback was not fenced")
		}
		e.DuplicateCallbacksFenced++
		finished[i] = true
		e.Completed = len(finished)
	}
	var effects, changed, attemptOne, attemptTwo int
	if err := m.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM activity WHERE chain='cardano' AND id=ANY($1::text[]) AND body->>'localFixture'='mixed-indexing' AND body->>'amountLovelace'=$3),(SELECT count(*) FROM listings WHERE chain='cardano' AND id=ANY($2::text[]) AND price_num::text=$3 AND body->>'priceLovelace'=$3),(SELECT count(*) FROM indexer_jobs WHERE queue='local-load-qualification' AND finished_at IS NOT NULL AND attempts=1 AND locked_until IS NULL),(SELECT count(*) FROM indexer_jobs WHERE queue='local-load-qualification' AND finished_at IS NOT NULL AND attempts=2 AND locked_until IS NULL)`, mixedEffectIDs(), m.ownedIDs(), mixedUpdatedPrice).Scan(&effects, &changed, &attemptOne, &attemptTwo); err != nil || effects != 8 || changed != 8 || attemptOne != 7 || attemptTwo != 1 {
		return len(finished), errors.New("mixed committed effects differ")
	}
	e.EffectsObserved = effects
	if e.Completed != 8 || e.DuplicateCallbacksFenced != 8 || e.RetryFailures != 1 || !e.NotBeforeDeadline {
		return len(finished), errors.New("mixed retry summary differs")
	}
	return len(finished), nil
}
