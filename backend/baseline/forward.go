package baseline

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const ProviderRecoveryUpgrade = "provider-recovery-budget-v1"
const recoveryFunction = "operations.provider_ogmios_session_admit(text,text,text,text,text,smallint,bigint,integer,integer,integer)"

// The original schema.sql/grants.sql and database_identity receipt stay immutable.
//
//go:embed upgrades/provider-recovery-budget-v1.sql
var recoveryUpgradeSQL string

func ProviderRecoveryUpgradeSHA256() string {
	sum := sha256.Sum256([]byte(recoveryUpgradeSQL))
	return hex.EncodeToString(sum[:])
}

func recoveryBody(sql string) string {
	_, body, ok := strings.Cut(sql, "AS $_$")
	if !ok {
		panic("fixed recovery artifact delimiter missing")
	}
	body, _, ok = strings.Cut(body, "$_$;")
	if !ok {
		panic("fixed recovery artifact terminator missing")
	}
	return body
}

func originalRecoveryBody() string {
	raw, err := files.ReadFile("schema.sql")
	if err != nil {
		panic(err)
	}
	_, sql, ok := strings.Cut(string(raw), "CREATE FUNCTION "+recoveryFunction[:strings.Index(recoveryFunction, "(")]+"(")
	if !ok {
		panic("original recovery function missing")
	}
	return recoveryBody(sql)
}

func verifyRecoveryFunction(ctx context.Context, q Querier, body string) error {
	var safe bool
	err := q.QueryRow(ctx, `SELECT p.prosrc=$2 AND p.prosecdef AND p.provolatile='v'
 AND NOT p.proisstrict AND NOT p.proleakproof AND p.proparallel='u' AND p.proretset
 AND p.proargnames=ARRAY['p_action','p_network','p_provider','p_port','p_owner','p_class','p_token','p_wait_ms','p_hold_ms','p_grace_ms','allowed','token','usable_ms','retry_after_ms','recovery']
 AND p.proargmodes=ARRAY['i','i','i','i','i','i','i','i','i','i','t','t','t','t','t']::"char"[]
 AND p.prorettype='record'::regtype AND p.pronargdefaults=0 AND p.procost=100 AND p.prorows=1000
 AND pg_catalog.pg_get_function_result(p.oid)='TABLE(allowed boolean, token bigint, usable_ms integer, retry_after_ms integer, recovery boolean)'
 AND l.lanname='plpgsql' AND p.proowner=(SELECT datdba FROM pg_catalog.pg_database WHERE datname=current_database())
 AND p.proconfig=ARRAY['search_path=pg_catalog, catalogue, application, operations, authorizer, console_auth, console_observe, pg_temp']
 AND pg_catalog.has_function_privilege('aggro_render_broker',p.oid,'EXECUTE')
 AND NOT EXISTS(SELECT FROM pg_catalog.aclexplode(coalesce(p.proacl,pg_catalog.acldefault('f',p.proowner))) a
 WHERE a.grantee NOT IN(p.proowner,'aggro_render_broker'::regrole) OR a.privilege_type<>'EXECUTE'
 OR (a.grantee='aggro_render_broker'::regrole AND a.is_grantable))
 FROM pg_catalog.pg_proc p JOIN pg_catalog.pg_language l ON l.oid=p.prolang WHERE p.oid=pg_catalog.to_regprocedure($1)`, recoveryFunction, body).Scan(&safe)
	if err != nil || !safe {
		return errors.New("provider recovery function differs from reviewed artifact")
	}
	return nil
}

// VerifyForwardUpgrade is read-only. A base receipt alone never admits a new runtime.
func VerifyForwardUpgrade(ctx context.Context, q Querier) error {
	var safe bool
	err := q.QueryRow(ctx, `SELECT count(*)=1 AND coalesce(bool_and(id=$1 AND artifact_sha256=$2 AND base_sha256=$3),false)
 FROM operations.forward_upgrades`, ProviderRecoveryUpgrade, ProviderRecoveryUpgradeSHA256(), checksum()).Scan(&safe)
	if err != nil || !safe {
		return errors.New("required forward upgrade receipt unavailable or differs")
	}
	err = q.QueryRow(ctx, `SELECT c.relkind='r' AND NOT c.relrowsecurity AND c.relowner=(SELECT datdba FROM pg_catalog.pg_database WHERE datname=current_database())
 AND NOT EXISTS(SELECT FROM pg_catalog.aclexplode(coalesce(c.relacl,pg_catalog.acldefault('r',c.relowner))) a
 WHERE a.grantee<>c.relowner AND (a.privilege_type<>'SELECT' OR a.is_grantable OR a.grantee NOT IN
 ('aggro_render_api'::regrole,'aggro_render_broker'::regrole,'aggro_render_authorizer'::regrole,'aggro_render_console'::regrole,'aggro_render_backup'::regrole)))
 AND NOT EXISTS(SELECT FROM pg_catalog.pg_attribute col CROSS JOIN LATERAL pg_catalog.aclexplode(col.attacl) a
 WHERE col.attrelid=c.oid AND a.grantee<>c.relowner AND (a.privilege_type<>'SELECT' OR a.is_grantable OR a.grantee NOT IN
 ('aggro_render_api'::regrole,'aggro_render_broker'::regrole,'aggro_render_authorizer'::regrole,'aggro_render_console'::regrole,'aggro_render_backup'::regrole)))
 FROM pg_catalog.pg_class c WHERE c.oid='operations.forward_upgrades'::regclass`).Scan(&safe)
	if err != nil || !safe {
		return errors.New("forward upgrade receipt capability differs")
	}
	return verifyRecoveryFunction(ctx, q, recoveryBody(recoveryUpgradeSQL))
}

// ApplyProviderRecoveryUpgrade replaces exactly one known function and records
// its artifact in one owner transaction. It never edits the immutable base receipt.
// Native admission must first quiesce provider workloads/qualification jobs.
func ApplyProviderRecoveryUpgrade(ctx context.Context, conn *pgx.Conn) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tx, err := conn.Begin(ctx)
	if err != nil {
		return false, errors.New("forward upgrade transaction unavailable")
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		_ = tx.Rollback(cleanup)
	}()
	refuse := func() (bool, error) { return false, errors.New("provider recovery forward upgrade refused") }
	if err = verifyOwner(ctx, tx); err != nil {
		return refuse()
	}
	if _, err = tx.Exec(ctx, `SET LOCAL lock_timeout='5s'; SET LOCAL statement_timeout='20s'`); err != nil {
		return refuse()
	}
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", lockKey); err != nil {
		return refuse()
	}
	var idle bool
	if err = tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(1095191378) AND kind='' FROM operations.platform_change_fence WHERE singleton`).Scan(&idle); err != nil || !idle {
		return refuse()
	}
	if err = VerifyIdentity(ctx, tx); err != nil {
		return refuse()
	}
	var exists bool
	if err = tx.QueryRow(ctx, `SELECT to_regclass('operations.forward_upgrades') IS NOT NULL`).Scan(&exists); err != nil {
		return refuse()
	}
	if exists {
		if err = VerifyForwardUpgrade(ctx, tx); err != nil {
			return refuse()
		}
		if err = tx.Commit(ctx); err != nil {
			return refuse()
		}
		return false, nil
	}
	if err = verifyRecoveryFunction(ctx, tx, originalRecoveryBody()); err != nil {
		return refuse()
	}
	if _, err = tx.Exec(ctx, recoveryUpgradeSQL); err != nil {
		return refuse()
	}
	if _, err = tx.Exec(ctx, `CREATE TABLE operations.forward_upgrades (
 id text PRIMARY KEY, artifact_sha256 text NOT NULL CHECK(artifact_sha256 ~ '^[a-f0-9]{64}$'),
 base_sha256 text NOT NULL CHECK(base_sha256 ~ '^[a-f0-9]{64}$'), installed_at timestamptz NOT NULL DEFAULT clock_timestamp());
 REVOKE ALL ON operations.forward_upgrades FROM PUBLIC;
 GRANT SELECT ON operations.forward_upgrades TO aggro_render_api,aggro_render_broker,aggro_render_authorizer,aggro_render_console,aggro_render_backup;`); err != nil {
		return refuse()
	}
	if _, err = tx.Exec(ctx, `INSERT INTO operations.forward_upgrades(id,artifact_sha256,base_sha256) VALUES($1,$2,$3)`, ProviderRecoveryUpgrade, ProviderRecoveryUpgradeSHA256(), checksum()); err != nil {
		return refuse()
	}
	if err = VerifyForwardUpgrade(ctx, tx); err != nil {
		return refuse()
	}
	if err = tx.Commit(ctx); err != nil {
		return refuse()
	}
	return true, nil
}
