package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/benelferink/nft-market/compat/adder/bridge"
)

func main() {
	// The parent may be killed while FollowTip or stdin is blocked. Its
	// CommandContext timer then disappears, so the child must own its bound.
	// The hard exit also closes sockets if a lower-level read ignores cancel.
	hardStop := time.AfterFunc(7*time.Second, func() { os.Exit(124) })
	defer hardStop.Stop()
	parent, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(parent, 6*time.Second)
	defer cancel()
	if bridge.Serve(ctx, os.Stdin, os.Stdout) != nil {
		os.Exit(1)
	}
}
