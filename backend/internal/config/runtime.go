package config

import (
	"errors"
	"os"
	"strconv"
	"time"
)

const (
	RuntimeLegacy       = "legacy"
	RuntimeCloudRun     = "cloud-run"
	DatabaseVerifiedTLS = "verified-tls"
	DatabaseCloudSQL    = "cloud-sql-connector"
)

type DatabaseRuntime struct {
	Platform               string
	Workload               string
	Mode                   string
	InstanceConnectionName string
	RoleBudget             *DatabaseRoleBudget
	StartupTimeout         time.Duration
	DrainTimeout           time.Duration
}

func RuntimeWorkload(command string) string {
	switch command {
	case "api":
		return "api"
	case "fee-authorizer", "authorizer":
		return "authorizer"
	case "worker", "chain-indexer", "market-indexer":
		return "worker"
	case "admin", "console":
		return "console"
	case "admin-collector", "collector":
		return "collector"
	case "capacity-controller", "controller":
		return "controller"
	case "migrate", "console-grants", "migration":
		return "migration"
	default:
		return "operator"
	}
}

func LoadForWorkload(command string) (Config, error) {
	c, err := Load()
	if err != nil {
		return c, err
	}
	err = c.ConfigureRuntime(command)
	return c, err
}

// An optional fixed override is only used by the continuous worker's separate
// collector-role pool. It remains subject to the same immutable role budget.
func (c *Config) ConfigureRuntime(command string, poolOverride ...int32) error {
	r := DatabaseRuntime{Platform: env("RUNTIME_PLATFORM", RuntimeLegacy), Workload: RuntimeWorkload(command), Mode: env("DATABASE_CONNECTION_MODE", DatabaseVerifiedTLS), InstanceConnectionName: os.Getenv("CLOUD_SQL_INSTANCE_CONNECTION_NAME"), StartupTimeout: 20 * time.Second, DrainTimeout: 35 * time.Second}
	if r.Workload == "console" {
		r.DrainTimeout = 10 * time.Second
	}
	if r.Platform != RuntimeLegacy && r.Platform != RuntimeCloudRun {
		return errors.New("invalid RUNTIME_PLATFORM")
	}
	if os.Getenv("K_SERVICE") != "" && r.Platform != RuntimeCloudRun {
		return errors.New("Cloud Run service requires its explicit runtime platform")
	}
	if r.Mode != DatabaseVerifiedTLS && r.Mode != DatabaseCloudSQL {
		return errors.New("invalid DATABASE_CONNECTION_MODE")
	}
	if r.Platform == RuntimeCloudRun {
		r.DrainTimeout = 7 * time.Second
		if r.Mode != DatabaseCloudSQL {
			return errors.New("Cloud Run runtime requires the authenticated Cloud SQL connector")
		}
		if (r.Workload == "api" || r.Workload == "console" || r.Workload == "authorizer") && os.Getenv("PORT") == "" {
			return errors.New("Cloud Run HTTP service requires PORT")
		}
	}
	if r.Mode == DatabaseCloudSQL {
		if !ValidInstanceConnectionName(r.InstanceConnectionName) {
			return errors.New("invalid CLOUD_SQL_INSTANCE_CONNECTION_NAME")
		}
		if c.DatabaseCA != "" || c.DatabaseServerName != "" {
			return errors.New("Cloud SQL connector and verified TLS settings must remain separate")
		}
		budget, err := ParseDatabaseRoleBudget(os.Getenv("DATABASE_ROLE_BUDGET_JSON"))
		if err != nil {
			return err
		}
		if budget.InstanceConnectionName != r.InstanceConnectionName {
			return errors.New("Cloud SQL target differs from reviewed role budget")
		}
		r.RoleBudget = &budget
	} else if r.InstanceConnectionName != "" || os.Getenv("DATABASE_ROLE_BUDGET_JSON") != "" {
		return errors.New("Cloud SQL target/budget requires explicit connector mode")
	}
	if raw := os.Getenv("RUNTIME_STARTUP_TIMEOUT_SECONDS"); raw != "" {
		n, e := strconv.Atoi(raw)
		if e != nil || n < 1 || n > 120 {
			return errors.New("startup timeout must be between 1 and 120 seconds")
		}
		r.StartupTimeout = time.Duration(n) * time.Second
	}
	if raw := os.Getenv("HTTP_DRAIN_TIMEOUT_SECONDS"); raw != "" {
		n, e := strconv.Atoi(raw)
		max := 35
		if r.Platform == RuntimeCloudRun {
			max = 8
		}
		if e != nil || n < 1 || n > max {
			return errors.New("HTTP drain timeout exceeds the runtime shutdown bound")
		}
		r.DrainTimeout = time.Duration(n) * time.Second
	}
	limit := int32(2)
	switch r.Workload {
	case "worker":
		var err error
		limit, err = WorkerDatabasePoolLimit()
		if err != nil {
			return err
		}
	case "migration", "operator":
		limit = 1
	}
	raw := os.Getenv("DATABASE_MAX_CONNECTIONS")
	if raw != "" {
		n, e := strconv.ParseInt(raw, 10, 32)
		if e != nil || n < 1 || n > 8 {
			return errors.New("DATABASE_MAX_CONNECTIONS must be between 1 and 8")
		}
		if r.Workload == "worker" && (n < 2 || n > 4) {
			return errors.New("worker database pool must contain between 2 and 4 connections")
		}
		if r.Workload == "worker" && os.Getenv("WORKER_DATABASE_MAX_CONNECTIONS") != "" && int32(n) != limit {
			return errors.New("worker and generic database pool limits conflict")
		}
		limit = int32(n)
	}
	if len(poolOverride) > 1 {
		return errors.New("one fixed secondary database pool limit is supported")
	}
	if len(poolOverride) == 1 {
		if poolOverride[0] < 1 || poolOverride[0] > 8 {
			return errors.New("fixed database pool limit is invalid")
		}
		limit = poolOverride[0]
	} else if r.Platform == RuntimeCloudRun && (r.Workload == "console" || r.Workload == "collector" || r.Workload == "controller") && raw == "" {
		return errors.New("console, collector and controller require explicit DATABASE_MAX_CONNECTIONS")
	}
	listen, err := loadListen(":8080")
	if err != nil {
		return err
	}
	c.Listen = listen
	c.Runtime = r
	c.DatabaseMaxConnections = limit
	if r.RoleBudget != nil {
		_, err = r.RoleBudget.ForWorkload(r.Workload, limit)
		if err != nil {
			return err
		}
	}
	return nil
}
