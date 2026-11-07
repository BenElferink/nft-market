package store

import (
	"context"
	"errors"
	"time"

	"github.com/benelferink/nft-market/backend/baseline"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/jackc/pgx/v5"
)

// BootstrapRender is an explicit one-shot owner operation, never pool startup.
// It shares the private TLS/DNS policy but intentionally cannot require the
// runtime baseline receipt before creating it. No owner pool is returned.
func BootstrapRender(ctx context.Context, c config.Config) error {
	if c.Runtime.Platform != config.RuntimeRender || c.Runtime.Mode != config.DatabaseRenderTLS || c.Runtime.Workload != "migration" {
		return errors.New("baseline bootstrap requires the explicit Render owner workload")
	}
	pc, err := databasePoolConfig(c)
	if err != nil {
		return err
	}
	conn, err := pgx.ConnectConfig(ctx, pc.ConnConfig)
	if err != nil {
		return errors.New("private Render owner connection unavailable")
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = conn.Close(closeCtx)
	}()
	return baseline.BootstrapFromFiles(ctx, conn)
}
