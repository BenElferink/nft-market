package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/benelferink/nft-market/backend/baseline"
	"github.com/benelferink/nft-market/backend/internal/api"
	"github.com/benelferink/nft-market/backend/internal/awsidentity"
	"github.com/benelferink/nft-market/backend/internal/broker"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/feeauthorizer"
	"github.com/benelferink/nft-market/backend/internal/indexer"
	"github.com/benelferink/nft-market/backend/internal/loyalty"
	"github.com/benelferink/nft-market/backend/internal/media"
	"github.com/benelferink/nft-market/backend/internal/nftcdn"
	"github.com/benelferink/nft-market/backend/internal/objectstore"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/serverruntime"
	"github.com/benelferink/nft-market/backend/internal/serviceauth"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/internal/transactions"
	"github.com/benelferink/nft-market/backend/registry"
)

func renderCredentials(role serviceauth.Role) serviceauth.Credentials {
	return serviceauth.Credentials{Role: role, CAFile: os.Getenv("SERVICE_CA_FILE"), CertFile: os.Getenv("SERVICE_CERT_FILE"), KeyFile: os.Getenv("SERVICE_KEY_FILE")}
}

// Render has a separate composition root. Remote request roles never initialize
// provider admission, direct chain sessions, Google identities or migrations.
func runRender(ctx context.Context, command string, c config.Config) (result error) {
	if command == "baseline" {
		if len(os.Args) != 2 {
			return errors.New("baseline accepts no command arguments")
		}
		operation, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		if err := store.BootstrapRender(operation, c); err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(map[string]bool{"baselineInstalled": true, "marketIsLive": false})
	}
	if c.Public.Release != nil {
		if err := cardano.VerifyRelease(c.Public.Release); err != nil {
			return err
		}
	}
	if command != "api" && command != "broker" && command != "fee-authorizer" {
		return errors.New("unsupported Render runtime command")
	}
	startup, cancelStartup := context.WithTimeout(ctx, c.Runtime.StartupTimeout)
	defer cancelStartup()
	db, err := store.Open(startup, c)
	if err != nil {
		return err
	}
	defer func() {
		// A timed-out component may still own a connection. Fatal process exit
		// must retain the drain bound rather than wait forever in Pool.Close.
		if !errors.Is(result, indexer.ErrWorkerDrainTimeout) {
			closeCtx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			result = errors.Join(result, db.CloseContext(closeCtx))
		}
	}()
	if command == "broker" {
		return runRenderBroker(ctx, startup, db, c)
	}
	// The desk reads this additive table; fail the rollout, not each request.
	if command == "api" {
		if err := baseline.VerifyCollectionTraitFacets(startup, db.Pool); err != nil {
			return err
		}
		// The desk is correct without its keyset index, only slow on large
		// collections, and a cancelled build leaves an invalid index: warn, never block.
		if err := baseline.VerifyAssetsDeskNameIndex(startup, db.Pool); err != nil {
			slog.Warn("collection desk index missing; large collections page slowly until install-assets-desk-name-index-v1 runs", "index", baseline.AssetsDeskNameIndex)
		}
	}
	role := serviceauth.API
	if command == "fee-authorizer" {
		role = serviceauth.Authorizer
	}
	credentials := renderCredentials(role)
	remote, err := broker.NewClient(os.Getenv("BROKER_ORIGIN"), credentials)
	if err != nil {
		return err
	}
	defer remote.Close()
	p := provider.New(c)
	p.Remote, p.Workload = remote, command
	engine, err := renderEngine(db, p)
	if err != nil {
		return err
	}
	defer engine.Close()
	if command == "api" {
		authorizer, err := feeauthorizer.NewMutualTLSClient(os.Getenv("FEE_AUTHORIZER_URL"), credentials)
		if err != nil {
			return err
		}
		defer authorizer.Close()
		service := &api.Server{DB: db, Provider: p, Config: c, Authorizer: authorizer, Engine: engine, Media: media.Service{DB: db, Origin: c.Public.APIOrigin}, NFTCDN: nftcdn.ForNetwork(c.Public.Network, c.NFTCDNKey)}
		if c.MediaBucket != "" {
			objects, closeObjects, err := objectstore.Open(startup, c.MediaBucket, "cardano/")
			if err != nil {
				return err
			}
			defer closeObjects()
			service.Media.Objects = media.S3{Store: objects}
		}
		server := renderHTTP(c.Listen, service.Handler())
		return serverruntime.Run(ctx, server, serverruntime.Options{DrainTimeout: c.Runtime.DrainTimeout})
	}
	signer, err := renderSigner(startup, c)
	if err != nil {
		return err
	}
	keyHash := ""
	if c.Public.Release != nil {
		keyHash = c.Public.Release.FeeAuthorizationKeyHash
	}
	service := &feeauthorizer.Server{DB: db, Provider: p, Config: c, Engine: engine, Loyalty: &loyalty.Service{DB: db, Ledger: p, FeeAuthorizationKeyHash: keyHash}, Signer: signer, Origin: os.Getenv("FEE_AUTHORIZER_URL")}
	server, err := renderPrivateHTTP(c.Listen, service.Handler(), credentials)
	if err != nil {
		return err
	}
	return serverruntime.Run(ctx, server, serverruntime.Options{DrainTimeout: c.Runtime.DrainTimeout, TLSCert: credentials.CertFile, TLSKey: credentials.KeyFile})
}

func renderSigner(ctx context.Context, c config.Config) (transactions.FeeSigner, error) {
	if c.Public.Release == nil {
		if c.Activation.MarketIsLive || os.Getenv("AWS_KMS_KEY_ARN") != "" {
			return nil, errors.New("authorizer signing identity requires its reviewed immutable release")
		}
		return nil, nil // Wallet proof and passive validation remain available.
	}
	if c.Public.Release.ServiceFeeVersion != "holder-v1" {
		return nil, errors.New("authorizer requires its reviewed immutable holder release")
	}
	awsConfig, err := awsidentity.LoadRenderConfig(ctx)
	if err != nil {
		return nil, err
	}
	return feeauthorizer.NewAWSKMSSigner(ctx, kms.NewFromConfig(awsConfig), os.Getenv("AWS_KMS_KEY_ARN"), c.Public.Release.FeeAuthorizationKeyHash, c.Activation)
}

func renderEngine(db *store.DB, p *provider.Client) (*indexer.Engine, error) {
	e := &indexer.Engine{DB: db, Provider: p, Queue: queue.Queue{DB: db}}
	if err := json.Unmarshal(registry.Venues, &e.Venues); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(registry.GatedVenues, &e.Gated); err != nil {
		return nil, err
	}
	if err := indexer.ValidateGated(e.Gated); err != nil {
		return nil, err
	}
	return e, nil
}

func renderHTTP(address string, handler http.Handler) *http.Server {
	return &http.Server{Addr: address, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 35 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16384}
}

func renderPrivateHTTP(address string, handler http.Handler, credentials serviceauth.Credentials) (*http.Server, error) {
	tlsConfig, err := credentials.ServerTLS()
	if err != nil {
		return nil, err
	}
	server := renderHTTP(address, handler)
	server.TLSConfig = tlsConfig
	return server, nil
}

func runRenderBroker(ctx, startup context.Context, db *store.DB, c config.Config) (result error) {
	// Standby returns before constructing any provider, source, archive or AWS
	// client.
	if c.BrokerMode == config.BrokerStandby {
		return runRenderStandbyBroker(ctx, c)
	}
	// The paid plan admits through its own routines (#365), for request-only
	// serving too: refuse to start rather than fail every provider call.
	if c.ProviderAdmission.Plan == "flexible" {
		if err := baseline.VerifyProviderFlexiblePlan(startup, db.Pool); err != nil {
			return err
		}
	}
	if c.BrokerMode == config.BrokerRequests {
		return runRenderRequestBroker(ctx, db, c)
	}
	// Require bounded local metadata repair before constructing any ingestion
	// source. Standby and request-only serving do not need this index.
	if err := baseline.VerifyMetadataDatumIndex(startup, db.Pool); err != nil {
		return err
	}
	// Every collection refresh writes the trait facet tables.
	if err := baseline.VerifyCollectionTraitFacets(startup, db.Pool); err != nil {
		return err
	}
	newProvider := func(workload string) *provider.Client {
		p := provider.New(c)
		p.Workload = workload
		p.ConfigureAdmission(db)
		p.BlockfrostBudget = func(ctx context.Context) (bool, error) { return db.ReserveBlockfrost(ctx, c.Public.Network) }
		return p
	}
	chainProvider, marketProvider, requestProvider := newProvider("worker-chain"), newProvider("worker-market"), newProvider("broker")
	defer reportProviderUsage(chainProvider)()
	defer reportProviderUsage(marketProvider)()
	defer reportProviderUsage(requestProvider)()
	chain, err := renderEngine(db, chainProvider)
	if err != nil {
		return err
	}
	market, err := renderEngine(db, marketProvider)
	if err != nil {
		return err
	}
	chain.ChainSource, err = provider.NewConfiguredChainSource(chainProvider)
	if err != nil {
		return err
	}
	archiveSettings, err := config.LoadArchive(c.Public.Network)
	if err != nil {
		return err
	}
	archive, closeArchive, err := store.OpenEvidenceArchive(startup, db, archiveSettings)
	if err != nil {
		return err
	}
	defer func() {
		if !errors.Is(result, indexer.ErrWorkerDrainTimeout) {
			result = errors.Join(result, closeArchive())
		}
	}()
	if archive != nil {
		chain.Evidence, market.Evidence = archive, archive
		chain.ArchiveMaintenance = archive.RunArchiveOnce
	}
	credentials := renderCredentials(serviceauth.Broker)
	handler := (&broker.Server{Provider: requestProvider, Activation: c.Activation, Network: c.Public.Network}).Handler()
	server, err := renderPrivateHTTP(c.Listen, handler, credentials)
	if err != nil {
		return err
	}
	go indexer.RunCNFTSaleRepair(ctx, market)
	return superviseRender(ctx, 35*time.Second,
		func(ctx context.Context) error {
			return indexer.RunContinuousWithDrain(ctx, chain, market, 30*time.Second)
		},
		func(ctx context.Context) error { return indexer.RunProtocolRollup(ctx, db, c.Public.Network) },
		func(ctx context.Context) error {
			return serverruntime.Run(ctx, server, serverruntime.Options{DrainTimeout: 30 * time.Second, TLSCert: credentials.CertFile, TLSKey: credentials.KeyFile})
		},
	)
}

func runRenderStandbyBroker(ctx context.Context, c config.Config) error {
	if c.BrokerMode != config.BrokerStandby || c.Activation.MarketIsLive || c.HistorySource != "adder" {
		return errors.New("standby broker requires explicit disarmed Adder configuration")
	}
	credentials := renderCredentials(serviceauth.Broker)
	server, err := renderPrivateHTTP(c.Listen, renderStandbyHandler(), credentials)
	if err != nil {
		return err
	}
	return superviseRender(ctx, 35*time.Second,
		func(ctx context.Context) error {
			return serverruntime.Run(ctx, server, serverruntime.Options{DrainTimeout: 30 * time.Second, TLSCert: credentials.CertFile, TLSKey: credentials.KeyFile})
		},
	)
}

func renderStandbyHandler() http.Handler {
	return serviceauth.Allow(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		// Operation callers use the broker wire-error contract, not the health
		// payload. Standby must remain unavailable without becoming a malformed
		// upstream response in the API (including live asset-owner reads).
		if strings.HasPrefix(r.URL.Path, "/v1/") {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"code": "admission-unavailable"})
			return
		}
		live := r.Method == http.MethodGet && r.URL.Path == "/health/live" && r.URL.RawQuery == ""
		status := http.StatusServiceUnavailable
		if live {
			status = http.StatusOK
		}
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": live, "mode": config.BrokerStandby, "ready": false})
	}), serviceauth.API, serviceauth.Authorizer)
}

// Every component shares one cancellation/deadline; an early listener failure
// cannot leave a headless worker running or postpone process shutdown.
func superviseRender(ctx context.Context, drain time.Duration, components ...func(context.Context) error) error {
	if len(components) == 0 || drain <= 0 || drain > 35*time.Second {
		return errors.New("invalid Render supervisor")
	}
	run, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan error, len(components))
	for _, component := range components {
		go func() {
			err := component(run)
			if err == nil && run.Err() == nil {
				err = errors.New("Render component stopped unexpectedly")
			}
			results <- err
		}()
	}
	remaining := len(components)
	var first error
	select {
	case <-ctx.Done():
	case first = <-results:
		remaining--
	}
	if first == context.Canceled && ctx.Err() != nil {
		first = nil
	}
	cancel()
	timer := time.NewTimer(drain)
	defer timer.Stop()
	for remaining > 0 {
		select {
		case err := <-results:
			remaining--
			if err != nil && err != context.Canceled {
				first = errors.Join(first, err)
			}
		case <-timer.C:
			return errors.Join(first, indexer.ErrWorkerDrainTimeout)
		}
	}
	return first
}
