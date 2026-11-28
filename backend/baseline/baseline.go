// Package baseline installs the fresh Render database contract. It deliberately
// does not import, replay, or adopt the retired migration ledger.
package baseline

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"net"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const Identity = "aggro-render-v1"
const lockKey int64 = 1095191382

//go:embed schema.sql grants.sql
var files embed.FS

var Groups = []string{"aggro_render_api", "aggro_render_broker", "aggro_render_authorizer", "aggro_render_backup"}

// ProvisionGroups is a separate, privileged operator step. Runtime logins are
// created by ProvisionLogin and explicitly joined to exactly one group.
// Existing privileged/inherited group identities are refused, never repaired.
func ProvisionGroups(ctx context.Context, conn *pgx.Conn) error {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err = verifyOwner(ctx, tx); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", lockKey); err != nil {
		return err
	}
	for _, role := range Groups {
		var exists bool
		if err = tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM pg_catalog.pg_roles WHERE rolname=$1)", role).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			if _, err = tx.Exec(ctx, "CREATE ROLE "+pgx.Identifier{role}.Sanitize()+" NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS NOINHERIT"); err != nil {
				return err
			}
		}
	}
	if err = verifyGroups(ctx, tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func verifyGroups(ctx context.Context, tx pgx.Tx) error {
	for _, role := range Groups {
		if err := verifyGroup(ctx, tx, role); err != nil {
			return err
		}
	}
	return nil
}

func verifyGroup(ctx context.Context, tx pgx.Tx, role string) error {
	var safe bool
	err := tx.QueryRow(ctx, `SELECT NOT (rolcanlogin OR rolsuper OR rolcreatedb OR rolcreaterole OR rolreplication OR rolbypassrls OR rolinherit)
   AND NOT EXISTS(SELECT FROM pg_catalog.pg_auth_members WHERE member=r.oid)
   FROM pg_catalog.pg_roles r WHERE rolname=$1`, role).Scan(&safe)
	if err != nil || !safe {
		return fmt.Errorf("database capability group %s is absent or unsafe", role)
	}
	return nil
}

func checksum() string {
	h := sha256.New()
	for _, name := range []string{"schema.sql", "grants.sql"} {
		data, err := files.ReadFile(name)
		if err != nil {
			panic(err)
		}
		h.Write([]byte(name))
		h.Write([]byte{0})
		h.Write(data)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Apply atomically installs only into an empty PostgreSQL18 database. A matching
// receipt is idempotent; any populated database without it or different baseline
// is refused. It never drops data, adopts old state, or upgrades an old database.
func Apply(ctx context.Context, conn *pgx.Conn) (bool, error) {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	installed, err := applyTx(ctx, tx)
	if err != nil {
		return false, err
	}
	return installed, tx.Commit(ctx)
}

// applyTx is Apply without begin/commit. A fresh install creates the legacy
// console group first because the immutable grants.sql still names it; the
// console retirement upgrade removes it again.
func applyTx(ctx context.Context, tx pgx.Tx) (bool, error) {
	var err error
	if err = verifyOwner(ctx, tx); err != nil {
		return false, err
	}
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", lockKey); err != nil {
		return false, err
	}
	var version int
	if err = tx.QueryRow(ctx, "SELECT current_setting('server_version_num')::integer").Scan(&version); err != nil {
		return false, err
	}
	if version < 180000 || version >= 190000 {
		return false, errors.New("fresh Render baseline requires PostgreSQL18")
	}
	if err = verifyGroups(ctx, tx); err != nil {
		return false, err
	}
	var installed bool
	if err = tx.QueryRow(ctx, "SELECT to_regclass('operations.database_identity') IS NOT NULL").Scan(&installed); err != nil {
		return false, err
	}
	if installed {
		var identity, sum string
		if err = tx.QueryRow(ctx, "SELECT identity,sha256 FROM operations.database_identity WHERE singleton").Scan(&identity, &sum); err != nil {
			return false, err
		}
		if identity != Identity || sum != checksum() {
			return false, errors.New("database baseline identity or checksum differs; explicit upgrade required")
		}
		return false, nil
	}
	var occupied bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_catalog.pg_namespace WHERE nspname NOT IN ('public','information_schema') AND nspname NOT LIKE 'pg\_%')
  OR EXISTS(SELECT FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public')
  OR EXISTS(SELECT FROM pg_catalog.pg_proc p JOIN pg_catalog.pg_namespace n ON n.oid=p.pronamespace WHERE n.nspname='public')
  OR EXISTS(SELECT FROM pg_catalog.pg_type t JOIN pg_catalog.pg_namespace n ON n.oid=t.typnamespace WHERE n.nspname='public')`).Scan(&occupied); err != nil {
		return false, err
	}
	if occupied {
		return false, errors.New("fresh Render baseline refuses populated or legacy database")
	}
	if _, err = ensureConsoleGroup(ctx, tx); err != nil {
		return false, err
	}
	for _, name := range []string{"schema.sql", "grants.sql"} {
		data, e := files.ReadFile(name)
		if e != nil {
			return false, e
		}
		if _, err = tx.Exec(ctx, string(data)); err != nil {
			return false, fmt.Errorf("apply %s: %w", name, err)
		}
	}
	if _, err = tx.Exec(ctx, "INSERT INTO operations.database_identity(singleton,identity,sha256) VALUES(true,$1,$2)", Identity, checksum()); err != nil {
		return false, err
	}
	return true, nil
}

// Install is the fresh-install and bootstrap entry point. On an empty database
// it runs the base, the provider-recovery upgrade, the console retirement, the
// trait facet tables, the UTxO RPC expiry reclaim and the assets desk name index
// in ONE transaction, so no
// console role is ever committed. On an existing database it verifies the base
// and applies the recovery upgrade only; the others are always explicit operator
// commands there.
func Install(ctx context.Context, conn *pgx.Conn) (bool, error) {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	fresh, err := applyTx(ctx, tx)
	if err != nil {
		return false, err
	}
	if err = forwardPrelude(ctx, tx); err != nil {
		return false, err
	}
	if _, err = applyRecoveryTx(ctx, tx); err != nil {
		return false, err
	}
	if fresh {
		if _, err = applyConsoleRetirementTx(ctx, tx); err != nil {
			return false, err
		}
		if _, err = applyCollectionTraitFacetsTx(ctx, tx); err != nil {
			return false, err
		}
		if _, err = applyUTxORPCReclaimTx(ctx, tx); err != nil {
			return false, err
		}
		if err = applyAssetsDeskNameIndexTx(ctx, tx); err != nil {
			return false, err
		}
		if _, err = applyProviderFlexiblePlanTx(ctx, tx); err != nil {
			return false, err
		}
	}
	return fresh, tx.Commit(ctx)
}

// SearchPath resolves existing unqualified domain SQL only through trusted,
// non-runtime-writable schemas. pg_temp is last so temporary relations cannot
// shadow an established table. public is excluded from runtime resolution.
const SearchPath = "pg_catalog,catalogue,application,operations,authorizer,pg_temp"

type Querier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// Admission steps name which runtime-admission check refused. They are a fixed
// vocabulary of static words so a startup log can say where admission stopped
// without catalog names, role names or driver text.
const (
	StepIdentity        = "identity"
	StepForwardReceipts = "forward-receipts"
	StepReceiptACL      = "receipt-acl"
	StepConsoleAbsent   = "console-absent"
	StepSessionAdmitFn  = "session-admit-fn"
	StepRecoveryFn      = "recovery-fn"
	StepLoginCapability = "login-capability"
	// StepTimeout replaces the check's own step when its context deadline ended
	// the check, which says nothing about what the database holds.
	StepTimeout = "timeout"
)

// StepError is an admission refusal tagged with the step that produced it. Error
// returns the unchanged static message; the cause is deliberately not retained or
// unwrapped, so refusal mapping and logs never see driver text.
type StepError struct {
	Step string
	msg  string
}

func (e *StepError) Error() string { return e.msg }

// stepError tags msg with step. A check cut short by a deadline reports
// StepTimeout instead, so a slow database is not read as a refusal.
func stepError(step, msg string, cause error) error {
	var network net.Error
	if errors.Is(cause, context.DeadlineExceeded) || pgconn.Timeout(cause) || (errors.As(cause, &network) && network.Timeout()) {
		step = StepTimeout
	}
	return &StepError{Step: step, msg: msg}
}

// Verify is the runtime admission check. expectedGroup is one of Groups, never
// user input. It rejects the schema owner, privileged logins, unexpected group
// memberships, a different PG major and a different baseline. It does not grant
// authority or install a schema. Pool setup must also set SearchPath explicitly.
func Verify(ctx context.Context, q Querier, expectedGroup string) error {
	known := false
	for _, group := range Groups {
		if group == expectedGroup {
			known = true
		}
	}
	if !known {
		return stepError(StepLoginCapability, "unknown database workload capability", nil)
	}
	if err := VerifyIdentity(ctx, q); err != nil {
		return err
	}
	if err := VerifyForwardUpgrade(ctx, q); err != nil {
		return err
	}
	spec, err := LoginForGroup(expectedGroup)
	if err != nil {
		return stepError(StepLoginCapability, err.Error(), nil)
	}
	var safe bool
	err = q.QueryRow(ctx, `SELECT current_user=session_user AND r.rolcanlogin AND r.rolinherit AND r.rolname=$2 AND r.rolconnlimit=ANY($3::int[]) AND NOT (r.rolsuper OR r.rolcreatedb OR r.rolcreaterole OR r.rolreplication OR r.rolbypassrls)
  AND r.oid<>(SELECT relowner FROM pg_catalog.pg_class WHERE oid='operations.database_identity'::regclass)
  AND NOT pg_catalog.has_database_privilege(r.oid,current_database(),'CREATE')
  AND NOT pg_catalog.has_database_privilege(r.oid,current_database(),'TEMP')
  AND pg_catalog.pg_has_role(r.oid,$1,'USAGE')
  AND NOT EXISTS(SELECT FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname IN ('public','catalogue','application','operations','authorizer','console_auth','console_observe') AND (c.relowner=r.oid OR EXISTS(SELECT FROM pg_catalog.aclexplode(c.relacl) a WHERE a.grantee=r.oid)))
  AND NOT EXISTS(SELECT FROM pg_catalog.pg_attribute a JOIN pg_catalog.pg_class c ON c.oid=a.attrelid JOIN pg_catalog.pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname IN ('public','catalogue','application','operations','authorizer','console_auth','console_observe') AND EXISTS(SELECT FROM pg_catalog.aclexplode(a.attacl) x WHERE x.grantee=r.oid))
  AND NOT EXISTS(SELECT FROM pg_catalog.pg_proc p JOIN pg_catalog.pg_namespace n ON n.oid=p.pronamespace WHERE n.nspname IN ('public','catalogue','application','operations','authorizer','console_auth','console_observe') AND (p.proowner=r.oid OR EXISTS(SELECT FROM pg_catalog.aclexplode(p.proacl) a WHERE a.grantee=r.oid)))
  AND NOT EXISTS(SELECT FROM pg_catalog.pg_auth_members m JOIN pg_catalog.pg_roles g ON g.oid=m.roleid WHERE m.member=r.oid AND (g.rolname<>$1 OR m.admin_option OR m.set_option OR NOT m.inherit_option))
  AND NOT EXISTS(SELECT FROM pg_catalog.pg_namespace n WHERE n.nspname IN ('public','catalogue','application','operations','authorizer','console_auth','console_observe') AND pg_catalog.has_schema_privilege(r.oid,n.oid,'CREATE'))
  FROM pg_catalog.pg_roles r WHERE rolname=current_user`, expectedGroup, spec.Name, spec.AcceptedConnectionLimits()).Scan(&safe)
	if err != nil || !safe {
		return stepError(StepLoginCapability, "database login exceeds or differs from workload capability", err)
	}
	return nil
}

// VerifyIdentity checks the existing immutable schema receipt without granting
// privileges or installing any objects. Owner-only operator admission uses it.
func VerifyIdentity(ctx context.Context, q Querier) error {
	var version int
	var identity, sum string
	if err := q.QueryRow(ctx, `SELECT current_setting('server_version_num')::integer,identity,sha256 FROM operations.database_identity WHERE singleton`).Scan(&version, &identity, &sum); err != nil {
		return stepError(StepIdentity, "fresh database identity unavailable", err)
	}
	if version < 180000 || version >= 190000 || identity != Identity || sum != checksum() {
		return stepError(StepIdentity, "database version or baseline identity differs", nil)
	}
	return nil
}
