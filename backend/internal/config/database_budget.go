package config

import (
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
)

type DatabaseRoleBudget struct {
	SchemaVersion          int    `json:"schemaVersion"`
	InstanceConnectionName string `json:"instanceConnectionName"`
	// A conservative reviewed minimum, not a claim about an unobserved target.
	MaxConnections      int                      `json:"maxConnections"`
	ReservedConnections int                      `json:"reservedConnections"`
	Roles               []DatabaseRoleAllocation `json:"roles"`
}
type DatabaseRoleAllocation struct {
	Role            string                       `json:"role"`
	ConnectionLimit int                          `json:"connectionLimit"`
	Workloads       []DatabaseWorkloadAllocation `json:"workloads"`
}
type DatabaseWorkloadAllocation struct {
	Name            string `json:"name"`
	PoolSize        int    `json:"poolSize"`
	MaxInstances    int    `json:"maxInstances"`
	RevisionOverlap int    `json:"revisionOverlap"`
}

var runtimeDatabaseRoles = map[string]string{
	"api": "aggro_api", "authorizer": "aggro_authorizer", "worker": "aggro_indexer",
	"console": "aggro_console_web", "collector": "aggro_console_collector",
	"controller": "aggro_capacity_controller", "migration": "aggro_migrator", "operator": "aggro_operator",
}

func ValidInstanceConnectionName(raw string) bool {
	return regexp.MustCompile(`^[a-z][a-z0-9-]{4,62}[a-z0-9]:[a-z][a-z0-9-]{1,39}:[a-z](?:[a-z0-9-]{0,96}[a-z0-9])?$`).MatchString(raw)
}

func ParseDatabaseRoleBudget(raw string) (DatabaseRoleBudget, error) {
	var budget DatabaseRoleBudget
	if len(raw) == 0 || len(raw) > 32768 {
		return budget, errors.New("bounded DATABASE_ROLE_BUDGET_JSON is required")
	}
	// Reject duplicate and case-folded/unknown keys before struct decoding so
	// Go and the deployment renderer cannot interpret the same manifest differently.
	keys := map[string]bool{"schemaVersion": true, "instanceConnectionName": true, "maxConnections": true, "reservedConnections": true, "roles": true, "role": true, "connectionLimit": true, "workloads": true, "name": true, "poolSize": true, "maxInstances": true, "revisionOverlap": true}
	var value func(*json.Decoder, int) error
	value = func(d *json.Decoder, depth int) error {
		if depth > 8 {
			return errors.New("role budget nesting exceeds bound")
		}
		token, err := d.Token()
		if err != nil {
			return err
		}
		delim, ok := token.(json.Delim)
		if !ok {
			return nil
		}
		switch delim {
		case '{':
			seen := map[string]bool{}
			for d.More() {
				key, e := d.Token()
				if e != nil {
					return e
				}
				name, ok := key.(string)
				if !ok || !keys[name] || seen[name] {
					return errors.New("invalid or duplicate role budget key")
				}
				seen[name] = true
				if e = value(d, depth+1); e != nil {
					return e
				}
			}
		case '[':
			for d.More() {
				if e := value(d, depth+1); e != nil {
					return e
				}
			}
		default:
			return errors.New("invalid role budget JSON")
		}
		_, err = d.Token()
		return err
	}
	scan := json.NewDecoder(strings.NewReader(raw))
	if value(scan, 0) != nil {
		return budget, errors.New("invalid role budget JSON")
	}
	if _, err := scan.Token(); err != io.EOF {
		return budget, errors.New("invalid role budget JSON")
	}
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&budget) != nil || d.Decode(new(any)) != io.EOF {
		return budget, errors.New("invalid role budget JSON")
	}
	if err := budget.Validate(); err != nil {
		return budget, err
	}
	return budget, nil
}

func (b DatabaseRoleBudget) Validate() error {
	if b.SchemaVersion != 1 || !ValidInstanceConnectionName(b.InstanceConnectionName) || b.MaxConnections < 10 || b.MaxConnections > 100000 || b.ReservedConnections < 1 || b.ReservedConnections > b.MaxConnections || len(b.Roles) != len(runtimeDatabaseRoles) {
		return errors.New("invalid reviewed database role budget")
	}
	seenRoles, seenWorkloads := map[string]bool{}, map[string]bool{}
	for _, r := range b.Roles {
		if seenRoles[r.Role] || r.ConnectionLimit < 1 || r.ConnectionLimit > 100000 || len(r.Workloads) < 1 || len(r.Workloads) > 8 {
			return errors.New("invalid database role allocation")
		}
		seenRoles[r.Role] = true
		allocated := 0
		for _, w := range r.Workloads {
			expected, ok := runtimeDatabaseRoles[w.Name]
			if !ok || seenWorkloads[w.Name] || expected != r.Role || w.PoolSize < 1 || w.PoolSize > 8 || w.MaxInstances < 1 || w.MaxInstances > 100 || w.RevisionOverlap < 1 || w.RevisionOverlap > 4 {
				return errors.New("invalid database workload allocation")
			}
			if w.Name != "migration" && w.Name != "operator" && w.RevisionOverlap < 2 {
				return errors.New("runtime role budget must include overlapping revisions")
			}
			if w.Name == "worker" && (w.PoolSize < 2 || w.PoolSize > 4) {
				return errors.New("worker role budget requires a pool between 2 and 4")
			}
			seenWorkloads[w.Name] = true
			allocated += w.PoolSize * w.MaxInstances * w.RevisionOverlap
		}
		if allocated > r.ConnectionLimit {
			return errors.New("database role cap cannot cover declared scale and revision overlap")
		}
	}
	if len(seenWorkloads) != len(runtimeDatabaseRoles) {
		return errors.New("database role budget must count every workload")
	}
	if b.TotalConnections() > b.MaxConnections*70/100 {
		return errors.New("reviewed database role budget exceeds 70 percent")
	}
	return nil
}
func (b DatabaseRoleBudget) TotalConnections() int {
	n := b.ReservedConnections
	for _, r := range b.Roles {
		n += r.ConnectionLimit
	}
	return n
}
func (b DatabaseRoleBudget) ValidateActualMaxConnections(actual int) error {
	if err := b.Validate(); err != nil {
		return err
	}
	if actual < b.MaxConnections || b.TotalConnections() > actual*70/100 {
		return errors.New("actual SQL capacity does not cover the reviewed role budget")
	}
	return nil
}
func (b DatabaseRoleBudget) ForWorkload(name string, pool int32) (DatabaseRoleAllocation, error) {
	if err := b.Validate(); err != nil {
		return DatabaseRoleAllocation{}, err
	}
	for _, r := range b.Roles {
		for _, w := range r.Workloads {
			if w.Name == name {
				if int(pool) != w.PoolSize {
					return r, errors.New("runtime pool differs from reviewed role budget")
				}
				return r, nil
			}
		}
	}
	return DatabaseRoleAllocation{}, errors.New("runtime workload is absent from reviewed role budget")
}
