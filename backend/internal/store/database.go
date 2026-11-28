package store

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/benelferink/nft-market/backend/baseline"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Admission steps beyond baseline's checks. Together with baseline's Step*
// constants they are the complete, fixed vocabulary of AdmissionError.Step.
const (
	StepAuth          = "auth"            // SQLSTATE 28P01 or 28000
	StepRoleConnLimit = "role-conn-limit" // SQLSTATE 53300 (role or server connection cap)
	StepConnect       = "connect"         // any other failure to open or use the connection
	StepTimeout       = baseline.StepTimeout
	StepOwner         = "owner"
)

// AdmissionError is a database startup or admission refusal that names only the
// step that failed. Step is always one of the fixed words above or baseline's
// Step* constants; the error never carries a host, user, role, SQLSTATE text or
// driver message, so it is safe to log verbatim.
type AdmissionError struct{ Step string }

func (e *AdmissionError) Error() string { return "database admission failed: step=" + e.Step }

// admissionFailure maps an error from the first use of a new pool connection to
// its step. A baseline step wins; otherwise only the SQLSTATE of a server error
// and the deadline are read, never the message.
func admissionFailure(err error) *AdmissionError {
	var already *AdmissionError
	if errors.As(err, &already) {
		return already
	}
	var step *baseline.StepError
	if errors.As(err, &step) {
		return &AdmissionError{Step: step.Step}
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		switch pg.Code {
		case "28P01", "28000":
			return &AdmissionError{Step: StepAuth}
		case "53300":
			return &AdmissionError{Step: StepRoleConnLimit}
		}
		return &AdmissionError{Step: StepConnect}
	}
	var network net.Error
	if errors.Is(err, context.DeadlineExceeded) || pgconn.Timeout(err) || (errors.As(err, &network) && network.Timeout()) {
		return &AdmissionError{Step: StepTimeout}
	}
	return &AdmissionError{Step: StepConnect}
}

func databasePoolConfig(c config.Config) (*pgxpool.Config, error) {
	if c.Runtime.Platform != config.RuntimeRender || c.Runtime.Mode != config.DatabaseRenderTLS {
		return nil, errors.New("explicit Render private database TLS is required")
	}
	u, err := url.Parse(c.DatabaseURL)
	if err != nil || u.Opaque != "" || (u.Scheme != "postgresql" && u.Scheme != "postgres") || u.Host == "" || u.User == nil || u.User.Username() == "" || u.Path == "" || u.Path == "/" || u.Fragment != "" || strings.Contains(u.Host, ",") {
		return nil, errors.New("invalid database URL")
	}
	for key := range u.Query() {
		if key != "application_name" {
			return nil, errors.New("database URL may not override TLS identity or session policy")
		}
	}
	for _, key := range []string{"PGSERVICE", "PGSERVICEFILE", "PGOPTIONS", "CLOUD_SQL_INSTANCE_CONNECTION_NAME", "DATABASE_ROLE_BUDGET_JSON"} {
		if os.Getenv(key) != "" {
			return nil, errors.New("database target or session override is unsupported")
		}
	}
	pc, err := pgxpool.ParseConfig(c.DatabaseURL)
	if err != nil {
		return nil, errors.New("invalid database configuration")
	}
	if err = configureRenderDatabaseTLS(pc, c); err != nil {
		return nil, err
	}
	pc.MaxConns, err = c.DatabasePoolLimit()
	if err != nil {
		return nil, err
	}
	max := map[string]int32{"api": config.APIDatabaseMaxConnections, "worker": 4, "authorizer": 2, "backup": 1, "migration": 1, "operator": 1}[c.Runtime.Workload]
	if max == 0 || pc.MaxConns > max {
		return nil, errors.New("database pool exceeds workload allocation")
	}
	pc.MinConns = 0
	pc.MinIdleConns = 0
	pc.MaxConnLifetime = 30 * time.Minute
	pc.MaxConnLifetimeJitter = 5 * time.Minute
	pc.MaxConnIdleTime = 5 * time.Minute
	pc.ConnConfig.ConnectTimeout = 10 * time.Second
	pc.ConnConfig.RuntimeParams = map[string]string{"application_name": "aggro:" + c.Runtime.Workload, "search_path": baseline.SearchPath}
	return pc, nil
}
func Open(ctx context.Context, c config.Config) (*DB, error) {
	group := map[string]string{"api": "aggro_render_api", "worker": "aggro_render_broker", "authorizer": "aggro_render_authorizer", "backup": "aggro_render_backup"}[c.Runtime.Workload]
	if group == "" {
		return nil, errors.New("database pool requires a runtime workload identity")
	}
	return openPool(ctx, c, func(ctx context.Context, conn *pgx.Conn) error { return baseline.Verify(ctx, conn, group) })
}

// OpenOwnerOperator is an explicit temporary owner connection for reviewed
// maintenance commands. Runtime Open never admits owner credentials.
func OpenOwnerOperator(ctx context.Context, c config.Config) (*DB, error) {
	if c.Runtime.Workload != "operator" || c.DatabaseMaxConnections != 1 {
		return nil, errors.New("owner operator requires its explicit single-connection workload")
	}
	pc, err := databasePoolConfig(c)
	if err != nil {
		return nil, err
	}
	return StartOwnerPool(ctx, c, pc, true)
}

// StartOwnerPool opens the owner pool from a validated pool configuration. With
// identity=false only the owner and PG18 checks run (empty restore targets).
func StartOwnerPool(ctx context.Context, c config.Config, pc *pgxpool.Config, identity bool) (*DB, error) {
	if identity {
		return startPool(ctx, c, pc, verifyOwnerOperator)
	}
	return startPool(ctx, c, pc, verifyOwnerBootstrap)
}

// OpenOwnerBootstrap is OpenOwnerOperator without the baseline identity check,
// for the single fixed command that prepares an EMPTY restore target (which has
// no operations.database_identity yet). It still requires the actual PG18 owner.
func OpenOwnerBootstrap(ctx context.Context, c config.Config) (*DB, error) {
	if c.Runtime.Workload != "operator" || c.DatabaseMaxConnections != 1 {
		return nil, errors.New("owner operator requires its explicit single-connection workload")
	}
	pc, err := databasePoolConfig(c)
	if err != nil {
		return nil, err
	}
	return StartOwnerPool(ctx, c, pc, false)
}

func verifyOwnerOperator(ctx context.Context, conn *pgx.Conn) error {
	if err := verifyOwnerBootstrap(ctx, conn); err != nil {
		return err
	}
	return baseline.VerifyIdentity(ctx, conn)
}

func verifyOwnerBootstrap(ctx context.Context, conn *pgx.Conn) error {
	var safe bool
	err := conn.QueryRow(ctx, `SELECT current_user=session_user AND pg_get_userbyid(datdba)=current_user AND current_setting('server_version_num')::integer BETWEEN 180000 AND 189999 FROM pg_database WHERE datname=current_database()`).Scan(&safe)
	if err != nil || !safe {
		if err != nil && admissionFailure(err).Step == StepTimeout {
			return &AdmissionError{Step: StepTimeout}
		}
		return &AdmissionError{Step: StepOwner}
	}
	for _, group := range baseline.Groups {
		if conn.Config().User == group || conn.Config().User == group+"_login" {
			return &AdmissionError{Step: StepOwner}
		}
	}
	return nil
}

func openPool(ctx context.Context, c config.Config, verify func(context.Context, *pgx.Conn) error) (*DB, error) {
	pc, err := databasePoolConfig(c)
	if err != nil {
		return nil, err
	}
	return startPool(ctx, c, pc, verify)
}

func startPool(ctx context.Context, c config.Config, pc *pgxpool.Config, verify func(context.Context, *pgx.Conn) error) (*DB, error) {
	startup := c.Runtime.StartupTimeout
	if startup == 0 {
		startup = 20 * time.Second
	}
	if startup < time.Second || startup > 120*time.Second {
		return nil, errors.New("invalid database startup bound")
	}
	ctx, cancel := context.WithTimeout(ctx, startup)
	defer cancel()
	pc.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return verify(ctx, conn)
	}
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		return nil, errors.New("database pool is unavailable")
	}
	db := &DB{Pool: pool}
	if err = pool.Ping(ctx); err != nil {
		db.Close()
		return nil, admissionFailure(err)
	}
	if c.Runtime.Workload == "api" && pc.MaxConns > config.APIDatabaseDefaultConnections {
		// Two instances and two overlapping revisions share the API login's cap.
		var limit int32
		if err = pool.QueryRow(ctx, `SELECT rolconnlimit FROM pg_catalog.pg_roles WHERE rolname=current_user`).Scan(&limit); err != nil || limit < 4*pc.MaxConns {
			db.Close()
			return nil, errors.New("API database pool exceeds its login cap; run raise-api-login-capacity-v1 first")
		}
	}
	if c.Runtime.Workload == "worker" {
		// One extra connection, outside the shared pool, for lease renewal. The
		// broker login cap (10) covers two overlapping revisions of 4+1.
		lc := pc.Copy()
		lc.MaxConns, lc.MinConns = 1, 1
		// Server-side bounds below the 10s renewal attempt timeout: a slow
		// statement fails on its own instead of killing the only connection.
		params := map[string]string{}
		for k, v := range lc.ConnConfig.RuntimeParams {
			params[k] = v
		}
		params["application_name"] = "aggro:worker-lease"
		params["lock_timeout"] = "5s"
		params["statement_timeout"] = "8s"
		lc.ConnConfig.RuntimeParams = params
		lease, err := pgxpool.NewWithConfig(ctx, lc)
		if err != nil {
			db.Close()
			return nil, errors.New("database lease pool is unavailable")
		}
		db.LeasePool = lease
		if err = lease.Ping(ctx); err != nil {
			db.Close()
			return nil, fmt.Errorf("database lease connection unavailable: %w", admissionFailure(err))
		}
		// Operators confirm from this line that source-lease renewal and Ogmios
		// admission have their own connection (#334).
		slog.Info("database reserved connection ready", "workload", c.Runtime.Workload, "uses", "source-lease,ogmios-admission", "shared_pool_max", pc.MaxConns)
	}
	return db, nil
}
func (db *DB) Close() {
	db.closeOnce.Do(func() {
		if db.LeasePool != nil {
			db.LeasePool.Close()
		}
		if db.Pool != nil {
			db.Pool.Close()
		}
	})
}
func (db *DB) CloseContext(ctx context.Context) error {
	done := make(chan struct{})
	go func() { db.Close(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
