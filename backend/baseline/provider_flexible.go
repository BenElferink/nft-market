package baseline

import (
	"context"
	_ "embed"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// ProviderFlexibleOgmiosUpgrade adds the paid-plan Ogmios admission routine
// (#365). It is additive like the collection trait facets: one new function, no
// operations.forward_upgrades receipt (every released image refuses an unknown
// receipt) and no change to any existing routine (released images verify their
// exact bodies). Images that run the Free plan never call it; a broker started
// with PROVIDER_PLAN=flexible refuses to start without it.
const ProviderFlexibleOgmiosUpgrade = "provider-flexible-ogmios-v1"

const flexibleOgmiosFunction = "operations.provider_ogmios_flexible_admit(text,text,text,text,smallint,smallint,text,smallint,bigint,integer,integer)"

//go:embed upgrades/provider-flexible-ogmios-v1.sql
var providerFlexibleOgmiosSQL string

// VerifyProviderFlexibleOgmios is read-only and works under the broker role:
// the exact reviewed body, attributes, argument contract, owner and EXECUTE
// grants (owner and the broker only).
func VerifyProviderFlexibleOgmios(ctx context.Context, q Querier) error {
	names := []string{"p_action", "p_network", "p_provider", "p_port", "p_slots", "p_slot", "p_owner", "p_class", "p_token", "p_hold_ms", "p_grace_ms",
		"allowed", "slot", "token", "usable_ms", "retry_after_ms"}
	modes := make([]string, len(names))
	for i := range modes {
		modes[i] = "t"
		if i < 11 {
			modes[i] = "i"
		}
	}
	var safe bool
	err := q.QueryRow(ctx, `SELECT coalesce((SELECT p.prosrc=$2 AND p.prosecdef AND p.provolatile='v'
 AND NOT p.proisstrict AND NOT p.proleakproof AND p.proparallel='u' AND p.proretset
 AND p.proargnames=$3::text[] AND p.proargmodes::text[]=$4::text[]
 AND p.prorettype='record'::regtype AND p.pronargdefaults=0
 AND pg_catalog.pg_get_function_result(p.oid)='TABLE(allowed boolean, slot smallint, token bigint, usable_ms integer, retry_after_ms integer)'
 AND l.lanname='plpgsql' AND p.proowner=(SELECT datdba FROM pg_catalog.pg_database WHERE datname=current_database())
 AND p.proconfig=ARRAY['search_path=pg_catalog, catalogue, application, operations, authorizer, console_auth, console_observe, pg_temp']
 AND pg_catalog.has_function_privilege('aggro_render_broker',p.oid,'EXECUTE')
 AND NOT EXISTS(SELECT FROM pg_catalog.aclexplode(coalesce(p.proacl,pg_catalog.acldefault('f',p.proowner))) a
 WHERE a.grantee NOT IN(p.proowner,'aggro_render_broker'::regrole) OR a.privilege_type<>'EXECUTE'
 OR (a.grantee='aggro_render_broker'::regrole AND a.is_grantable))
 FROM pg_catalog.pg_proc p JOIN pg_catalog.pg_language l ON l.oid=p.prolang WHERE p.oid=pg_catalog.to_regprocedure($1)),false)`,
		flexibleOgmiosFunction, recoveryBody(providerFlexibleOgmiosSQL), names, modes).Scan(&safe)
	if err != nil || !safe {
		return errors.New("required flexible Ogmios admission routine unavailable or differs")
	}
	return nil
}

// ApplyProviderFlexibleOgmios creates the routine in one short owner
// transaction. It never replaces or repairs a differing routine.
func ApplyProviderFlexibleOgmios(ctx context.Context, conn *pgx.Conn) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tx, err := conn.Begin(ctx)
	if err != nil {
		return false, refusalOf(err)
	}
	defer rollbackQuietly(tx)
	if err = forwardPrelude(ctx, tx); err != nil {
		return false, refusalOf(err)
	}
	if err = VerifyForwardUpgrade(ctx, tx); err != nil {
		return false, &Refusal{"receipt-mismatch"}
	}
	applied, err := applyProviderFlexibleOgmiosTx(ctx, tx)
	if err != nil {
		return false, refusalOf(err)
	}
	if err = tx.Commit(ctx); err != nil {
		return false, refusalOf(err)
	}
	return applied, nil
}

// applyProviderFlexibleOgmiosTx assumes forwardPrelude ran in tx.
func applyProviderFlexibleOgmiosTx(ctx context.Context, tx pgx.Tx) (bool, error) {
	var present bool
	if err := tx.QueryRow(ctx, `SELECT pg_catalog.to_regprocedure($1) IS NOT NULL`, flexibleOgmiosFunction).Scan(&present); err != nil {
		return false, err
	}
	if !present {
		if _, err := tx.Exec(ctx, providerFlexibleOgmiosSQL); err != nil {
			return false, err
		}
	}
	if err := VerifyProviderFlexibleOgmios(ctx, tx); err != nil {
		return false, &Refusal{"post-state-mismatch"}
	}
	return !present, nil
}
