package provider

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/store"
)

// orderAdmission fakes the shared slot. On take it records whether the bridge
// child had already been spawned (its first act is creating marker).
type orderAdmission struct {
	AdmissionStore
	marker        string
	spawnedAtTake atomic.Bool
	takes         atomic.Int32
	releases      atomic.Int32
	deny          bool
	usable        time.Duration
}

func (a *orderAdmission) ProviderSession(_ context.Context, action string, _ store.ProviderSessionRequest) (store.ProviderSessionDecision, error) {
	switch action {
	case "take":
		a.takes.Add(1)
		if _, err := os.Stat(a.marker); err == nil {
			a.spawnedAtTake.Store(true)
		}
		if a.deny {
			return store.ProviderSessionDecision{AdmissionDecision: store.AdmissionDecision{RetryAfter: 20 * time.Millisecond}}, nil
		}
		return store.ProviderSessionDecision{AdmissionDecision: store.AdmissionDecision{Allowed: true}, Token: 3, UsableFor: a.usable}, nil
	case "release":
		a.releases.Add(1)
	}
	return store.ProviderSessionDecision{AdmissionDecision: store.AdmissionDecision{Allowed: true}}, nil
}
func (a *orderAdmission) ReserveProviderRequest(context.Context, store.AdmissionPort, int16, int) (store.AdmissionDecision, error) {
	return store.AdmissionDecision{Allowed: true}, nil
}

func orderFixture(t *testing.T, a *orderAdmission) (*AdderSource, Checkpoint) {
	t.Helper()
	dir := t.TempDir()
	a.marker = filepath.Join(dir, "spawned")
	script := "#!/bin/sh\n: > '" + a.marker + "'\nwhile IFS= read -r row; do\nprintf '%s\\n' '{\"ok\":true}'\ndone\n"
	path := filepath.Join(dir, "bridge")
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	c := New(config.Config{Public: config.Public{Network: "mainnet", NetworkMagic: 764824073}, UTxORPCURL: "https://utxorpc.fixture", AdderBridgePath: path})
	c.Admission = a
	return &AdderSource{Client: c}, Checkpoint{Network: "mainnet", Height: -1}
}

func TestOpenAcquiresSessionBeforeSpawnAndBoundsChildByLease(t *testing.T) {
	for _, tc := range []struct {
		name   string
		usable time.Duration
		bound  time.Duration // the child deadline must not pass this, measured from open
	}{
		{"lease shorter than the process budget", 2 * time.Second, 2 * time.Second},
		{"lease longer than the process budget", 30 * time.Second, adderProcessBudget},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := &orderAdmission{usable: tc.usable}
			source, cp := orderFixture(t, a)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			before := time.Now()
			stream, err := source.openStream(ctx, cp, false)
			if err != nil {
				t.Fatal(err)
			}
			s := stream.(*adderStream)
			if a.takes.Load() != 1 || a.spawnedAtTake.Load() {
				t.Fatal("session slot must be taken before the child is spawned", a.takes.Load(), a.spawnedAtTake.Load())
			}
			if _, err := os.Stat(a.marker); err != nil {
				t.Fatal("child never spawned", err)
			}
			if s.deadline.After(s.lease.Deadline()) {
				t.Fatal("child deadline passes the lease deadline")
			}
			if s.deadline.After(before.Add(tc.bound + time.Second)) {
				t.Fatal("child deadline passes its bound", s.deadline.Sub(before))
			}
			if err := stream.Close(); err != nil {
				t.Fatal(err)
			}
			select {
			case <-s.done:
			default:
				t.Fatal("child alive after close")
			}
			if a.releases.Load() != 1 {
				t.Fatal("slot not released exactly once after the child ended", a.releases.Load())
			}
		})
	}
}

func TestSessionWaitTimeoutIsAdmissionSessionNotBridgeOpen(t *testing.T) {
	a := &orderAdmission{deny: true}
	source, cp := orderFixture(t, a)
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	_, err := source.openStream(ctx, cp, false)
	var capacity AdmissionError
	if !errors.As(err, &capacity) {
		t.Fatal("want an admission error, got", err)
	}
	if got := OpenPhase(err); got != OpenPhaseSession {
		t.Fatal("phase", got)
	}
	if OpenSessionWait(err) < 100*time.Millisecond {
		t.Fatal("session wait not recorded", OpenSessionWait(err))
	}
	if _, statErr := os.Stat(a.marker); statErr == nil {
		t.Fatal("child spawned while waiting for the slot")
	}
}
