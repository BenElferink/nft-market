package config

import (
	"errors"
	"os"
	"strconv"
)

// WorkerDatabasePoolLimit reserves one shared pool for both engines, lease
// renewal and metrics. Growing replicas must not multiply a per-engine pool.
func WorkerDatabasePoolLimit() (int32, error) {
	raw := os.Getenv("WORKER_DATABASE_MAX_CONNECTIONS")
	if raw == "" {
		return 4, nil
	}
	n, err := strconv.ParseInt(raw, 10, 32)
	if err != nil || n < 2 || n > 4 {
		return 0, errors.New("WORKER_DATABASE_MAX_CONNECTIONS must be between 2 and 4")
	}
	return int32(n), nil
}

func (c Config) DatabasePoolLimit() (int32, error) {
	if c.DatabaseMaxConnections == 0 {
		switch c.Runtime.Workload {
		case "api", "authorizer", "console", "collector", "controller":
			return 2, nil
		case "worker":
			return 4, nil
		case "migration", "operator":
			return 1, nil
		}
		return 8, nil
	}
	if c.DatabaseMaxConnections < 1 || c.DatabaseMaxConnections > 8 {
		return 0, errors.New("database pool must contain between 1 and 8 connections")
	}
	return c.DatabaseMaxConnections, nil
}
