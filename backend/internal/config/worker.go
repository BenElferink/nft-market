package config

import (
	"errors"
	"os"
	"strconv"
)

// WorkerDatabasePoolLimit reserves one shared pool for both engines and
// metrics. Source-lease renewal and Ogmios session admission use one further
// reserved connection outside this limit (store.DB.LeasePool), so a revision
// holds this limit plus one.
// Growing replicas must not multiply a per-engine pool.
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
	maximum := map[string]int32{"api": 2, "authorizer": 2, "worker": 4, "migration": 1, "operator": 1, "backup": 1}[c.Runtime.Workload]
	if maximum == 0 {
		return 0, errors.New("explicit database workload is required")
	}
	if c.DatabaseMaxConnections == 0 {
		return maximum, nil
	}
	if c.DatabaseMaxConnections < 1 || c.DatabaseMaxConnections > maximum {
		return 0, errors.New("database pool exceeds workload allocation")
	}
	return c.DatabaseMaxConnections, nil
}
