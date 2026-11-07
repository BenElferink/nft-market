package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/indexer"
)

func TestRenderSupervisorStopsPeersOnListenerFailure(t *testing.T) {
	want := errors.New("listener failed")
	stopped := make(chan struct{})
	err := superviseRender(context.Background(), time.Second,
		func(context.Context) error { return want },
		func(ctx context.Context) error { <-ctx.Done(); close(stopped); return ctx.Err() },
	)
	if !errors.Is(err, want) {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	default:
		t.Fatal("worker outlived failed listener")
	}
}

func TestRenderSupervisorBoundsWedgedComponent(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	release := make(chan struct{})
	defer close(release)
	start := time.Now()
	err := superviseRender(ctx, 25*time.Millisecond, func(context.Context) error { <-release; return nil })
	if !errors.Is(err, indexer.ErrWorkerDrainTimeout) || time.Since(start) > time.Second {
		t.Fatal(err)
	}
}

func TestRenderSupervisorRejectsUnexpectedCleanExit(t *testing.T) {
	err := superviseRender(context.Background(), time.Second, func(context.Context) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "unexpectedly") {
		t.Fatal(err)
	}
}

func TestRenderSupervisorPreservesFailureJoinedWithCancellation(t *testing.T) {
	want := errors.New("worker shutdown failed")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := superviseRender(ctx, time.Second, func(context.Context) error {
		return errors.Join(context.Canceled, want)
	})
	if !errors.Is(err, want) {
		t.Fatalf("lost shutdown failure: %v", err)
	}
}

func TestRenderInactiveAuthorizerNeedsNoSigningIdentity(t *testing.T) {
	t.Setenv("AWS_KMS_KEY_ARN", "")
	signer, err := renderSigner(context.Background(), config.Config{})
	if signer != nil || err != nil {
		t.Fatal(signer, err)
	}
	if _, err = renderSigner(context.Background(), config.Config{Activation: config.Activation{MarketIsLive: true}}); err == nil {
		t.Fatal("active authorizer accepted no release")
	}
	t.Setenv("AWS_KMS_KEY_ARN", "unreviewed")
	if _, err = renderSigner(context.Background(), config.Config{}); err == nil {
		t.Fatal("unpinned signing identity accepted")
	}
}
