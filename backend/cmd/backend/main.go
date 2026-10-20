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
	"github.com/benelferink/nft-market/backend/internal/media"
	"github.com/benelferink/nft-market/backend/internal/provider"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/registry"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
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
		return errors.New("usage: backend admin|admin-collector|console-password-hash|console-grants|api|fee-authorizer|chain-indexer|market-indexer|migrate|datum-accept-unavailable MANIFEST.json [--apply]|queue-kick [chain|market]|verify-release|chain-check|replay-check SLOT|loyalty-activate PROGRAM_ID SLOT HASH|loyalty-rewind PROGRAM_ID SLOT HASH")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	command := os.Args[1]
	switch command {
	case "admin", "admin-collector", "console-password-hash", "console-grants":
		return admin.Run(ctx, command)
	}
	c, err := config.Load()
	if err != nil {
		return err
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
	if command == "chain-check" {
		checkCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		p := provider.New(c)
		engine := indexer.Engine{Provider: p}
		if err := json.Unmarshal(registry.Venues, &engine.Venues); err != nil {
			return err
		}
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
	}
	db, err := store.Open(ctx, c)
	if err != nil {
		return err
	}
	defer db.Close()
	if command == "migrate" {
		applied, err := db.Migrate(ctx)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(store.Document{"applied": applied})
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
		engine := &indexer.Engine{DB: db, Provider: provider.New(c)}
		checkCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		result, err := engine.AcceptUnavailableDatums(checkCtx, raw, len(os.Args) == 4)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(result)
	}
	p := provider.New(c)
	p.Workload = command
	p.BlockfrostBudget = func(ctx context.Context) (bool, error) { return db.ReserveBlockfrost(ctx, c.Public.Network) }
	usageDone := make(chan struct{})
	defer func() { close(usageDone); p.FlushUsage() }()
	go func() {
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		for {
			select {
			case <-usageDone:
				return
			case <-tick.C:
				p.FlushUsage()
			}
		}
	}()
	engine := &indexer.Engine{DB: db, Provider: p, Queue: queue.Queue{DB: db}}
	defer engine.Close()
	if err = json.Unmarshal(registry.Venues, &engine.Venues); err != nil {
		return err
	}
	switch command {
	case "loyalty-activate", "loyalty-rewind":
		checkCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		result, err := activateLoyalty(checkCtx, db, engine, os.Args[2:], command == "loyalty-rewind")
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
		if c.Public.Release == nil || c.Public.Release.ServiceFeeVersion != "holder-v1" || settings.CallerEmail == "" || settings.TLSCert == "" || settings.TLSKey == "" {
			return errors.New("private authorizer requires reviewed holder release, caller identity and TLS certificate")
		}
		signer, err := feeauthorizer.NewKMSSigner(ctx, settings.KMSVersion, c.Public.Release.FeeAuthorizationKeyHash)
		if err != nil {
			return err
		}
		loyaltyService := &loyalty.Service{DB: db, Ledger: p, FeeAuthorizationKeyHash: c.Public.Release.FeeAuthorizationKeyHash}
		service := &feeauthorizer.Server{DB: db, Provider: p, Config: c, Engine: engine, Loyalty: loyaltyService, Signer: signer, Audience: settings.Audience, CallerEmail: settings.CallerEmail}
		server := &http.Server{Addr: settings.Listen, Handler: service.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 35 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16384}
		done := make(chan error, 1)
		go func() { done <- server.ListenAndServeTLS(settings.TLSCert, settings.TLSKey) }()
		select {
		case err = <-done:
			if errors.Is(err, http.ErrServerClosed) {
				return nil
			}
			return err
		case <-ctx.Done():
			shutdown, cancel := context.WithTimeout(context.Background(), 35*time.Second)
			defer cancel()
			return server.Shutdown(shutdown)
		}
	case "api":
		service := &api.Server{DB: db, Provider: p, Config: c, Media: media.Service{DB: db, Origin: c.Public.APIOrigin}, Engine: engine}
		settings, err := feeauthorizer.LoadSettings()
		if err != nil {
			return err
		}
		if settings.URL != "" {
			service.Authorizer, err = feeauthorizer.NewClient(ctx, settings.URL, settings.Audience, settings.CAFile)
			if err != nil {
				return err
			}
		}
		if c.MediaBucket != "" {
			client, err := storage.NewClient(ctx)
			if err != nil {
				return errors.New("GCS identity is unavailable")
			}
			defer client.Close()
			service.Media.Objects = media.GCS{Bucket: client.Bucket(c.MediaBucket)}
		}
		// Outlive the Gateway's 600s backend keepalive. Pod preStop allows
		// endpoint removal/draining before SIGTERM; shutdown finishes in-flight
		// 25s operations before the Pod's 100s termination deadline.
		server := &http.Server{Addr: c.Listen, Handler: service.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 35 * time.Second, IdleTimeout: 620 * time.Second, MaxHeaderBytes: 32768}
		done := make(chan error, 1)
		go func() { done <- server.ListenAndServe() }()
		select {
		case err = <-done:
			if errors.Is(err, http.ErrServerClosed) {
				return nil
			}
			return err
		case <-ctx.Done():
			shutdown, cancel := context.WithTimeout(context.Background(), 35*time.Second)
			defer cancel()
			return server.Shutdown(shutdown)
		}
	default:
		return errors.New("unknown backend command")
	}
}
