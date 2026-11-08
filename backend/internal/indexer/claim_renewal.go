package indexer

import (
	"context"
	"errors"
	"time"
)

// Process completion cancels the job context before joining this loop. An
// in-flight renewal can therefore return context.Canceled during normal stop.
// Classify it here, before reporting a renewal error and canceling Process;
// unrelated errors remain observable even if completion concurrently cancels ctx.
func renewJobClaim(ctx context.Context, ticks <-chan time.Time, renew func(context.Context) error) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticks:
			if err := renew(ctx); err != nil {
				if errors.Is(err, context.Canceled) && ctx.Err() != nil {
					return nil
				}
				return err
			}
		}
	}
}
