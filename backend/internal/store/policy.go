package store

import "time"

// Arguments are fixed column expressions, never request input. Numeric Unix
// expiry is written only after verifying a native policy hash. Evaluating at
// read time keeps filters and detail responses correct without another mint.
func CollectionPolicyLockedSQL(body, locked string) string {
	return `(CASE WHEN jsonb_typeof(` + body + `->'policyExpiryUnix')='number' THEN (` + body + `->>'policyExpiryUnix')::numeric<=EXTRACT(EPOCH FROM statement_timestamp()) ELSE ` + locked + ` END)`
}

func collectionBodySQL(body, locked string) string {
	return `(` + body + `||CASE WHEN jsonb_typeof(` + body + `->'policyExpiryUnix')='number' THEN jsonb_build_object('policyLocked',` + CollectionPolicyLockedSQL(body, locked) + `) ELSE '{}'::jsonb END)`
}

// Home is a cached rollup with nested collection records. Its expiry facts are
// immutable, but its boolean must be refreshed even between rollup rebuilds.
func refreshHomePolicyLocks(value any, now time.Time) {
	switch v := value.(type) {
	case map[string]any:
		if _, collection := v["policyId"]; collection {
			if expiry, ok := v["policyExpiryUnix"].(float64); ok {
				v["policyLocked"] = float64(now.Unix()) >= expiry
			}
		}
		for _, child := range v {
			refreshHomePolicyLocks(child, now)
		}
	case []any:
		for _, child := range v {
			refreshHomePolicyLocks(child, now)
		}
	}
}
