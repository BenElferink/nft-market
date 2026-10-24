package store

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"cloud.google.com/go/cloudsqlconn"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type databaseConnector interface {
	Dial(context.Context, string, ...cloudsqlconn.DialOption) (net.Conn, error)
	Close() error
}
type connectorFactory func(context.Context) (databaseConnector, error)

type DatabaseCapacityEvidence struct {
	ObservedAt           time.Time
	ActualMaxConnections int
	AllocatedConnections int
	ReservedConnections  int
}

func Open(ctx context.Context, c config.Config) (*DB, error) {
	return openDatabase(ctx, c, func(ctx context.Context) (databaseConnector, error) {
		return cloudsqlconn.NewDialer(ctx, cloudsqlconn.WithLazyRefresh(), cloudsqlconn.WithDefaultDialOptions(cloudsqlconn.WithPrivateIP()))
	})
}

func databasePoolConfig(c config.Config) (*pgxpool.Config, error) {
	if c.DatabaseURL == "" {
		return nil, errors.New("DATABASE_URL is required by the backend")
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
	if os.Getenv("PGSERVICE") != "" || os.Getenv("PGSERVICEFILE") != "" || os.Getenv("PGOPTIONS") != "" {
		return nil, errors.New("database service/session environment overrides are unsupported")
	}
	pc, err := pgxpool.ParseConfig(c.DatabaseURL)
	if err != nil {
		return nil, errors.New("invalid database configuration")
	}
	mode := c.Runtime.Mode
	if mode == "" {
		mode = config.DatabaseVerifiedTLS
	}
	if c.Runtime.Platform != "" && c.Runtime.Platform != config.RuntimeLegacy && c.Runtime.Platform != config.RuntimeCloudRun {
		return nil, errors.New("invalid runtime platform")
	}
	if c.Runtime.Platform == config.RuntimeCloudRun && mode != config.DatabaseCloudSQL {
		return nil, errors.New("Cloud Run requires its authenticated connector")
	}
	switch mode {
	case config.DatabaseCloudSQL:
		if u.Host != "cloudsql" || c.DatabaseCA != "" || c.DatabaseServerName != "" || !config.ValidInstanceConnectionName(c.Runtime.InstanceConnectionName) || c.Runtime.RoleBudget == nil {
			return nil, errors.New("Cloud SQL connector requires its exact target, cloudsql URL host and reviewed role budget")
		}
		if c.Runtime.RoleBudget.InstanceConnectionName != c.Runtime.InstanceConnectionName {
			return nil, errors.New("Cloud SQL target differs from reviewed role budget")
		}
		pc.ConnConfig.TLSConfig = nil // The mandatory connector supplies authenticated TLS1.3 independently of PostgreSQL.
		pc.ConnConfig.Fallbacks = nil
		pc.ConnConfig.LookupFunc = func(context.Context, string) ([]string, error) { return []string{"cloudsql"}, nil }
	case config.DatabaseVerifiedTLS:
		if c.Runtime.InstanceConnectionName != "" || c.Runtime.RoleBudget != nil {
			return nil, errors.New("verified TLS cannot use connector target/budget configuration")
		}
		if !config.Loopback(pc.ConnConfig.Host) {
			if c.DatabaseCA == "" || c.DatabaseServerName == "" {
				return nil, errors.New("database CA file and DNS identity are required")
			}
			ca, err := os.ReadFile(c.DatabaseCA)
			if err != nil {
				return nil, errors.New("database CA file is unavailable")
			}
			roots := x509.NewCertPool()
			if !roots.AppendCertsFromPEM(ca) {
				return nil, errors.New("invalid database CA")
			}
			pc.ConnConfig.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, ServerName: c.DatabaseServerName}
			pc.ConnConfig.Fallbacks = nil
		}
	default:
		return nil, errors.New("invalid database connection mode")
	}
	pc.MaxConns, err = c.DatabasePoolLimit()
	if err != nil {
		return nil, err
	}
	pc.MinConns = 0
	pc.MinIdleConns = 0
	pc.MaxConnLifetime = 30 * time.Minute
	pc.MaxConnLifetimeJitter = 5 * time.Minute
	pc.MaxConnIdleTime = 5 * time.Minute
	pc.ConnConfig.ConnectTimeout = 10 * time.Second
	pc.ConnConfig.RuntimeParams = map[string]string{"application_name": "aggro:" + c.Runtime.Workload}
	return pc, nil
}

func openDatabase(ctx context.Context, c config.Config, factory connectorFactory) (*DB, error) {
	pc, err := databasePoolConfig(c)
	if err != nil {
		return nil, err
	}
	startup := c.Runtime.StartupTimeout
	if startup == 0 {
		startup = 20 * time.Second
	}
	if startup < time.Second || startup > 120*time.Second {
		return nil, errors.New("invalid database startup bound")
	}
	startupCtx, cancel := context.WithTimeout(ctx, startup)
	defer cancel()
	db := &DB{}
	var freshBudget func(context.Context, *pgx.Conn) (DatabaseCapacityEvidence, error)
	if c.Runtime.Mode == config.DatabaseCloudSQL {
		budget := *c.Runtime.RoleBudget
		budget.Roles = append([]config.DatabaseRoleAllocation(nil), budget.Roles...)
		for i := range budget.Roles {
			budget.Roles[i].Workloads = append([]config.DatabaseWorkloadAllocation(nil), budget.Roles[i].Workloads...)
		}
		allocation, e := budget.ForWorkload(c.Runtime.Workload, pc.MaxConns)
		if e != nil {
			return nil, e
		}
		if pc.ConnConfig.User != allocation.Role {
			return nil, errors.New("database login role differs from the reviewed workload")
		}
		db.connector, err = createDatabaseConnector(startupCtx, factory)
		if err != nil {
			return nil, errors.New("authenticated Cloud SQL connector is unavailable")
		}
		instance := c.Runtime.InstanceConnectionName
		expected := net.JoinHostPort("cloudsql", strconv.Itoa(int(pc.ConnConfig.Port)))
		pc.ConnConfig.DialFunc = func(ctx context.Context, network, address string) (net.Conn, error) {
			if network != "tcp" || address != expected {
				return nil, errors.New("Cloud SQL connector refused a different target")
			}
			return db.connector.Dial(ctx, instance, cloudsqlconn.WithPrivateIP())
		}
		freshBudget = func(ctx context.Context, conn *pgx.Conn) (DatabaseCapacityEvidence, error) {
			return verifyDatabaseBudget(ctx, conn, budget, allocation.Role, pc.ConnConfig.Database)
		}
		pc.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
			op, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			evidence, err := freshBudget(op, conn)
			if err == nil {
				db.capacity.Store(&evidence)
			}
			return err
		}
	}
	pool, err := pgxpool.NewWithConfig(startupCtx, pc)
	if err != nil {
		if db.connector != nil {
			_ = db.connector.Close()
		}
		return nil, errors.New("database pool is unavailable")
	}
	db.Pool = pool
	if freshBudget != nil {
		db.verifyCapacity = func(ctx context.Context) (DatabaseCapacityEvidence, error) {
			op, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			conn, err := pool.Acquire(op)
			if err != nil {
				return DatabaseCapacityEvidence{}, errors.New("database capacity connection unavailable")
			}
			defer conn.Release()
			evidence, err := freshBudget(op, conn.Conn())
			if err == nil {
				db.capacity.Store(&evidence)
			}
			return evidence, err
		}
	}
	if err = pool.Ping(startupCtx); err != nil {
		db.Close()
		return nil, errors.New("database startup or reviewed connection budget is unavailable")
	}
	return db, nil
}

func verifyDatabaseBudget(ctx context.Context, conn *pgx.Conn, budget config.DatabaseRoleBudget, role, database string) (DatabaseCapacityEvidence, error) {
	var out DatabaseCapacityEvidence
	var actualDatabase, session, current string
	if err := conn.QueryRow(ctx, `SELECT current_setting('max_connections')::integer,current_database(),session_user,current_user`).Scan(&out.ActualMaxConnections, &actualDatabase, &session, &current); err != nil {
		return out, errors.New("database capacity observation unavailable")
	}
	if actualDatabase != database || session != role || current != role {
		return out, errors.New("database session identity differs from reviewed workload")
	}
	if err := budget.ValidateActualMaxConnections(out.ActualMaxConnections); err != nil {
		return out, err
	}
	names := make([]string, 0, len(budget.Roles))
	expected := map[string]int{}
	for _, allocation := range budget.Roles {
		names = append(names, allocation.Role)
		expected[allocation.Role] = allocation.ConnectionLimit
	}
	// Role attributes are not inherited, but SET ROLE can assume attributes of
	// a transitive membership. Cloud SQL's default cloudsqlsuperuser group and
	// PostgreSQL predefined groups also carry privileges beyond an app's scope.
	rows, err := conn.Query(ctx, `SELECT r.rolname,r.rolcanlogin,r.rolsuper,r.rolcreaterole,r.rolcreatedb,r.rolbypassrls,r.rolreplication,r.rolconnlimit,
 EXISTS (SELECT 1 FROM pg_catalog.pg_roles p WHERE p.oid<>r.oid
  AND (p.rolsuper OR p.rolcreaterole OR p.rolcreatedb OR p.rolbypassrls OR p.rolreplication
       OR p.rolname='cloudsqlsuperuser' OR left(p.rolname,3)='pg_' OR p.rolname=ANY($1::text[]))
  AND pg_catalog.pg_has_role(r.oid,p.oid,'MEMBER'))
 FROM pg_catalog.pg_roles r WHERE r.rolname=ANY($1::text[])`, names)
	if err != nil {
		return out, errors.New("database role cap observation unavailable")
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var name string
		var login, super, createRole, createDB, bypassRLS, replication, unsafeMembership bool
		var limit int
		if err := rows.Scan(&name, &login, &super, &createRole, &createDB, &bypassRLS, &replication, &limit, &unsafeMembership); err != nil {
			return out, errors.New("database role cap observation unavailable")
		}
		if !login || super || limit < 1 || limit != expected[name] || replication || ((name != "aggro_migrator" && name != "aggro_operator") && (createRole || createDB || bypassRLS || unsafeMembership)) {
			return out, errors.New("database login role cap differs from reviewed allocation")
		}
		count++
	}
	if rows.Err() != nil || count != len(expected) {
		return out, errors.New("reviewed database role is absent or unavailable")
	}
	out.ObservedAt = time.Now().UTC()
	out.ReservedConnections = budget.ReservedConnections
	out.AllocatedConnections = budget.TotalConnections() - budget.ReservedConnections
	return out, nil
}

func (db *DB) CapacityEvidence() (DatabaseCapacityEvidence, bool) {
	value := db.capacity.Load()
	if value == nil {
		return DatabaseCapacityEvidence{}, false
	}
	return *value, true
}

func (db *DB) Close() {
	db.closeOnce.Do(func() {
		if db.Pool != nil {
			db.Pool.Close()
		}
		if db.connector != nil {
			_ = db.connector.Close()
		}
	})
}

// CloseContext bounds a runtime's final resource join; cancellation is not a
// receipt that checked-out business work completed. Process exit closes peers.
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

// VerifyCapacity obtains a fresh bounded read for controller dispatch; cached
// startup evidence alone cannot authorize a later capacity operation.
func (db *DB) VerifyCapacity(ctx context.Context) (DatabaseCapacityEvidence, error) {
	if db.verifyCapacity == nil {
		return DatabaseCapacityEvidence{}, errors.New("reviewed database role budget is unavailable")
	}
	return db.verifyCapacity(ctx)
}

func createDatabaseConnector(ctx context.Context, factory connectorFactory) (databaseConnector, error) {
	type result struct {
		connector databaseConnector
		err       error
	}
	done := make(chan result)
	go func() {
		value, err := factory(ctx)
		select {
		case done <- result{value, err}:
		case <-ctx.Done():
			if value != nil {
				_ = value.Close()
			}
		}
	}()
	select {
	case value := <-done:
		if ctx.Err() != nil {
			if value.connector != nil {
				go func() { _ = value.connector.Close() }()
			}
			return nil, ctx.Err()
		}
		return value.connector, value.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
