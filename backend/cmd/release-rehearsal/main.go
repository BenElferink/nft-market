package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/benelferink/nft-market/backend/internal/releaserehearsal"
)

func main() {
	// The disposable fixture has no inherited routing, credentials or settings.
	os.Clearenv()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(releaserehearsal.Run(ctx, os.Args[1:], os.Stdout))
}
