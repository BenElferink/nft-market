package indexer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/store"
)

func startupEngineFixture(t *testing.T, endpoint string) *Engine {
	t.Helper()
	bridge := filepath.Join(t.TempDir(), "bridge")
	if err := os.WriteFile(bridge, []byte("#!/bin/sh\nexit 99\n"), 0700); err != nil {
		t.Fatal(err)
	}
	return &Engine{Provider: provider.New(config.Config{HistorySource: "adder", Public: config.Public{Network: "mainnet", NetworkMagic: 764824073}, OgmiosURL: endpoint, KupoURL: endpoint, UTxORPCURL: endpoint, UTxORPCOriginalCBOR: true, UTxORPCMeteringVerified: true, AdderBridgePath: bridge, UTxORPCKeyHeader: "dmtr-api-key"})}
}

func TestNativeStartupSelectionDoesNotRequireChainSource(t *testing.T) {
	var node, kupo atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			kupo.Add(1)
			w.WriteHeader(503)
			return
		}
		node.Add(1)
		var q store.Document
		json.NewDecoder(r.Body).Decode(&q)
		if q["method"] != "queryNetwork/genesisConfiguration" {
			t.Error("unexpected node proof")
		}
		w.Write([]byte(`{"jsonrpc":"2.0","id":"backend","result":{"networkMagic":764824073}}`))
	}))
	defer server.Close()
	// The market engine has no ChainSource. It must select the same qualified
	// native startup proof rather than reach the unrelated live venue index.
	for _, pipeline := range []string{"chain", "market"} {
		t.Run(pipeline, func(t *testing.T) {
			e := startupEngineFixture(t, server.URL)
			if e.ChainSource != nil {
				t.Fatal("fixture has source")
			}
			if err := e.verifyStartup(context.Background()); err != nil {
				t.Fatal(err)
			}
		})
	}
	if node.Load() != 2 || kupo.Load() != 0 {
		t.Fatal("native startup contacted Kupo", node.Load(), kupo.Load())
	}
	e := startupEngineFixture(t, server.URL)
	e.Provider.Config.HistorySource = "ogmios"
	if err := e.verifyStartup(context.Background()); err == nil || kupo.Load() != 1 {
		t.Fatal("legacy startup waived generic Kupo proof", err, kupo.Load())
	}
}

func TestNativeRunRefusesWrongNetworkConfigAndCancellationBeforeQueue(t *testing.T) {
	for _, pipeline := range []string{"chain", "market"} {
		for _, mode := range []string{"wrong-magic", "unqualified", "canceled"} {
			t.Run(pipeline+"/"+mode, func(t *testing.T) {
				var calls atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls.Add(1)
					w.Write([]byte(`{"jsonrpc":"2.0","id":"backend","result":{"networkMagic":1}}`))
				}))
				defer server.Close()
				e := startupEngineFixture(t, server.URL)
				e.continuousWorker = true
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				if mode == "unqualified" {
					e.Provider.Config.UTxORPCMeteringVerified = false
				}
				if mode == "canceled" {
					cancel()
				}
				// DB and Queue deliberately have no pool: reaching Kick would panic.
				err := e.Run(ctx, pipeline)
				if mode != "canceled" && err == nil {
					t.Fatal("invalid native startup admitted")
				}
				if mode != "wrong-magic" && calls.Load() != 0 {
					t.Fatal("invalid startup made node request")
				}
			})
		}
	}
}

func TestContinuousStartupWaitsForCapacityThenProvesNetwork(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := startupEngineFixture(t, "http://127.0.0.1:18189")
		e.continuousWorker = true
		calls := 0
		e.Provider.HTTP.Transport = mockUpstreams(func(r *http.Request) (*http.Response, error) {
			calls++
			if calls < 3 {
				return &http.Response{StatusCode: 429, Body: io.NopCloser(strings.NewReader(""))}, nil
			}
			return upstreamJSON(store.Document{"result": store.Document{"networkMagic": 764824073}}), nil
		})
		started := time.Now()
		if err := e.awaitStartup(context.Background(), "chain"); err != nil || calls != 3 || time.Since(started) != time.Minute {
			t.Fatal("startup did not wait between admitted proof attempts", err, calls, time.Since(started))
		}
	})
}

func TestContinuousRunCapacityWaitCancelsBeforeQueueOrReadiness(t *testing.T) {
	for _, pipeline := range []string{"chain", "market"} {
		t.Run(pipeline, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := startupEngineFixture(t, "http://127.0.0.1:18189")
				e.continuousWorker = true
				e.WorkerStatus = &WorkerStatus{}
				calls := 0
				e.Provider.HTTP.Transport = mockUpstreams(func(r *http.Request) (*http.Response, error) {
					calls++
					return &http.Response{StatusCode: 429, Body: io.NopCloser(strings.NewReader(""))}, nil
				})
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				started := time.Now()
				// An attempted Kick would panic: DB/Queue deliberately have no pool.
				err := e.Run(ctx, pipeline)
				if err != nil || calls != 1 || time.Since(started) != 10*time.Second || e.WorkerStatus.chainReady.Load() || e.WorkerStatus.marketReady.Load() {
					t.Fatal("capacity wait started queues, became ready or ignored cancellation", err, calls, time.Since(started))
				}
			})
		})
	}
}

func TestStartupDoesNotRetryStandaloneCapacityOrFatalAuthorization(t *testing.T) {
	for _, status := range []int{429, 401, 403} {
		synctest.Test(t, func(t *testing.T) {
			e := startupEngineFixture(t, "http://127.0.0.1:18189")
			e.continuousWorker = status != 429
			calls := 0
			e.Provider.HTTP.Transport = mockUpstreams(func(r *http.Request) (*http.Response, error) {
				calls++
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(""))}, nil
			})
			started := time.Now()
			err := e.awaitStartup(context.Background(), "chain")
			if err == nil || calls != 1 || time.Since(started) != 0 {
				t.Fatal("one-shot/fatal startup retried", status, err, calls)
			}
			var capacity provider.AdmissionError
			if errors.As(err, &capacity) != (status == 429) {
				t.Fatal("startup error classification changed", err)
			}
		})
	}
}

// #334: a continuous startup stuck on provider admission must be visible in the
// logs, throttled to the first failure and every startupLogEvery-th after it.
func TestContinuousStartupLogsAdmissionWaitThrottled(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var mu sync.Mutex
		var out bytes.Buffer
		previous := slog.Default()
		slog.SetDefault(slog.New(slog.NewJSONHandler(lockedWriter{&mu, &out}, nil)))
		defer slog.SetDefault(previous)
		oldEvery := startupLogEvery
		startupLogEvery = 3
		defer func() { startupLogEvery = oldEvery }()
		e := startupEngineFixture(t, "http://127.0.0.1:18189")
		e.continuousWorker = true
		calls := 0
		e.Provider.HTTP.Transport = mockUpstreams(func(r *http.Request) (*http.Response, error) {
			calls++
			if calls < 6 {
				return &http.Response{StatusCode: 429, Body: io.NopCloser(strings.NewReader(""))}, nil
			}
			return upstreamJSON(store.Document{"result": store.Document{"networkMagic": 764824073}}), nil
		})
		if err := e.awaitStartup(context.Background(), "market"); err != nil || calls != 6 {
			t.Fatal("startup did not recover", err, calls)
		}
		mu.Lock()
		defer mu.Unlock()
		var waits []map[string]any
		var succeeded map[string]any
		for _, raw := range bytes.Split(bytes.TrimSpace(out.Bytes()), []byte("\n")) {
			var line map[string]any
			if err := json.Unmarshal(raw, &line); err != nil {
				t.Fatal(err, string(raw))
			}
			switch line["msg"] {
			case "startup proof waiting for provider admission":
				waits = append(waits, line)
			case "startup proof succeeded after retry":
				succeeded = line
			}
		}
		if len(waits) != 2 || waits[0]["attempt"] != 1.0 || waits[1]["attempt"] != 4.0 {
			t.Fatal("wait warning not throttled to attempts 1 and 4", waits)
		}
		for _, w := range waits {
			if w["level"] != "WARN" || w["pipeline"] != "market" || w["error_class"] != "admission" || w["next_attempt_ms"] != 30000.0 {
				t.Fatal("wait warning fields", w)
			}
		}
		if succeeded == nil || succeeded["attempt"] != 6.0 || succeeded["pipeline"] != "market" {
			t.Fatal("recovery after retry not logged", succeeded)
		}
	})
}

type lockedWriter struct {
	mu *sync.Mutex
	w  *bytes.Buffer
}

func (l lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}
