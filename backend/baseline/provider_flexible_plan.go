package baseline

import (
	"context"
	_ "embed"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// ProviderFlexiblePlanUpgrade adds the paid-plan admission routines (#365): five
// concurrent Ogmios sessions without a recovery budget, and up to twenty Kupo
// and UTxO RPC requests per second in a window table of their own. It is
// additive like the collection trait facets: two functions and one table, no
// operations.forward_upgrades receipt (every released image refuses an unknown
// receipt) and no change to any existing object (released images verify the
// exact bodies of the Free routines). Images on the Free plan never call it; a
// broker started with PROVIDER_PLAN=flexible refuses to start without it.
const ProviderFlexiblePlanUpgrade = "provider-flexible-plan-v1"

const (
	flexibleOgmiosFunction  = "operations.provider_ogmios_flexible_admit(text,text,text,text,smallint,smallint,text,smallint,bigint,integer,integer)"
	flexibleRequestFunction = "operations.provider_request_reserve_flexible(text,text,text,smallint,integer)"
)

//go:embed upgrades/provider-flexible-plan-v1.sql
var providerFlexiblePlanSQL string

// functionBody returns the reviewed body of one named function in a multi-
// function artifact.
func functionBody(sql, qualified string) string {
	_, rest, ok := strings.Cut(sql, "CREATE FUNCTION "+qualified+"(")
	if !ok {
		panic("fixed function missing from artifact: " + qualified)
	}
	return recoveryBody(rest)
}

// VerifyProviderFlexiblePlan is read-only and works under the broker role: each
// routine's exact reviewed body, attributes, argument contract, owner and
// EXECUTE grants (owner and the broker only), and the window table's exact
// columns, owner and absence of any runtime privilege.
func VerifyProviderFlexiblePlan(ctx context.Context, q Querier) error {
	if err := verifyFlexibleFunction(ctx, q, flexibleOgmiosFunction, "operations.provider_ogmios_flexible_admit",
		[]string{"p_action", "p_network", "p_provider", "p_port", "p_slots", "p_slot", "p_owner", "p_class", "p_token", "p_hold_ms", "p_grace_ms"},
		[]string{"allowed", "slot", "token", "usable_ms", "retry_after_ms"},
		"TABLE(allowed boolean, slot smallint, token bigint, usable_ms integer, retry_after_ms integer)"); err != nil {
		return err
	}
	if err := verifyFlexibleFunction(ctx, q, flexibleRequestFunction, "operations.provider_request_reserve_flexible",
		[]string{"p_network", "p_provider", "p_port", "p_class", "p_limit"}, []string{"allowed", "retry_after_ms"},
		"TABLE(allowed boolean, retry_after_ms integer)"); err != nil {
		return err
	}
	var safe bool
	err := q.QueryRow(ctx, `SELECT coalesce((SELECT c.relkind='r' AND c.relpersistence='p' AND NOT c.relrowsecurity
 AND c.relowner=(SELECT datdba FROM pg_catalog.pg_database WHERE datname=current_database())
 AND (SELECT string_agg(a.attname||' '||pg_catalog.format_type(a.atttypid,a.atttypmod)||CASE WHEN a.attnotnull THEN '' ELSE ' null' END
  ||CASE WHEN a.atthasdef THEN ' default '||pg_catalog.pg_get_expr(d.adbin,d.adrelid) ELSE '' END,',' ORDER BY a.attnum)
  FROM pg_catalog.pg_attribute a LEFT JOIN pg_catalog.pg_attrdef d ON d.adrelid=a.attrelid AND d.adnum=a.attnum
  WHERE a.attrelid=c.oid AND a.attnum>0 AND NOT a.attisdropped)=$1
 AND (SELECT string_agg(k.conname||' '||pg_catalog.pg_get_constraintdef(k.oid),';' ORDER BY k.conname COLLATE "C")
  FROM pg_catalog.pg_constraint k WHERE k.conrelid=c.oid AND k.contype<>'n')=$2
 AND (SELECT string_agg(pg_catalog.pg_get_indexdef(i.indexrelid)||CASE WHEN i.indisvalid AND i.indisready THEN '' ELSE ' invalid' END,';')
  FROM pg_catalog.pg_index i WHERE i.indrelid=c.oid)=$3
 AND (SELECT string_agg(coalesce(r.rolname,'PUBLIC')||' '||a.privilege_type||CASE WHEN a.is_grantable THEN '*' ELSE '' END,',' ORDER BY coalesce(r.rolname,'PUBLIC') COLLATE "C",a.privilege_type COLLATE "C")
  FROM pg_catalog.aclexplode(c.relacl) a LEFT JOIN pg_catalog.pg_roles r ON r.oid=a.grantee WHERE a.grantee<>c.relowner)=$4
 AND NOT EXISTS(SELECT FROM pg_catalog.pg_attribute a WHERE a.attrelid=c.oid AND a.attacl IS NOT NULL)
 AND NOT EXISTS(SELECT FROM pg_catalog.pg_trigger t WHERE t.tgrelid=c.oid)
 AND NOT EXISTS(SELECT FROM pg_catalog.pg_rewrite w WHERE w.ev_class=c.oid)
 AND NOT EXISTS(SELECT FROM pg_catalog.pg_inherits h WHERE c.oid IN (h.inhparent,h.inhrelid))
 FROM pg_catalog.pg_class c WHERE c.oid=pg_catalog.to_regclass('operations.provider_request_windows')),false)`,
		flexibleWindowColumns, flexibleWindowConstraints, flexibleWindowIndex, flexibleWindowPrivileges).Scan(&safe)
	if err != nil || !safe {
		return errors.New("required flexible request window table unavailable or differs")
	}
	return nil
}

func verifyFlexibleFunction(ctx context.Context, q Querier, signature, qualified string, inputs, outputs []string, result string) error {
	names := append(append([]string{}, inputs...), outputs...)
	modes := make([]string, len(names))
	for i := range modes {
		modes[i] = "t"
		if i < len(inputs) {
			modes[i] = "i"
		}
	}
	var safe bool
	err := q.QueryRow(ctx, `SELECT coalesce((SELECT p.prosrc=$2 AND p.prosecdef AND p.provolatile='v'
 AND NOT p.proisstrict AND NOT p.proleakproof AND p.proparallel='u' AND p.proretset
 AND p.proargnames=$3::text[] AND p.proargmodes::text[]=$4::text[]
 AND p.prorettype='record'::regtype AND p.pronargdefaults=0 AND p.procost=100 AND p.prorows=1000
 AND pg_catalog.pg_get_function_result(p.oid)=$5
 AND l.lanname='plpgsql' AND p.proowner=(SELECT datdba FROM pg_catalog.pg_database WHERE datname=current_database())
 AND p.proconfig=ARRAY['search_path=pg_catalog, catalogue, application, operations, authorizer, console_auth, console_observe, pg_temp']
 AND pg_catalog.has_function_privilege('aggro_render_broker',p.oid,'EXECUTE')
 AND NOT EXISTS(SELECT FROM pg_catalog.aclexplode(coalesce(p.proacl,pg_catalog.acldefault('f',p.proowner))) a
 WHERE a.grantee NOT IN(p.proowner,'aggro_render_broker'::regrole) OR a.privilege_type<>'EXECUTE'
 OR (a.grantee='aggro_render_broker'::regrole AND a.is_grantable))
 FROM pg_catalog.pg_proc p JOIN pg_catalog.pg_language l ON l.oid=p.prolang WHERE p.oid=pg_catalog.to_regprocedure($1)),false)`,
		signature, functionBody(providerFlexiblePlanSQL, qualified), names, modes, result).Scan(&safe)
	if err != nil || !safe {
		return errors.New("required flexible admission routine unavailable or differs")
	}
	return nil
}

// ApplyProviderFlexiblePlan creates the routines and table in one short owner
// transaction. It never replaces or repairs a differing object.
func ApplyProviderFlexiblePlan(ctx context.Context, conn *pgx.Conn) (bool, error) {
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
	applied, err := applyProviderFlexiblePlanTx(ctx, tx)
	if err != nil {
		return false, refusalOf(err)
	}
	if err = tx.Commit(ctx); err != nil {
		return false, refusalOf(err)
	}
	return applied, nil
}

// applyProviderFlexiblePlanTx assumes forwardPrelude ran in tx.
func applyProviderFlexiblePlanTx(ctx context.Context, tx pgx.Tx) (bool, error) {
	var present bool
	if err := tx.QueryRow(ctx, `SELECT pg_catalog.to_regprocedure($1) IS NOT NULL OR pg_catalog.to_regprocedure($2) IS NOT NULL OR pg_catalog.to_regclass('operations.provider_request_windows') IS NOT NULL`,
		flexibleOgmiosFunction, flexibleRequestFunction).Scan(&present); err != nil {
		return false, err
	}
	if !present {
		if _, err := tx.Exec(ctx, providerFlexiblePlanSQL); err != nil {
			return false, err
		}
	}
	if err := VerifyProviderFlexiblePlan(ctx, tx); err != nil {
		return false, &Refusal{"post-state-mismatch"}
	}
	return !present, nil
}

// The request window table's exact shape. The backup login reads it like every
// other operations table; only the broker's SECURITY DEFINER routine writes it.
const (
	flexibleWindowColumns = "network text,provider text,port_id text," +
		"request_times timestamp with time zone[] default '{}'::timestamp with time zone[]," +
		"public_times timestamp with time zone[] default '{}'::timestamp with time zone[]," +
		"ingestion_times timestamp with time zone[] default '{}'::timestamp with time zone[]," +
		"foreground_times timestamp with time zone[] default '{}'::timestamp with time zone[]"
	flexibleWindowConstraints = "provider_request_windows_bounds CHECK (((cardinality(request_times) <= 20) AND " +
		"(cardinality(public_times) <= 20) AND (cardinality(ingestion_times) <= 20) AND (cardinality(foreground_times) <= 20)));" +
		"provider_request_windows_pkey PRIMARY KEY (network, provider, port_id)"
	flexibleWindowIndex      = "CREATE UNIQUE INDEX provider_request_windows_pkey ON operations.provider_request_windows USING btree (network, provider, port_id)"
	flexibleWindowPrivileges = "aggro_render_backup SELECT"
)
