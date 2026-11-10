package indexer

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/benelferink/nft-market/backend/internal/cardano"
	"github.com/benelferink/nft-market/backend/internal/queue"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
)

// Script identity is immutable. These are display facts, not proof of key
// possession or permission to mint. No chain cursor or completeness gate moves.
func policyStatus(policy, wire, network string, now time.Time) store.Document {
	expiry, err := cardano.NativePolicyExpiry(policy, wire)
	if err != nil {
		return nil
	}
	d := store.Document{"policyLocked": false, "policyCheckedAt": now.UTC().Format(time.RFC3339)}
	if expiry == nil {
		return d
	}
	if *expiry == 0 {
		d["policyLocked"] = true
		return d
	}
	var anchor, slot int64
	switch network {
	case "mainnet":
		anchor, slot = 1596059091, 4492800
	case "preprod":
		anchor, slot = 1655769600, 86400
	case "preview":
		anchor = 1666656000
	default:
		return nil
	}
	// RFC3339 timestamps and public JSON dates must remain representable.
	if *expiry > uint64(253402300799-anchor+slot) {
		return nil
	}
	seconds := anchor + int64(*expiry) - slot
	if network == "mainnet" && *expiry < 4492800 {
		seconds = 1506203091 + int64(*expiry)*20
	}
	when := time.Unix(seconds, 0).UTC()
	d["policyExpiresAt"] = when.Format(time.RFC3339)
	d["policyExpiryUnix"] = when.Unix()
	d["policyLocked"] = !now.Before(when)
	return d
}

func savePolicyStatus(ctx context.Context, tx pgx.Tx, policy string, status store.Document) error {
	if status == nil {
		return nil
	}
	_, err := tx.Exec(ctx, `UPDATE collections SET policy_locked=$2,body=(body-ARRAY['policyExpiresAt','policyExpiryUnix'])||$3::jsonb WHERE chain='cardano' AND policy_id=$1`, policy, status["policyLocked"], store.JSON(status))
	return err
}

// Koios supplies JSON for timelocks. Re-encoding is acceptable only when the
// resulting original-preimage hash actually matches the requested policy. A
// different CBOR encoding stays unknown instead of trusting the supplied ID.
func koiosPolicyCBOR(value any, depth int, remaining *int) (any, error) {
	*remaining--
	bad := errors.New("unsupported native policy JSON")
	if depth > 24 || *remaining < 0 {
		return nil, bad
	}
	d := mapOf(value)
	switch store.String(d, "type") {
	case "sig":
		key := store.String(d, "keyHash")
		if !cardano.Policy.MatchString(key) {
			return nil, bad
		}
		b, _ := hex.DecodeString(key)
		return []any{0, b}, nil
	case "before", "after":
		slot, valid := nativeSlot(d["slot"])
		if !valid {
			return nil, bad
		}
		kind := 5
		if store.String(d, "type") == "after" {
			kind = 4
		}
		return []any{kind, slot}, nil
	case "all", "any", "atLeast":
		rows, ok := d["scripts"].([]any)
		if !ok {
			return nil, bad
		}
		children := make([]any, 0, len(rows))
		for _, row := range rows {
			child, err := koiosPolicyCBOR(row, depth+1, remaining)
			if err != nil {
				return nil, err
			}
			children = append(children, child)
		}
		switch store.String(d, "type") {
		case "all":
			return []any{1, children}, nil
		case "any":
			return []any{2, children}, nil
		default:
			n, valid := strictInteger(d["required"])
			if !valid {
				return nil, bad
			}
			return []any{3, n, children}, nil
		}
	default:
		return nil, bad
	}
}

func (e *Engine) fetchPolicyStatuses(ctx context.Context, policies []string) (map[string]store.Document, error) {
	if len(policies) == 0 || len(policies) > 16 || e.Provider.Config.KoiosURL == "" {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var rows []store.Document
	err := e.Provider.Request(ctx, "POST", strings.TrimRight(e.Provider.Config.KoiosURL, "/")+"/script_info", "", store.Document{"_script_hashes": policies}, &rows, 2000000)
	if err != nil {
		return nil, err
	}
	wanted := map[string]bool{}
	for _, policy := range policies {
		wanted[policy] = true
	}
	result := map[string]store.Document{}
	now := time.Now()
	for _, row := range rows {
		policy := strings.ToLower(store.String(row, "script_hash"))
		if !wanted[policy] {
			continue
		}
		budget := 512
		value, err := koiosPolicyCBOR(row["value"], 0, &budget)
		if err != nil {
			continue
		}
		wire, err := cardano.Encode(value)
		if err != nil {
			continue
		}
		if status := policyStatus(policy, hex.EncodeToString(wire), e.Provider.Config.Public.Network, now); status != nil {
			result[policy] = status
		}
	}
	return result, nil
}

// Finalization keeps its optional lookup for old jobs, but known immutable
// evidence is reused and unsupported/unavailable evidence never blocks coverage.
func (e *Engine) nativePolicyStatus(ctx context.Context, policy string) store.Document {
	var known bool
	if err := e.DB.Pool.QueryRow(ctx, `SELECT body ? 'policyCheckedAt' AND (policy_locked IS NOT NULL OR (body->>'policyCheckedAt')::timestamptz>now()-interval '1 day') FROM collections WHERE chain='cardano' AND policy_id=$1`, policy).Scan(&known); err != nil || known {
		return nil
	}
	statuses, err := e.fetchPolicyStatuses(ctx, []string{policy})
	if err != nil {
		return nil
	}
	return statuses[policy]
}

// A single durable chain refreshes at most 16 policies per request (under
// Koios's public 1 KB body limit), with a one-second gap between batches. Unknown
// results cool down for one day. Optional outages defer this same job, never
// create failure receipts or reset recovery generations. Native ingestion uses
// no extra provider calls.
func (e *Engine) enqueuePolicyStatuses(ctx context.Context, tx pgx.Tx, current string) error {
	if e.Provider.Config.KoiosURL == "" {
		return nil
	}
	// Shared with chainStart: no competing root can create a second batch chain.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(714903519)"); err != nil {
		return err
	}
	var pending, needed bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM indexer_jobs WHERE queue='chain-indexer-policy' AND payload->>'kind'='policy-status' AND finished_at IS NULL AND id::text<>$1) OR EXISTS(SELECT FROM queue_failures WHERE queue='chain-indexer-policy' AND payload->>'kind'='policy-status' AND resolved_at IS NULL),EXISTS(SELECT FROM collections WHERE chain='cardano' AND (NOT(body ? 'policyCheckedAt') OR (policy_locked IS NULL AND (body->>'policyCheckedAt')::timestamptz<now()-interval '1 day')))`, current).Scan(&pending, &needed); err != nil || pending || !needed {
		return err
	}
	_, err := queue.Enqueue(ctx, tx, "chain-indexer-policy", Work{Kind: "policy-status"}, fmt.Sprintf("policy-status:%s:%d", current, time.Now().UnixNano()), 1)
	return err
}

func (e *Engine) refreshPolicyStatuses(ctx context.Context, job *queue.Job) error {
	if e.Provider.Config.KoiosURL == "" {
		return e.Queue.Commit(ctx, job, func(pgx.Tx) error { return nil })
	}
	rows, err := e.DB.Pool.Query(ctx, `SELECT policy_id FROM collections WHERE chain='cardano' AND (NOT(body ? 'policyCheckedAt') OR (policy_locked IS NULL AND (body->>'policyCheckedAt')::timestamptz<now()-interval '1 day')) ORDER BY (COALESCE(nft_count,0)>0) DESC,policy_id LIMIT 16`)
	if err != nil {
		return err
	}
	policies := []string{}
	for rows.Next() {
		var p string
		if err = rows.Scan(&p); err != nil {
			rows.Close()
			return err
		}
		policies = append(policies, p)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	statuses, err := e.fetchPolicyStatuses(ctx, policies)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return e.Queue.DeferProvider(ctx, job, 5*time.Minute)
	}
	return e.Queue.Commit(ctx, job, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(714903519)"); err != nil {
			return err
		}
		for _, p := range policies {
			if status := statuses[p]; status != nil {
				if err := savePolicyStatus(ctx, tx, p, status); err != nil {
					return err
				}
			} else {
				// A concurrent native commit may have filled the evidence. Only
				// stamp this unsuccessful attempt and remove unverified legacy flags.
				// The guard preserves facts from a concurrent native commit.
				if _, err := tx.Exec(ctx, `UPDATE collections SET policy_locked=NULL,body=(body-ARRAY['policyLocked','policyExpiresAt','policyExpiryUnix'])||jsonb_build_object('policyCheckedAt',$2::text) WHERE chain='cardano' AND policy_id=$1 AND (policy_locked IS NULL OR NOT(body ? 'policyCheckedAt'))`, p, time.Now().UTC().Format(time.RFC3339)); err != nil {
					return err
				}
			}
		}
		return e.enqueuePolicyStatuses(ctx, tx, job.ID)
	})
}
