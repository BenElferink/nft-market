package main

import (
	"context"
	"errors"
	"time"

	"github.com/benelferink/nft-market/backend/internal/admin"
	"github.com/benelferink/nft-market/backend/internal/indexer"
	"github.com/benelferink/nft-market/backend/internal/store"
)

// The SQL observer is continuous worker work with its own read-only database
// role/pool, rather than a timer warming a request-billed console instance.
func runWorkerWithObserver(ctx context.Context, chain, market *indexer.Engine, observer *store.DB) error {
	return superviseWorkerObserver(ctx, func(ctx context.Context) error {
		return indexer.RunContinuousWithDrain(ctx, chain, market, 7*time.Second)
	}, func(ctx context.Context) error { return admin.RunSQLCollector(ctx, observer) }, 8*time.Second)
}

// The deadline starts on cancellation or the first component exit. Neither a
// delayed producer nor an unresponsive observer can postpone that common clock.
func superviseWorkerObserver(ctx context.Context, worker, observer func(context.Context) error, drain time.Duration) error {
	if drain <= 0 || drain > 8*time.Second {
		return errors.New("invalid Cloud Run worker shutdown allowance")
	}
	run, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan error, 2)
	for _, component := range []func(context.Context) error{worker, observer} {
		go func() {
			err := component(run)
			if err == nil && run.Err() == nil {
				err = errors.New("continuous worker component stopped unexpectedly")
			}
			results <- err
		}()
	}
	var first error
	remaining := 2
	select {
	case <-ctx.Done():
	case first = <-results:
		remaining--
	}
	cancel()
	timer := time.NewTimer(drain)
	defer timer.Stop()
	for remaining > 0 {
		select {
		case err := <-results:
			remaining--
			if err != nil && !errors.Is(err, context.Canceled) {
				first = errors.Join(first, err)
			}
		case <-timer.C:
			return errors.Join(first, indexer.ErrWorkerDrainTimeout)
		}
	}
	if ctx.Err() != nil && errors.Is(first, context.Canceled) {
		return nil
	}
	return first
}
