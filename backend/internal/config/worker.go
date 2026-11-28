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

// The API pool defaults to two connections. DATABASE_MAX_CONNECTIONS may raise
// it to eight only once the API login's cap admits it (#373): the API refuses
// to start a pool larger than its login cap allows (store.Open).
const (
	APIDatabaseDefaultConnections = 2
	APIDatabaseMaxConnections     = 8
)

func (c Config) DatabasePoolLimit() (int32, error) {
	maximum := map[string]int32{"api": APIDatabaseMaxConnections, "authorizer": 2, "worker": 4, "migration": 1, "operator": 1, "backup": 1}[c.Runtime.Workload]
	if maximum == 0 {
		return 0, errors.New("explicit database workload is required")
	}
	if c.DatabaseMaxConnections == 0 {
		if c.Runtime.Workload == "api" {
			return APIDatabaseDefaultConnections, nil
		}
		return maximum, nil
	}
	if c.DatabaseMaxConnections < 1 || c.DatabaseMaxConnections > maximum {
		return 0, errors.New("database pool exceeds workload allocation")
	}
	return c.DatabaseMaxConnections, nil
}
