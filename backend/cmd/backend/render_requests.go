package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/benelferink/nft-market/backend/internal/admin"
	"github.com/benelferink/nft-market/backend/internal/broker"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/serverruntime"
	"github.com/benelferink/nft-market/backend/internal/serviceauth"
	"github.com/benelferink/nft-market/backend/internal/store"
)

// Request serving is independent of continuous ingestion. This composition has
// no engine, native stream, evidence archive, signing client or background jobs.
// It retains the normal named-operation, mTLS and durable admission boundaries.
func runRenderRequestBroker(ctx context.Context, db *store.DB, c config.Config) error {
	if c.BrokerMode != config.BrokerRequests || c.HistorySource != "adder" || c.Activation.MarketIsLive || !c.ProviderAdmission.Required || c.OgmiosURL == "" || c.KupoURL == "" || db == nil || db.Pool == nil {
		return errors.New("request broker requires disarmed admitted provider configuration and database")
	}
	p := provider.New(c)
	p.Workload = "broker"
	p.ConfigureAdmission(db)
	p.BlockfrostBudget = func(ctx context.Context) (bool, error) { return db.ReserveBlockfrost(ctx, c.Public.Network) }
	defer reportProviderUsage(p)()
	operations := (&broker.Server{Provider: p, Activation: c.Activation, Network: c.Public.Network}).Handler()
	handler := serviceauth.Allow(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.RawQuery == "" && (r.URL.Path == "/health/live" || r.URL.Path == "/health/ready") {
			// Liveness is not provider readiness. Reads independently verify provider
			// identity; no periodic health request consumes provider quota.
			live := r.URL.Path == "/health/live"
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			if !live {
				w.WriteHeader(http.StatusServiceUnavailable)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": live, "mode": config.BrokerRequests, "ready": false})
			return
		}
		operations.ServeHTTP(w, r)
	}), serviceauth.API, serviceauth.Authorizer)
	credentials := renderCredentials(serviceauth.Broker)
	server, err := renderPrivateHTTP(c.Listen, handler, credentials)
	if err != nil {
		return err
	}
	return superviseRender(ctx, 35*time.Second,
		func(ctx context.Context) error { return admin.RunSQLCollector(ctx, db) },
		func(ctx context.Context) error {
			return serverruntime.Run(ctx, server, serverruntime.Options{DrainTimeout: 30 * time.Second, TLSCert: credentials.CertFile, TLSKey: credentials.KeyFile})
		},
	)
}
