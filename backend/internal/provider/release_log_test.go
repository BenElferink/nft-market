package provider

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

type logRecord struct {
	level slog.Level
	msg   string
	attrs map[string]any
}

type captureHandler struct {
	mu   *sync.Mutex
	recs *[]logRecord
}

func (h captureHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h captureHandler) Handle(_ context.Context, r slog.Record) error {
	attrs := map[string]any{}
	r.Attrs(func(a slog.Attr) bool { attrs[a.Key] = a.Value.Any(); return true })
	h.mu.Lock()
	*h.recs = append(*h.recs, logRecord{r.Level, r.Message, attrs})
	h.mu.Unlock()
	return nil
}
func (h captureHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h captureHandler) WithGroup(string) slog.Handler      { return h }

func captureLogs(t *testing.T) func() []logRecord {
	t.Helper()
	var mu sync.Mutex
	var recs []logRecord
	old := slog.Default()
	slog.SetDefault(slog.New(captureHandler{&mu, &recs}))
	t.Cleanup(func() { slog.SetDefault(old) })
	return func() []logRecord {
		mu.Lock()
		defer mu.Unlock()
		return append([]logRecord(nil), recs...)
	}
}

func waitForLog(t *testing.T, logs func() []logRecord, msg string) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		for _, r := range logs() {
			if r.msg == msg {
				return
			}
		}
	}
	t.Fatal("never logged", msg)
}

func count(recs []logRecord, msg string) (n int) {
	for _, r := range recs {
		if r.msg == msg {
			n++
		}
	}
	return
}

func TestFirstReleaseFailureWarnsOnceAndLaterSuccessLogsAttemptCount(t *testing.T) {
	old := releaseRetryDelays
	releaseRetryDelays = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond, time.Millisecond}
	defer func() { releaseRetryDelays = old }()
	logs := captureLogs(t)
	a := &flakyRelease{failures: 3}
	l := newReleaseLease("utxorpc", a)
	l.request.Port.ID = "digest0123"
	l.request.Token = 42
	a.want = l.request
	l.OnExpireChecked(func() error { return nil })
	_ = l.Close()
	waitForLog(t, logs, "provider session release succeeded after retry")
	recs := logs()
	if count(recs, "provider session release failed") != 1 {
		t.Fatal("first failure must warn exactly once", recs)
	}
	for _, r := range recs {
		switch r.msg {
		case "provider session release failed":
			if r.level != slog.LevelWarn || r.attrs["attempt"] != int64(1) || r.attrs["token"] != int64(42) || r.attrs["port"] != "digest0123" || r.attrs["provider"] != "utxorpc" || r.attrs["error_category"] != "unavailable" {
				t.Fatal("warn fields", r.level, r.attrs)
			}
			for _, v := range r.attrs {
				if s, ok := v.(string); ok && strings.Contains(s, "fixture release timeout") {
					t.Fatal("raw error text logged", r.attrs)
				}
			}
		case "provider session release succeeded after retry":
			if r.level != slog.LevelInfo || r.attrs["attempt"] != int64(4) {
				t.Fatal("success must log the attempt count at info", r.level, r.attrs)
			}
		case "provider session release abandoned":
			t.Fatal("must not give up", r.attrs)
		}
	}
}

func TestExhaustedReleaseRetriesLogErrorWithAttemptCount(t *testing.T) {
	old := releaseRetryDelays
	releaseRetryDelays = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	defer func() { releaseRetryDelays = old }()
	logs := captureLogs(t)
	a := &flakyRelease{failures: 100}
	l := newReleaseLease("utxorpc", a)
	l.OnExpireChecked(func() error { return nil })
	_ = l.Close()
	waitForLog(t, logs, "provider session release abandoned")
	recs := logs()
	if count(recs, "provider session release failed") != 1 {
		t.Fatal("first failure must warn exactly once", recs)
	}
	for _, r := range recs {
		if r.msg == "provider session release abandoned" && (r.level != slog.LevelError || r.attrs["attempt"] != int64(4)) {
			t.Fatal("give-up must log an error with the attempt count", r.level, r.attrs)
		}
	}
}
