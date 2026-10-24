package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/indexer"
)

func TestWorkerObserverCommonDeadlineEvenWhenNeitherReturns(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	release := make(chan struct{})
	defer close(release)
	stopped := make(chan error, 1)
	component := func(context.Context) error { <-release; return nil }
	go func() { stopped <- superviseWorkerObserver(ctx, component, component, 30*time.Millisecond) }()
	start := time.Now()
	cancel()
	select {
	case err := <-stopped:
		if !errors.Is(err, indexer.ErrWorkerDrainTimeout) || time.Since(start) > time.Second {
			t.Fatal("unresponsive components postponed the common bound", err)
		}
	case <-time.After(time.Second):
		t.Fatal("supervisor waited for a producer before starting its deadline")
	}
}
func TestWorkerObserverFatalExitCancelsAndBoundsSibling(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	err := superviseWorkerObserver(context.Background(), func(context.Context) error { return errors.New("worker stopped") }, func(context.Context) error { <-release; return nil }, 20*time.Millisecond)
	if !errors.Is(err, indexer.ErrWorkerDrainTimeout) {
		t.Fatal("sibling outlived failed supervisor without fatal fencing", err)
	}
}
func TestWorkerObserverSIGTERMHelper(t *testing.T) {
	if os.Getenv("NFT216_SIGNAL_HELPER") != "1" {
		t.Skip("subprocess fixture only")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
	defer stop()
	fmt.Println("ready")
	err := superviseWorkerObserver(ctx, func(ctx context.Context) error { <-ctx.Done(); time.Sleep(7 * time.Second); return nil }, func(context.Context) error { select {} }, 8*time.Second)
	if errors.Is(err, indexer.ErrWorkerDrainTimeout) {
		fmt.Println("fatal drain timeout; owned cleanup bypassed")
		os.Exit(42)
	}
	fmt.Fprintln(os.Stderr, "unexpected supervisor result", err)
	os.Exit(1)
}
func TestWorkerObserverActualSIGTERMRetainsSingleShutdownDeadline(t *testing.T) {
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binary, "-test.run=^TestWorkerObserverSIGTERMHelper$")
	cmd.Env = append(os.Environ(), "NFT216_SIGNAL_HELPER=1")
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	ready := make(chan string, 1)
	scanner := bufio.NewScanner(output)
	go func() {
		if scanner.Scan() {
			ready <- scanner.Text()
		}
	}()
	select {
	case line := <-ready:
		if line != "ready" {
			t.Fatal(line)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("signal fixture startup stalled")
	}
	start := time.Now()
	if err = cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 42 {
			t.Fatal("unsafe cleanup or missing fatal sentinel", err)
		}
		elapsed := time.Since(start)
		if elapsed < 7*time.Second || elapsed >= 10*time.Second {
			t.Fatal("worker+observer exceeded Cloud Run grace", elapsed)
		}
	case <-time.After(11 * time.Second):
		_ = cmd.Process.Kill()
		<-done
		t.Fatal("shutdown postponed behind a slow producer")
	}
}
