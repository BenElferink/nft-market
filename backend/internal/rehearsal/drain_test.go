package rehearsal

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestFixtureDrainWaitRequiresObservedClientAbsence(t *testing.T) {
	calls := 0
	err := awaitClientDrain(context.Background(), func(context.Context) error {
		calls++
		if calls < 3 {
			return ErrCutoverWriters
		}
		return nil
	})
	if err != nil || calls != 3 {
		t.Fatalf("did not wait for actual absence: calls=%d err=%v", calls, err)
	}
}

func TestFixtureDrainWaitFailsClosedForRemainingClient(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	err := awaitClientDrain(ctx, func(context.Context) error { return ErrCutoverWriters })
	if !errors.Is(err, ErrCutoverWriters) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("remaining client did not refuse checkpoint: %v", err)
	}
}

func TestFixtureDrainWaitPreservesQueryErrorAndCancellation(t *testing.T) {
	want := errors.New("local statistics query unavailable")
	if err := awaitClientDrain(context.Background(), func(context.Context) error { return want }); !errors.Is(err, want) {
		t.Fatal("query failure became observed drain", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	called := false
	err := awaitClientDrain(ctx, func(context.Context) error { called = true; return nil })
	if called || !errors.Is(err, context.Canceled) || !errors.Is(err, ErrCutoverWriters) {
		t.Fatalf("cancelled wait accepted absence: called=%t err=%v", called, err)
	}
}
