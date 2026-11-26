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

var admitInputs = []string{"p_action", "p_network", "p_provider", "p_port", "p_owner", "p_class", "p_token", "p_wait_ms", "p_hold_ms", "p_grace_ms"}

func verifyRecoveryFunction(ctx context.Context, q Querier, body string) error {
	if err := verifyAdmitFunction(ctx, q, recoveryFunction, body, []string{"allowed", "token", "usable_ms", "retry_after_ms", "recovery"},
		"TABLE(allowed boolean, token bigint, usable_ms integer, retry_after_ms integer, recovery boolean)"); err != nil {
		return stepError(StepRecoveryFn, "provider recovery function differs from reviewed artifact", err)
	}
	return nil
}

// verifyAdmitFunction compares one fixed admission routine with a reviewed
// body: exact source, attributes, argument contract, owner and EXECUTE grants.
func verifyAdmitFunction(ctx context.Context, q Querier, signature, body string, outputs []string, result string) error {
	names := append(append([]string{}, admitInputs...), outputs...)
	modes := make([]string, len(names))
	for i := range modes {
		modes[i] = "t"
		if i < len(admitInputs) {
			modes[i] = "i"
		}
	}
	var safe bool
	err := q.QueryRow(ctx, `SELECT p.prosrc=$2 AND p.prosecdef AND p.provolatile='v'
 AND NOT p.proisstrict AND NOT p.proleakproof AND p.proparallel='u' AND p.proretset
 AND p.proargnames=$3::text[]
 AND p.proargmodes::text[]=$4::text[]
 AND p.prorettype='record'::regtype AND p.pronargdefaults=0 AND p.procost=100 AND p.prorows=1000
 AND pg_catalog.pg_get_function_result(p.oid)=$5
 AND l.lanname='plpgsql' AND p.proowner=(SELECT datdba FROM pg_catalog.pg_database WHERE datname=current_database())
 AND p.proconfig=ARRAY['search_path=pg_catalog, catalogue, application, operations, authorizer, console_auth, console_observe, pg_temp']
 AND pg_catalog.has_function_privilege('aggro_render_broker',p.oid,'EXECUTE')
 AND NOT EXISTS(SELECT FROM pg_catalog.aclexplode(coalesce(p.proacl,pg_catalog.acldefault('f',p.proowner))) a
 WHERE a.grantee NOT IN(p.proowner,'aggro_render_broker'::regrole) OR a.privilege_type<>'EXECUTE'
 OR (a.grantee='aggro_render_broker'::regrole AND a.is_grantable))
 FROM pg_catalog.pg_proc p JOIN pg_catalog.pg_language l ON l.oid=p.prolang WHERE p.oid=pg_catalog.to_regprocedure($1)`, signature, body, names, modes, result).Scan(&safe)
	if err != nil {
		return err // the caller tags it with its step and detects a deadline
	}
	if !safe {
		return errors.New("admission function differs from reviewed artifact")
	}
	return nil
}

var forwardReaders = []string{"aggro_render_api", "aggro_render_broker", "aggro_render_authorizer", "aggro_render_backup"}

// VerifyForwardUpgrade is read-only. A base receipt alone never admits a new runtime.
// The recovery receipt is required; the console retirement and UTxO RPC expiry
// reclaim receipts are each optional, so {recovery}, {recovery, retirement},
// {recovery, reclaim} and all three are accepted. Retirement requires the console
// schemas and roles absent; reclaim requires its exact admission function.
// Roles are compared by name, never by regrole literal, because the console
// roles may no longer exist.
func VerifyForwardUpgrade(ctx context.Context, q Querier) error {
	var safe, retired, reclaimed bool
	err := q.QueryRow(ctx, `SELECT coalesce(bool_and(base_sha256=$3 AND ((id=$1 AND artifact_sha256=$2) OR (id=$4 AND artifact_sha256=$5) OR (id=$6 AND artifact_sha256=$7))),false)
 AND count(*) FILTER (WHERE id=$1)=1 AND count(*) FILTER (WHERE id=$4)<=1 AND count(*) FILTER (WHERE id=$6)<=1,
 count(*) FILTER (WHERE id=$4)=1, count(*) FILTER (WHERE id=$6)=1
 FROM operations.forward_upgrades`, ProviderRecoveryUpgrade, ProviderRecoveryUpgradeSHA256(), checksum(), ConsoleRetirementUpgrade, ConsoleRetirementSHA256(),
		UTxORPCReclaimUpgrade, UTxORPCReclaimSHA256()).Scan(&safe, &retired, &reclaimed)
	if err != nil || !safe {
		return stepError(StepForwardReceipts, "required forward upgrade receipt unavailable or differs", err)
	}
	allowed := append(append([]string{}, forwardReaders...), "aggro_render_console")
	required := 0
	if retired {
		allowed, required = forwardReaders, len(forwardReaders)
		if err = verifyConsoleAbsent(ctx, q); err != nil {
			return err
		}
	}
	err = q.QueryRow(ctx, `SELECT c.relkind='r' AND NOT c.relrowsecurity AND c.relowner=(SELECT datdba FROM pg_catalog.pg_database WHERE datname=current_database())
 AND NOT EXISTS(SELECT FROM pg_catalog.aclexplode(coalesce(c.relacl,pg_catalog.acldefault('r',c.relowner))) a LEFT JOIN pg_catalog.pg_roles r ON r.oid=a.grantee
 WHERE a.grantee<>c.relowner AND (a.privilege_type<>'SELECT' OR a.is_grantable OR coalesce(r.rolname,'')<>ALL($1)))
 AND NOT EXISTS(SELECT FROM pg_catalog.pg_attribute col CROSS JOIN LATERAL pg_catalog.aclexplode(col.attacl) a LEFT JOIN pg_catalog.pg_roles r ON r.oid=a.grantee
 WHERE col.attrelid=c.oid AND a.grantee<>c.relowner AND (a.privilege_type<>'SELECT' OR a.is_grantable OR coalesce(r.rolname,'')<>ALL($1)))
 AND (SELECT count(DISTINCT r.rolname) FROM pg_catalog.aclexplode(coalesce(c.relacl,pg_catalog.acldefault('r',c.relowner))) a JOIN pg_catalog.pg_roles r ON r.oid=a.grantee
 WHERE a.grantee<>c.relowner AND a.privilege_type='SELECT' AND r.rolname=ANY($1))>=$2
 FROM pg_catalog.pg_class c WHERE c.oid='operations.forward_upgrades'::regclass`, allowed, required).Scan(&safe)
	if err != nil || !safe {
		return stepError(StepReceiptACL, "forward upgrade receipt capability differs", err)
	}
	if reclaimed {
		if err = verifySessionAdmitFunction(ctx, q, recoveryBody(utxorpcReclaimSQL)); err != nil {
			return err
		}
	}
	return verifyRecoveryFunction(ctx, q, recoveryBody(recoveryUpgradeSQL))
}

// forwardPrelude is the shared owner-only admission for forward upgrades: the
// actual owner, bounded timeouts, the baseline lock, an idle platform fence and
// the immutable base identity.
func forwardPrelude(ctx context.Context, tx pgx.Tx) error {
	if err := verifyOwner(ctx, tx); err != nil {
		return &Refusal{"owner-required"}
	}
	if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout='5s'; SET LOCAL statement_timeout='20s'`); err != nil {
		return refusalOf(err)
	}
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", lockKey); err != nil {
		return refusalOf(err)
	}
	var idle bool
	if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(1095191378) AND kind='' FROM operations.platform_change_fence WHERE singleton`).Scan(&idle); err != nil || !idle {
		return &Refusal{"fence-busy"}
	}
	if err := VerifyIdentity(ctx, tx); err != nil {
		return &Refusal{"identity-mismatch"}
	}
	return nil
}

func rollbackQuietly(tx pgx.Tx) {
	cleanup, stop := context.WithTimeout(context.Background(), 2*time.Second)
	defer stop()
	_ = tx.Rollback(cleanup)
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
	defer rollbackQuietly(tx)
	refuse := func() (bool, error) { return false, errors.New("provider recovery forward upgrade refused") }
	if err = forwardPrelude(ctx, tx); err != nil {
		return refuse()
	}
	applied, err := applyRecoveryTx(ctx, tx)
	if err != nil {
		return refuse()
	}
	if err = tx.Commit(ctx); err != nil {
		return refuse()
	}
	return applied, nil
}

// applyRecoveryTx assumes forwardPrelude already ran in tx.
func applyRecoveryTx(ctx context.Context, tx pgx.Tx) (bool, error) {
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT to_regclass('operations.forward_upgrades') IS NOT NULL`).Scan(&exists); err != nil {
		return false, err
	}
	if exists {
		return false, VerifyForwardUpgrade(ctx, tx)
	}
	if err := verifyRecoveryFunction(ctx, tx, originalRecoveryBody()); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, recoveryUpgradeSQL); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `CREATE TABLE operations.forward_upgrades (
 id text PRIMARY KEY, artifact_sha256 text NOT NULL CHECK(artifact_sha256 ~ '^[a-f0-9]{64}$'),
 base_sha256 text NOT NULL CHECK(base_sha256 ~ '^[a-f0-9]{64}$'), installed_at timestamptz NOT NULL DEFAULT clock_timestamp());
 REVOKE ALL ON operations.forward_upgrades FROM PUBLIC;
 GRANT SELECT ON operations.forward_upgrades TO aggro_render_api,aggro_render_broker,aggro_render_authorizer,aggro_render_backup;`); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO operations.forward_upgrades(id,artifact_sha256,base_sha256) VALUES($1,$2,$3)`, ProviderRecoveryUpgrade, ProviderRecoveryUpgradeSHA256(), checksum()); err != nil {
		return false, err
	}
	if err := VerifyForwardUpgrade(ctx, tx); err != nil {
		return false, err
	}
	return true, nil
}
