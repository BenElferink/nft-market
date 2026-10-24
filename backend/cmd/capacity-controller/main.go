package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata"

	"cloud.google.com/go/compute/metadata"
	"github.com/benelferink/nft-market/backend/internal/capacity"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/store"
)

func main() {
	if err := run(); err != nil {
		slog.Error("capacity controller stopped", "reason", err.Error())
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) > 1 {
		if os.Args[1] == "publish-evidence" {
			return publish(os.Args[2:])
		}
		return errors.New("supported commands are the private server and publish-evidence")
	}
	c, err := config.LoadForWorkload("controller")
	if err != nil {
		return err
	}
	h, err := capacity.LoadHTTPConfig()
	if err != nil {
		return err
	}
	if c.Runtime.Platform != config.RuntimeCloudRun || c.Runtime.Mode != config.DatabaseCloudSQL || c.Runtime.RoleBudget == nil || c.Runtime.InstanceConnectionName != h.Target.SQLConnectionName || c.DatabaseMaxConnections != 2 {
		return errors.New("capacity controller requires the reviewed Cloud Run/private SQL profile")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer cancel()
	startup, stop := context.WithTimeout(ctx, c.Runtime.StartupTimeout)
	defer stop()
	// ADC and platform IAM are not replaced by caller-provided identity headers.
	email, err := metadata.EmailWithContext(startup, "default")
	if err != nil || email != h.ControllerIdentity {
		return errors.New("capacity runtime identity differs")
	}
	project, err := metadata.ProjectIDWithContext(startup)
	if err != nil || project != h.Target.Project {
		return errors.New("capacity runtime project differs")
	}
	db, err := store.Open(startup, c)
	if err != nil {
		return err
	}
	defer func() {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), time.Second)
		defer closeCancel()
		_ = db.CloseContext(closeCtx)
	}()
	p, err := capacity.NewGooglePlatform(startup, db.Pool, h.ControllerIdentity, h.AllowMutations)
	if err != nil {
		return err
	}
	controller := &capacity.Controller{Target: h.Target, Journal: capacity.Journal{Pool: db.Pool}, Platform: p, AllowMutations: h.AllowMutations, BudgetCheck: capacity.SQLBudgetCheck(db, *c.Runtime.RoleBudget, h.Target)}
	server := &http.Server{Addr: c.Listen, Handler: capacity.Handler{Controller: controller, Config: h}, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 50 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 32 * 1024}
	errCh := make(chan error, 1)
	go func() { errCh <- server.ListenAndServe() }()
	select {
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			return errors.New("capacity listener failed")
		}
		return nil
	case <-ctx.Done():
		server.SetKeepAlivesEnabled(false)
		drain, drainCancel := context.WithTimeout(context.Background(), c.Runtime.DrainTimeout)
		defer drainCancel()
		if err = server.Shutdown(drain); err != nil {
			_ = server.Close()
			return errors.New("capacity shutdown drain exceeded")
		}
		return nil
	}
}

func publish(args []string) error {
	flags := flag.NewFlagSet("publish-evidence", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	path := flags.String("file", "", "reviewed evidence artifact")
	if err := flags.Parse(args); err != nil || *path == "" || flags.NArg() != 0 {
		return errors.New("publish-evidence requires --file with one reviewed artifact")
	}
	target, err := capacity.LoadTarget()
	if err != nil {
		return err
	}
	f, err := os.Open(*path)
	if err != nil {
		return errors.New("evidence artifact unavailable")
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 1024*1024+1))
	if err != nil || len(b) > 1024*1024 {
		return errors.New("evidence artifact exceeds bound")
	}
	p, err := capacity.ParsePublication(b, target, time.Now().UTC())
	if err != nil {
		return err
	}
	// A separate schema-owner/migration login is mandatory. This route grants
	// nothing to the HTTP service's controller identity and cannot arm it.
	c, err := config.LoadForWorkload("migration")
	if err != nil {
		return err
	}
	if c.Runtime.Mode != config.DatabaseCloudSQL || c.Runtime.InstanceConnectionName != target.SQLConnectionName || c.DatabaseMaxConnections != 1 {
		return errors.New("evidence publication requires the reviewed schema-owner connector profile")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db, err := store.Open(ctx, c)
	if err != nil {
		return err
	}
	defer db.Close()
	version, err := (capacity.Journal{Pool: db.Pool}).Publish(ctx, p)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"targetHash": target.Fingerprint(), "version": version, "activationChanged": false})
}
