package provider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/store"
)

func nativeStartupConfig(t *testing.T, endpoint string) config.Config {
	t.Helper()
	bridge := filepath.Join(t.TempDir(), "bridge")
	if err := os.WriteFile(bridge, []byte("#!/bin/sh\nexit 99\n"), 0700); err != nil {
		t.Fatal(err)
	}
	return config.Config{HistorySource: "adder", Public: config.Public{Network: "mainnet", NetworkMagic: 764824073}, OgmiosURL: endpoint, KupoURL: endpoint, UTxORPCURL: endpoint, UTxORPCOriginalCBOR: true, UTxORPCMeteringVerified: true, AdderBridgePath: bridge, UTxORPCKeyHeader: "dmtr-api-key"}
}

func TestNativeStartupNetworkOnlyStrictAndUncached(t *testing.T) {
	for _, result := range []string{`{"networkMagic":764824073}`, `{"networkMagic":1}`, `{}`, `{"networkMagic":"764824073"}`, `{"networkMagic":-1}`} {
		t.Run(result, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != "POST" || r.URL.Path != "/" {
					t.Error("startup contacted non-node endpoint")
					w.WriteHeader(500)
					return
				}
				var request store.Document
				json.NewDecoder(r.Body).Decode(&request)
				if request["method"] != "queryNetwork/genesisConfiguration" {
					t.Error("unexpected startup method")
				}
				w.Header().Set("Content-Type", "application/json")
				w.Write([]byte(`{"jsonrpc":"2.0","id":"backend","result":` + result + `}`))
			}))
			defer server.Close()
			c := New(nativeStartupConfig(t, server.URL))
			err := c.VerifyNativeStartup(context.Background())
			if (err == nil) != (result == `{"networkMagic":764824073}`) || calls.Load() != 1 || !c.verifiedAt.IsZero() {
				t.Fatal("startup proof or generic cache changed", err, calls.Load())
			}
		})
	}
}

func TestNativeStartupRejectsInvalidQualificationAndCancellationBeforeNetwork(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(500) }))
	defer server.Close()
	for _, mode := range []string{"unqualified", "wrong-source", "invalid-bridge", "canceled"} {
		c := New(nativeStartupConfig(t, server.URL))
		ctx, cancel := context.WithCancel(context.Background())
		switch mode {
		case "unqualified":
			c.Config.UTxORPCOriginalCBOR = false
		case "wrong-source":
			c.Config.HistorySource = "ogmios"
		case "invalid-bridge":
			c.Config.AdderBridgePath = "/absent/bridge"
		case "canceled":
			cancel()
		}
		if err := c.VerifyNativeStartup(ctx); err == nil {
			t.Fatal(mode, "admitted")
		}
		cancel()
	}
	if calls.Load() != 0 {
		t.Fatal("invalid startup contacted provider", calls.Load())
	}
}

func TestNativeStartupInternalAndCallerDeadlines(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.Copy(io.Discard, r.Body); <-r.Context().Done() }))
	defer server.Close()
	c := New(nativeStartupConfig(t, server.URL))
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	began := time.Now()
	if err := c.VerifyNativeStartup(ctx); err == nil || time.Since(began) > time.Second {
		t.Fatal("caller cancellation not bounded", err)
	}
	// Inspect the actual outbound context without waiting eight seconds.
	c = New(nativeStartupConfig(t, server.URL))
	c.HTTP.Transport = nativeStartupRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		if admissionClass(r.Context()) != AdmissionStartup {
			t.Error("native node proof lost startup admission class")
		}
		deadline, ok := r.Context().Deadline()
		if !ok || time.Until(deadline) > 8*time.Second || time.Until(deadline) < 7*time.Second {
			t.Error("missing internal eight-second bound")
		}
		return nil, context.Canceled
	})
	if err := c.VerifyNativeStartup(context.Background()); err == nil {
		t.Fatal("transport failure admitted")
	}
}

type nativeStartupRoundTripFunc func(*http.Request) (*http.Response, error)

func (f nativeStartupRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestNativeStartupUsesSQLAdmissionAndReleasesSession(t *testing.T) {
	db := providerSQLFixture(t)
	var active, peak, calls atomic.Int32
	server := httptest.NewServer(websocketPeer(&active, &peak, &calls))
	defer server.Close()
	c := New(nativeStartupConfig(t, server.URL))
	c.Config.ProviderAdmission = config.ProviderAdmission{Required: true}
	c.ConfigureAdmission(db)
	if err := c.VerifyNativeStartup(context.Background()); err != nil {
		t.Fatal(err)
	}
	var admitted, remaining int64
	if err := db.Pool.QueryRow(context.Background(), `SELECT COALESCE(sum(requests_admitted+sessions_admitted),0)::bigint,COALESCE(sum(active_sessions+blocked_expired_sessions),0)::bigint FROM operations.provider_admission_metrics()`).Scan(&admitted, &remaining); err != nil || admitted == 0 || remaining != 0 || calls.Load() != 1 || !c.verifiedAt.IsZero() {
		t.Fatal("SQL admission bypass or generic cache changed", admitted, remaining, calls.Load(), err)
	}
}
