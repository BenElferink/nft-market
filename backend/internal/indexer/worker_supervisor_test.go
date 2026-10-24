package indexer

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestSupervisorCancelsAndDrainsOnPartialStartupAndFailure(t *testing.T) {
	for _, phase := range []string{"startup", "running"} {
		t.Run(phase, func(t *testing.T) {
			started := make(chan struct{})
			drained := atomic.Bool{}
			failure := errors.New("fixture " + phase + " failure")
			err := supervise(context.Background(), []namedPipeline{
				{"chain", func(ctx context.Context) error {
					close(started)
					<-ctx.Done()
					time.Sleep(10 * time.Millisecond)
					drained.Store(true)
					return nil
				}},
				{"market", func(ctx context.Context) error {
					if phase == "running" {
						<-started
					}
					return failure
				}},
			}, time.Second)
			if !errors.Is(err, failure) || !drained.Load() {
				t.Fatalf("failure=%v drained=%v", err, drained.Load())
			}
		})
	}
}

func TestSupervisorBoundsShutdownAndRejectsUnexpectedExit(t *testing.T) {
	done := make(chan struct{})
	err := supervise(context.Background(), []namedPipeline{
		{"stalled", func(context.Context) error { <-done; return nil }},
		{"exited", func(context.Context) error { return nil }},
	}, 20*time.Millisecond)
	close(done)
	if err == nil || !strings.Contains(err.Error(), "shutdown deadline") || !strings.Contains(err.Error(), "unexpectedly") {
		t.Fatal(err)
	}
}

func TestSupervisorSIGTERMSubprocess(t *testing.T) {
	if os.Getenv("NFT188_SIGNAL_CHILD") == "1" {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM)
		defer stop()
		err := supervise(ctx, []namedPipeline{
			{"chain", func(ctx context.Context) error {
				os.Stdout.WriteString("chain ready\n")
				<-ctx.Done()
				os.Stdout.WriteString("chain drained\n")
				return nil
			}},
			{"market", func(ctx context.Context) error {
				os.Stdout.WriteString("market ready\n")
				<-ctx.Done()
				os.Stdout.WriteString("market drained\n")
				return nil
			}},
		}, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSupervisorSIGTERMSubprocess$")
	cmd.Env = append(os.Environ(), "NFT188_SIGNAL_CHILD=1")
	read, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 256)
	output := ""
	for !strings.Contains(output, "chain ready") || !strings.Contains(output, "market ready") {
		n, readErr := read.Read(buf)
		output += string(buf[:n])
		if readErr != nil {
			t.Fatalf("child startup output=%q error=%v", output, readErr)
		}
	}
	if err = cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	for {
		n, readErr := read.Read(buf)
		output += string(buf[:n])
		if readErr != nil {
			break
		}
	}
	if err = cmd.Wait(); err != nil {
		t.Fatalf("SIGTERM exit=%v output=%q", err, output)
	}
	if !strings.Contains(output, "chain drained") || !strings.Contains(output, "market drained") {
		t.Fatalf("child did not drain: %q", output)
	}
}

func TestIdleBackoffBoundsAndReset(t *testing.T) {
	b := idleBackoff{}
	if got := b.next(); got != 100*time.Millisecond {
		t.Fatal(got)
	}
	for i := 0; i < 20; i++ {
		if got := b.next(); got > 2*time.Second {
			t.Fatal(got)
		}
	}
	if b.next() != 2*time.Second {
		t.Fatal("idle poll did not settle")
	}
	b.reset()
	if b.next() != 100*time.Millisecond {
		t.Fatal("fresh work did not reset idle backoff")
	}
}

func TestNewProcessIDIsUnique(t *testing.T) {
	first, err := NewProcessID()
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewProcessID()
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 32 || len(second) != 32 || first == second {
		t.Fatalf("process identities %q %q", first, second)
	}
}
