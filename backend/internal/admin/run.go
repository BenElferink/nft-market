package admin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/serverruntime"
	"github.com/benelferink/nft-market/backend/internal/store"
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
	if e := c.ConfigureRuntime(command); e != nil {
		return e
	}
	if command != "admin" {
		return errors.New("unsupported console command")
	}
	if e := validateRenderConsoleEnvironment(); e != nil {
		return e
	}
	db, e := store.Open(ctx, c)
	if e != nil {
		return errors.New("console database connection is unavailable")
	}
	closeDatabase := true
	defer func() {
		if closeDatabase {
			db.Close()
		}
	}()
	settings, e := LoadSettings()
	if e != nil {
		return e
	}
	settings.Listen = c.Listen
	assets := os.DirFS(settings.AssetDir)
	if e = ValidateAssets(assets); e != nil {
		return errors.New("console assets are unavailable; build the console image or set CONSOLE_ASSET_DIR")
	}
	service := NewServer(db, settings, assets)
	server := &http.Server{Addr: settings.Listen, Handler: service.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16384}
	closeDatabase = false
	return serverruntime.Run(ctx, server, serverruntime.Options{DrainTimeout: c.Runtime.DrainTimeout, Cleanup: db.CloseContext})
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
