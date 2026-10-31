package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/benelferink/nft-market/backend/internal/admin"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
)

func main() {
	if err := run(); err != nil {
		slog.Error("backend stopped", "error", err)
		os.Exit(1)
	}
}
func run() error {
	if len(os.Args) < 2 {
		return errors.New("usage: backend api|broker|fee-authorizer|admin|baseline|operator|verify-release|console-password-hash")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	command := os.Args[1]
	switch command {
	case "admin", "console-password-hash":
		return admin.Run(ctx, command)
	case "verify-release":
		if len(os.Args) != 2 {
			return errors.New("verify-release accepts no arguments")
		}
		c, err := config.Load()
		if err != nil {
			return err
		}
		if c.Public.Release == nil {
			return errors.New("CONTRACT_RELEASE_FILE is required")
		}
		if err = cardano.VerifyRelease(c.Public.Release); err != nil {
			return err
		}
		fmt.Println(c.Public.Release.ID)
		return nil
	}
	c, err := config.LoadForWorkload(command)
	if err != nil {
		return err
	}
	if command == "operator" {
		return runOperator(ctx, c, os.Args[2:])
	}
	return runRender(ctx, command, c)
}

func reportProviderUsage(p *provider.Client) func() {
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				p.FlushUsage()
			}
		}
	}()
	return func() {
		close(stop)
		<-done
		p.FlushUsage()
	}
}
