package main

import (
	"cloud.google.com/go/storage"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/benelferink/nft-market/backend/internal/admin"
	"github.com/benelferink/nft-market/backend/internal/api"
	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/feeauthorizer"
	"github.com/benelferink/nft-market/backend/internal/indexer"
	"github.com/benelferink/nft-market/backend/internal/loyalty"
	"github.com/benelferink/nft-market/backend/internal/maintenance"
	"github.com/benelferink/nft-market/backend/internal/media"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/serverruntime"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/registry"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"strconv"
	"syscall"
	"time"
)

func main() {
	if err := run(); err != nil {
		slog.Error("backend stopped", "error", err)
		os.Exit(1)
	}
}
func run() error {
	if len(os.Args) < 2 {
		return errors.New("usage: backend admin|admin-collector|console-password-hash|console-grants|api|fee-authorizer|worker|chain-indexer|market-indexer|migrate|maintenance-status|maintenance-recover KIND OWNER TOKEN RECEIPT_SHA256|datum-accept-unavailable MANIFEST.json [--apply]|queue-kick [chain|market]|verify-release|chain-check|replay-check SLOT|loyalty-activate PROGRAM_ID SLOT HASH|loyalty-rewind PROGRAM_ID SLOT HASH")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	command := os.Args[1]
	switch command {
	case "admin", "admin-collector", "console-password-hash", "console-grants":
		return admin.Run(ctx, command)
	}
	c, err := config.LoadForWorkload(command)
	if err != nil {
		return err
	}
	if command == "worker" {
		runtime.GOMAXPROCS(1)
		if debug.SetMemoryLimit(-1) > 1536<<20 {
			debug.SetMemoryLimit(1536 << 20)
		}
	}
	if c.Public.Release != nil {
		if err = cardano.VerifyRelease(c.Public.Release); err != nil {
			return err
		}
	}
	if command == "verify-release" {
		if c.Public.Release == nil {
			return errors.New("CONTRACT_RELEASE_FILE is required")
		}
		fmt.Println(c.Public.Release.ID)
		return nil
	}
	startupCtx, finishStartup := context.WithTimeout(ctx, c.Runtime.StartupTimeout)
	defer finishStartup()
	db, err := store.Open(startupCtx, c)
	if err != nil {
		return err
	}
	closeDatabase := true
	defer func() {
		if closeDatabase {
			db.Close()
		}
	}()
	if command == "maintenance-status" {
		if len(os.Args) != 2 {
			return errors.New("maintenance-status accepts no arguments")
		}
		fence, err := maintenance.ReadFence(ctx, db.Pool)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(fence)
	}
	if command == "maintenance-recover" {
		if len(os.Args) != 6 {
			return errors.New("maintenance-recover requires KIND OWNER TOKEN RECEIPT_SHA256")
		}
		token, err := strconv.ParseInt(os.Args[4], 10, 64)
		if err != nil || token < 1 {
			return errors.New("invalid maintenance recovery token")
		}
		guard, err := maintenance.Lock(ctx, db.Pool)
		if err != nil {
			return err
		}
		defer guard.Close()
		fence := maintenance.Fence{Kind: os.Args[2], Owner: os.Args[3], Token: token}
		if err = guard.Recover(ctx, fence, os.Args[5]); err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(store.Document{"recovered": true, "kind": fence.Kind, "owner": fence.Owner, "token": fence.Token})
	}
	if command == "migrate" {
		applied, err := db.Migrate(ctx)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(store.Document{"applied": applied})
	}
	var archiveReader *store.EvidenceArchive
	switch command {
	case "worker", "chain-indexer", "market-indexer", "replay-check", "datum-accept-unavailable", "loyalty-activate", "loyalty-rewind":
		settings, err := config.LoadArchive(c.Public.Network)
		if err != nil {
			return err
		}
		var closeArchive func() error
		archiveReader, closeArchive, err = store.OpenEvidenceArchive(ctx, db, settings)
		if err != nil {
			return errors.New("evidence archive identity or client unavailable")
		}
		defer func() {
			if closeDatabase {
				_ = closeArchive()
			}
		}()
	}
	if command == "datum-accept-unavailable" {
		if len(os.Args) < 3 || len(os.Args) > 4 || (len(os.Args) == 4 && os.Args[3] != "--apply") {
			return errors.New("usage: backend datum-accept-unavailable MANIFEST.json [--apply] (default: dry-run)")
		}
		f, err := os.Open(os.Args[2])
		if err != nil {
			return err
		}
		defer f.Close()
		raw, err := io.ReadAll(io.LimitReader(f, (4<<20)+1))
		if err != nil {
			return err
		}
		manifest, err := indexer.ParseAcceptedDatumManifest(raw)
		if err != nil {
			return err
		}
		if manifest.Network != c.Public.Network {
			return errors.New("accepted manifest network mismatch")
		}
		p := provider.New(c)
		p.Workload = command
		p.ConfigureAdmission(db)
		p.BlockfrostBudget = func(ctx context.Context) (bool, error) { return db.ReserveBlockfrost(ctx, c.Public.Network) }
		engine := &indexer.Engine{DB: db, Provider: p}
		if archiveReader != nil {
			engine.Evidence = archiveReader
		}
		defer engine.Close()
		defer p.FlushUsage()
		checkCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		var result map[string]any
		if len(os.Args) == 4 {
			err = maintenance.Run(checkCtx, db.Pool, "repair", command, func(operation context.Context) error {
				var e error
				result, e = engine.AcceptUnavailableDatums(operation, raw, true)
				return e
			})
		} else {
			result, err = engine.AcceptUnavailableDatums(checkCtx, raw, false)
		}
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(result)
	}
	p := provider.New(c)
	p.Workload = command
	p.ConfigureAdmission(db)
	p.BlockfrostBudget = func(ctx context.Context) (bool, error) { return db.ReserveBlockfrost(ctx, c.Public.Network) }
	defer reportProviderUsage(p)()
	engine := &indexer.Engine{DB: db, Provider: p, Queue: queue.Queue{DB: db}}
	if archiveReader != nil {
		engine.Evidence = archiveReader
	}
	if command != "worker" && command != "chain-indexer" && command != "market-indexer" && command != "api" && command != "fee-authorizer" {
		defer engine.Close()
	}
	if err = json.Unmarshal(registry.Venues, &engine.Venues); err != nil {
		return err
	}
	switch command {
	case "chain-check":
		checkCtx, cancel := context.WithTimeout(provider.WithAdmissionClass(ctx, provider.AdmissionStartup), 90*time.Second)
		defer cancel()
		if err := p.Verify(checkCtx, engine.ProofAddresses()); err != nil {
			return fmt.Errorf("chain-check identity verification: %w", err)
		}
		protocol, err := p.Protocol(checkCtx)
		if err != nil {
			return fmt.Errorf("chain-check protocol parameters: %w", err)
		}
		tip, err := p.Tip(checkCtx)
		if err != nil {
			return fmt.Errorf("chain-check tip query: %w", err)
		}
		return json.NewEncoder(os.Stdout).Encode(store.Document{"network": c.Public.Network, "networkMagic": c.Public.NetworkMagic, "verifiedTipSlot": tip, "maxTxSize": protocol.MaxTxSize, "coinsPerUtxoByte": protocol.CoinsPerUtxoByte, "plutusV3": len(protocol.CostModels["PlutusV3"]) > 0})
	case "worker":
		p.Workload = "worker-chain"
		engine.ChainSource, err = provider.NewConfiguredChainSource(p)
		if err != nil {
			return err
		}
		marketProvider := provider.New(c)
		marketProvider.Workload = "worker-market"
		marketProvider.ConfigureAdmission(db)
		marketProvider.BlockfrostBudget = p.BlockfrostBudget
		defer reportProviderUsage(marketProvider)()
		market := &indexer.Engine{DB: db, Provider: marketProvider, Queue: queue.Queue{DB: db}, Venues: append([]indexer.Venue(nil), engine.Venues...)}
		if archiveReader != nil {
			market.Evidence = archiveReader
			engine.ArchiveMaintenance = archiveReader.RunArchiveOnce
		}
		if c.Runtime.Platform == config.RuntimeCloudRun {
			observerConfig := c
			observerConfig.DatabaseURL = os.Getenv("CONSOLE_COLLECTOR_DATABASE_URL")
			if observerConfig.DatabaseURL == "" {
				return errors.New("continuous Cloud Run worker requires its separate console collector database identity")
			}
			if err = observerConfig.ConfigureRuntime("collector", 1); err != nil {
				return err
			}
			observerDB, openErr := store.Open(startupCtx, observerConfig)
			if openErr != nil {
				return openErr
			}
			defer func() {
				if closeDatabase {
					observerDB.Close()
				}
			}()
			finishStartup()
			err = runWorkerWithObserver(ctx, engine, market, observerDB)
		} else {
			err = indexer.RunContinuous(ctx, engine, market)
		}
		if errors.Is(err, indexer.ErrWorkerDrainTimeout) {
			// A wedged engine still owns its resources. Let main's fatal exit
			// terminate it; waiting in Pool.Close would erase the drain bound.
			closeDatabase = false
		}
		return err
	case "loyalty-activate", "loyalty-rewind":
		if _, err := parseLoyaltyArguments(os.Args[2:]); err != nil {
			return err
		}
		checkCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		var result store.Document
		err = maintenance.Run(checkCtx, db.Pool, "repair", command, func(operation context.Context) error {
			var e error
			result, e = activateLoyalty(operation, db, engine, os.Args[2:], command == "loyalty-rewind")
			return e
		})
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(result)
	case "replay-check":
		if len(os.Args) != 3 {
			return errors.New("replay-check requires a minimum coverage slot")
		}
		floor, err := strconv.ParseInt(os.Args[2], 10, 64)
		if err != nil || floor < 1 {
			return errors.New("invalid replay coverage slot")
		}
		checkCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		result, err := engine.ReplayCheck(checkCtx, floor)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(result)
	case "chain-indexer":
		engine.ChainSource, err = provider.NewConfiguredChainSource(p)
		if err != nil {
			return err
		}
		return engine.Run(ctx, "chain")
	case "market-indexer":
		return engine.Run(ctx, "market")
	case "queue-kick":
		if len(os.Args) != 3 {
			return errors.New("queue-kick requires chain or market")
		}
		return engine.Kick(ctx, os.Args[2])
	case "fee-authorizer":
		settings, err := feeauthorizer.LoadSettings()
		if err != nil {
			return err
		}
		if err = settings.ValidateServer(c.Runtime.Platform); err != nil {
			return err
		}
		if c.Public.Release == nil || c.Public.Release.ServiceFeeVersion != "holder-v1" {
			return errors.New("private authorizer requires its reviewed immutable holder release")
		}
		signer, disposeSigner, err := serverruntime.Initialize(startupCtx, c.Runtime.StartupTimeout, func(lifetime context.Context) (*feeauthorizer.KMSSigner, error) {
			return feeauthorizer.NewKMSSigner(lifetime, settings.KMSVersion, c.Public.Release.FeeAuthorizationKeyHash)
		})
		defer disposeSigner()
		if err != nil {
			return err
		}
		loyaltyService := &loyalty.Service{DB: db, Ledger: p, FeeAuthorizationKeyHash: c.Public.Release.FeeAuthorizationKeyHash}
		service := &feeauthorizer.Server{DB: db, Provider: p, Config: c, Engine: engine, Loyalty: loyaltyService, Signer: signer, Audience: settings.Audience, CallerEmail: settings.CallerEmail, Transport: settings.Transport}
		server := &http.Server{Addr: settings.Listen, Handler: service.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 35 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16384}

		finishStartup()
		closeDatabase = false
		return serverruntime.Run(ctx, server, serverruntime.Options{DrainTimeout: c.Runtime.DrainTimeout, TLSCert: settings.TLSCert, TLSKey: settings.TLSKey, Cleanup: func(cleanup context.Context) error { engine.Close(); return db.CloseContext(cleanup) }})

	case "api":
		service := &api.Server{DB: db, Provider: p, Config: c, Media: media.Service{DB: db, Origin: c.Public.APIOrigin}, Engine: engine}
		settings, err := feeauthorizer.LoadSettings()
		if err != nil {
			return err
		}
		if settings.URL != "" {
			authorizer, disposeAuthorizer, openErr := serverruntime.Initialize(startupCtx, c.Runtime.StartupTimeout, func(lifetime context.Context) (*feeauthorizer.Client, error) {
				return feeauthorizer.NewConfiguredClient(lifetime, settings)
			})
			defer disposeAuthorizer()
			service.Authorizer, err = authorizer, openErr
			if authorizer != nil {
				defer authorizer.Close()
			}
			if err != nil {
				return err
			}
		}
		if c.MediaBucket != "" {
			client, disposeStorage, err := serverruntime.Initialize(startupCtx, c.Runtime.StartupTimeout, func(lifetime context.Context) (*storage.Client, error) { return storage.NewClient(lifetime) })
			defer disposeStorage()
			if err != nil {
				return errors.New("GCS identity is unavailable")
			}
			defer client.Close()
			service.Media.Objects = media.GCS{Bucket: client.Bucket(c.MediaBucket)}
		}
		// Retain the legacy Gateway keepalive while the common lifecycle applies
		// the platform's bounded drain without changing application handlers.
		server := &http.Server{Addr: c.Listen, Handler: service.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 35 * time.Second, IdleTimeout: 620 * time.Second, MaxHeaderBytes: 32768}
		finishStartup()
		closeDatabase = false
		return serverruntime.Run(ctx, server, serverruntime.Options{DrainTimeout: c.Runtime.DrainTimeout, Cleanup: func(cleanup context.Context) error { engine.Close(); return db.CloseContext(cleanup) }})

	default:
		return errors.New("unknown backend command")
	}
}

func reportProviderUsage(p *provider.Client) func() {
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				p.FlushUsage()
			}
		}
	}()
	return func() {
		close(stop)
		<-done
		p.FlushUsage()
	}
}
