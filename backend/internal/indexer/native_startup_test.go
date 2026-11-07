package indexer

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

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
