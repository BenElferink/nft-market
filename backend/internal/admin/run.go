package admin

import (
	"context"
	"errors"
	"fmt"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/store"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

func Run(ctx context.Context, command string) error {
	if command == "console-password-hash" {
		password, e := readPasswordInput(os.Stdin)
		if e != nil {
			return e
		}
		hash, e := HashPassword(password)
		if e != nil {
			return e
		}
		fmt.Println(hash)
		return nil
	}
	// Console startup never loads storefront, signing, Kupo, Blockfrost or media credentials.
	c := config.Config{DatabaseURL: os.Getenv("DATABASE_URL"), DatabaseCA: os.Getenv("DATABASE_SSL_CA_FILE"), DatabaseServerName: os.Getenv("DATABASE_SSL_SERVERNAME")}
	db, e := store.Open(ctx, c)
	if e != nil {
		return errors.New("console database connection is unavailable")
	}
	defer db.Close()
	if command == "console-grants" {
		_, e = db.Pool.Exec(ctx, `SELECT console_auth.reconcile_grants(); SELECT console_observe.reconcile_grants(); SELECT provider_admission_reconcile_grants();`)
		if e != nil {
			return errors.New("console privilege reconciliation failed")
		}
		return nil
	}
	if command == "admin-collector" {
		e := RunCollector(ctx, db)
		if errors.Is(e, context.Canceled) {
			return nil
		}
		return e
	}
	settings, e := LoadSettings()
	if e != nil {
		return e
	}
	assets := os.DirFS(settings.AssetDir)
	if e = ValidateAssets(assets); e != nil {
		return errors.New("console assets are unavailable; build the console image or set CONSOLE_ASSET_DIR")
	}
	service := NewServer(db, settings, assets)
	server := &http.Server{Addr: settings.Listen, Handler: service.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16384}
	done := make(chan error, 1)
	go func() { done <- server.ListenAndServe() }()
	select {
	case e = <-done:
		if errors.Is(e, http.ErrServerClosed) {
			return nil
		}
		return e
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return server.Shutdown(shutdown)
	}
}

func readPasswordInput(input io.Reader) (string, error) {
	body, e := io.ReadAll(io.LimitReader(input, 259))
	if e != nil || len(body) > 258 {
		return "", errors.New("password input is unavailable or exceeds the bound")
	}
	password := strings.TrimSuffix(strings.TrimSuffix(string(body), "\n"), "\r")
	if len(password) < 24 || len(password) > 256 || strings.ContainsAny(password, "\r\n") {
		return "", errors.New("password input must be a single 24 to 256 byte line")
	}
	return password, nil
}
