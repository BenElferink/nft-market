package config

import (
	"errors"
	"os"
	"strconv"
	"time"
)

const (
	RuntimeRender     = "render"
	DatabaseRenderTLS = "render-private-tls"
)

type DatabaseRuntime struct {
	Platform       string
	Workload       string
	Mode           string
	StartupTimeout time.Duration
	DrainTimeout   time.Duration
}

func RuntimeWorkload(command string) string {
	return map[string]string{"api": "api", "broker": "worker", "fee-authorizer": "authorizer", "admin": "console", "baseline": "migration", "backup": "backup", "operator": "operator", "console-password-hash": "operator"}[command]
}

func LoadForWorkload(command string) (Config, error) {
	c, err := load(command)
	if err != nil {
		return c, err
	}
	err = c.ConfigureRuntime(command)
	return c, err
}

// The broker observer may request a smaller fixed pool. Every pool remains
// within its workload's reviewed allocation, including deployment overlap.
func (c *Config) ConfigureRuntime(command string, poolOverride ...int32) error {
	r := DatabaseRuntime{Platform: os.Getenv("RUNTIME_PLATFORM"), Workload: RuntimeWorkload(command), Mode: os.Getenv("DATABASE_CONNECTION_MODE"), StartupTimeout: 20 * time.Second, DrainTimeout: 35 * time.Second}
	if r.Platform != RuntimeRender || r.Mode != DatabaseRenderTLS || r.Workload == "" {
		return errors.New("explicit Render workload and private database TLS are required")
	}
	if err := c.validateRenderWorkload(command); err != nil {
		return err
	}
	if r.Workload == "console" {
		r.DrainTimeout = 10 * time.Second
	}
	for _, v := range []struct {
		name   string
		target *time.Duration
		max    int
	}{{"RUNTIME_STARTUP_TIMEOUT_SECONDS", &r.StartupTimeout, 120}, {"HTTP_DRAIN_TIMEOUT_SECONDS", &r.DrainTimeout, 35}} {
		if raw := os.Getenv(v.name); raw != "" {
			n, e := strconv.Atoi(raw)
			if e != nil || n < 1 || n > v.max {
				return errors.New("runtime timeout exceeds its bound")
			}
			*v.target = time.Duration(n) * time.Second
		}
	}
	maximum := map[string]int32{"api": 2, "authorizer": 2, "console": 2, "worker": 4, "migration": 1, "backup": 1, "operator": 1}[r.Workload]
	limit := maximum
	if r.Workload == "worker" {
		var err error
		limit, err = WorkerDatabasePoolLimit()
		if err != nil {
			return err
		}
	}
	if raw := os.Getenv("DATABASE_MAX_CONNECTIONS"); raw != "" {
		n, e := strconv.ParseInt(raw, 10, 32)
		if e != nil || n < 1 || n > int64(maximum) || (r.Workload == "worker" && n < 2) {
			return errors.New("database pool exceeds workload allocation")
		}
		if r.Workload == "worker" && os.Getenv("WORKER_DATABASE_MAX_CONNECTIONS") != "" && int32(n) != limit {
			return errors.New("worker database pool settings conflict")
		}
		limit = int32(n)
	}
	if len(poolOverride) > 1 {
		return errors.New("one fixed pool override is supported")
	}
	if len(poolOverride) == 1 {
		if poolOverride[0] < 1 || poolOverride[0] > maximum {
			return errors.New("fixed pool exceeds workload allocation")
		}
		limit = poolOverride[0]
	}
	listen, err := loadListen(":8080")
	if err != nil {
		return err
	}
	c.Listen = listen
	c.Runtime = r
	c.DatabaseMaxConnections = limit
	return nil
}
