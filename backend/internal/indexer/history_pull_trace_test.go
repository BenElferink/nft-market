package indexer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/blinklabs-io/gouroboros/ledger"
)

func TestHistoryStopReasonClassification(t *testing.T) {
	for _, tc := range []struct {
		stop string
		err  error
		want string
	}{
		{"mint-units", nil, "unit_bound"},
		{"bytes", nil, "byte_bound"},
		{"blocks", nil, "block_bound"},
		{"responses", nil, "response_bound"},
		{"deadline", nil, "stream_budget"},
		{"stable-tip", nil, "tip"},
		{"provider-yield", nil, "provider_yield"},
		{"target", nil, "target"},
		{"bound", nil, "bound"},
		{"mint-units", errors.New("boom"), "error"},
		{"", provider.ErrChainSourceYield, "yield"},
	} {
		if got := historyStopReason(tc.stop, tc.err); got != tc.want {
			t.Fatalf("%q %v: got %q want %q", tc.stop, tc.err, got, tc.want)
		}
	}
	for err, want := range map[error]string{
		nil:                                              "",
		provider.ErrChainSourceYield:                     "",
		context.Canceled:                                 "context",
		errHistoryRollback:                               "rollback",
		provider.ErrChainSourceEvidence:                  "evidence",
		provider.ErrChainSourceUnavailable:               "unavailable",
		errors.New("https://user:pw@host/x"):             "other",
		provider.AdmissionError{RetryAfter: time.Second}: "admission",
		provider.ErrAdmissionUnavailable:                 "admission_unavailable",
		provider.ErrAdmissionLeaseLost:                   "lease_lost",
		errors.Join(provider.ErrChainSourceThrottled, provider.AdmissionError{RetryAfter: 30 * time.Second}): "throttled",
		fmt.Errorf("wrapped: %w", provider.AdmissionError{RetryAfter: time.Second}):                          "admission",
	} {
		if got := historyErrorClass(err); got != want {
			t.Fatalf("%v: got %q want %q", err, got, want)
		}
	}
}

func TestNativePullStopMarkers(t *testing.T) {
	o, b := nativeFixture(t, "conway", ledger.BlockTypeConway)
	cp := provider.Checkpoint{Network: "mainnet", Height: b.Height - 1, Point: &provider.Point{Slot: b.Slot - 1, Hash: b.Ancestor}}
	forward := provider.ChainEvent{Direction: provider.ChainForward, Block: &o, Tip: o.Point}
	s := &nativeFixtureStream{events: []provider.ChainEvent{forward}, terminal: provider.ErrChainSourceYield}
	pull, err := pullNativeHistory(context.Background(), s, cp, nil, 48)
	if err != nil || pull.stop != "provider-yield" {
		t.Fatal(pull.stop, err)
	}
	// A unit limit of zero stops on the first accepted block.
	s = &nativeFixtureStream{events: []provider.ChainEvent{forward}, terminal: provider.ErrChainSourceYield}
	if pull, err = pullNativeHistory(context.Background(), s, cp, nil, 0); err != nil || pull.stop != "mint-units" {
		t.Fatal(pull.stop, err)
	}
}

func TestRecordHistoryPullLogsSummaryAndCachesLastPull(t *testing.T) {
	var out bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&out, nil)))
	defer slog.SetDefault(previous)
	s := &fixtureHistoryStream{size: 100, responses: []store.Document{batchingBlock(1, 47), batchingBlock(2, 60), batchingBlock(3, 1)}}
	pull, err := pullHistoryBlocks(context.Background(), s, 0, 1, fmt.Sprintf("%064x", 1), nil, 48)
	if err != nil {
		t.Fatal(err)
	}
	status := &WorkerStatus{}
	e := &Engine{WorkerStatus: status}
	tr := newHistoryPullTrace("ogmios")
	tr.open, tr.stream, tr.commit = 1500*time.Millisecond, 2*time.Second, 3*time.Second
	e.recordHistoryPull(tr, 0, 1, pull, nil)
	var line map[string]any
	if err := json.Unmarshal(out.Bytes(), &line); err != nil {
		t.Fatal(err, out.String())
	}
	for key, want := range map[string]any{"msg": "history pull", "source": "ogmios", "stop_reason": "unit_bound", "blocks": 2.0, "bytes": 200.0, "minted_units": 107.0, "from_height": 0.0, "from_slot": 1.0, "to_height": 2.0, "to_slot": 3.0, "open_ms": 1500.0, "stream_ms": 2000.0, "commit_ms": 3000.0} {
		if line[key] != want {
			t.Fatalf("%s: got %v want %v in %s", key, line[key], want, out.String())
		}
	}
	if _, ok := line["error_class"]; ok {
		t.Fatal("successful pull reported an error class")
	}
	last := status.lastPull.Load()
	if last == nil || last.StopReason != "unit_bound" || last.Blocks != 2 || last.FinishedAt.IsZero() {
		t.Fatalf("%+v", last)
	}

	out.Reset()
	e.recordHistoryPull(newHistoryPullTrace("native"), 7, 9, historyPull{}, fmt.Errorf("dial https://user:secret@host: %w", provider.ErrChainSourceUnavailable))
	if err := json.Unmarshal(out.Bytes(), &line); err != nil {
		t.Fatal(err)
	}
	if line["stop_reason"] != "error" || line["error_class"] != "unavailable" || line["to_height"] != 7.0 || strings.Contains(out.String(), "secret") {
		t.Fatal(out.String())
	}

	// An idle yield stays below INFO and keeps the last working pull visible.
	out.Reset()
	before := status.lastPull.Load()
	e.recordHistoryPull(newHistoryPullTrace("native"), 7, 9, historyPull{}, provider.ErrChainSourceYield)
	if out.Len() != 0 || status.lastPull.Load() != before {
		t.Fatalf("yield logged at INFO or replaced lastPull: %q", out.String())
	}
}

func TestWorkerMetricsSnapshotShapeForHistoryFields(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	raw, err := json.Marshal(WorkerMetrics{SchemaVersion: 1, HistoryCursor: &WorkerHistoryCursor{Height: 12, Slot: 34, UpdatedAt: at}, LastPull: &WorkerLastPull{StopReason: "unit_bound", Blocks: 3, TotalMs: 16500, FinishedAt: at}})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err = json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	cursor, _ := m["historyCursor"].(map[string]any)
	last, _ := m["lastPull"].(map[string]any)
	if cursor["height"] != 12.0 || cursor["slot"] != 34.0 || cursor["updatedAt"] != "2026-01-02T03:04:05Z" || len(cursor) != 3 {
		t.Fatal(string(raw))
	}
	if last["stopReason"] != "unit_bound" || last["blocks"] != 3.0 || last["totalMs"] != 16500.0 || last["finishedAt"] != "2026-01-02T03:04:05Z" || len(last) != 4 {
		t.Fatal(string(raw))
	}
	raw, _ = json.Marshal(WorkerMetrics{SchemaVersion: 1})
	if strings.Contains(string(raw), "historyCursor") || strings.Contains(string(raw), "lastPull") {
		t.Fatal("absent history fields must be omitted", string(raw))
	}
}

func TestHistoryErrorPhaseKeepsClassAndHidesText(t *testing.T) {
	err := provider.OpenPhaseError{Phase: provider.OpenPhaseSession, Err: provider.AdmissionError{RetryAfter: time.Second}}
	if historyErrorClass(err) != "admission" || provider.OpenPhase(err) != "session" {
		t.Fatal(historyErrorClass(err), provider.OpenPhase(err))
	}
	if _, ok := provider.AdmissionRetryDelay(err); !ok {
		t.Fatal("phase wrapper must not hide retry classification")
	}
	if provider.OpenPhase(errors.New("x")) != "" || provider.OpenPhase(nil) != "" {
		t.Fatal("unexpected phase")
	}
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(old)
	e := &Engine{WorkerStatus: &WorkerStatus{}}
	secret := provider.OpenPhaseError{Phase: provider.OpenPhaseBridgeOpen, Err: errors.Join(provider.ErrChainSourceThrottled, errors.New("https://k:s@host"))}
	e.recordHistoryPull(newHistoryPullTrace("native"), 1, 2, historyPull{}, secret)
	out := buf.String()
	if !strings.Contains(out, "error_class=throttled") || !strings.Contains(out, "error_phase=bridge_open") || strings.Contains(out, "host") {
		t.Fatal(out)
	}
}
