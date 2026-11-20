package baseline

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

const ConsoleRetirementUpgrade = "console-retirement-v1"
const consoleGroup = "aggro_render_console"

// The operator console is gone. This second forward artifact drops its schemas,
// grants and roles from an existing database. The immutable base files, the base
// Identity and its checksum are untouched; the receipt is a second forward row.
//
//go:embed upgrades/console-retirement-v1.sql
var consoleRetirementSQL string

func ConsoleRetirementSHA256() string {
	sum := sha256.Sum256([]byte(consoleRetirementSQL))
	return hex.EncodeToString(sum[:])
}

// verifyConsoleAbsent compares by role name so it works after the roles are gone.
func verifyConsoleAbsent(ctx context.Context, q Querier) error {
	var absent bool
	err := q.QueryRow(ctx, `SELECT to_regnamespace('console_auth') IS NULL AND to_regnamespace('console_observe') IS NULL
 AND NOT EXISTS(SELECT FROM pg_catalog.pg_roles WHERE rolname IN ('aggro_render_console','aggro_render_console_login'))`).Scan(&absent)
	if err != nil || !absent {
		return errors.New("console schemas or roles remain after retirement")
	}
	return nil
}

// VerifyConsoleRetirement is read-only: both forward receipts, no console
// schema, role or grant, and the receipt readable by exactly the four groups.
func VerifyConsoleRetirement(ctx context.Context, q Querier) error {
	var retired bool
	if err := q.QueryRow(ctx, `SELECT EXISTS(SELECT FROM operations.forward_upgrades WHERE id=$1 AND artifact_sha256=$2 AND base_sha256=$3)`,
		ConsoleRetirementUpgrade, ConsoleRetirementSHA256(), checksum()).Scan(&retired); err != nil || !retired {
		return errors.New("console retirement receipt unavailable or differs")
	}
	return VerifyForwardUpgrade(ctx, q)
}

// ensureConsoleGroup creates the legacy NOLOGIN console group inside tx. Only
// grants.sql (which still names it) and restores of pre-retirement dumps need it.
func ensureConsoleGroup(ctx context.Context, tx pgx.Tx) error {
	var exists bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM pg_catalog.pg_roles WHERE rolname=$1)", consoleGroup).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		if _, err := tx.Exec(ctx, "CREATE ROLE "+pgx.Identifier{consoleGroup}.Sanitize()+" NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS NOINHERIT"); err != nil {
			return err
		}
	}
	return verifyGroup(ctx, tx, consoleGroup)
}

// ProvisionRetiredConsoleGroup creates the temporary console group needed to
// restore a dump taken before retirement; run ApplyConsoleRetirement afterwards.
func ProvisionRetiredConsoleGroup(ctx context.Context, conn *pgx.Conn) error {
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
	if err = ensureConsoleGroup(ctx, tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ApplyConsoleRetirement is the explicit operator step; nothing retires a
// database implicitly. With commit=false it runs the whole transaction and rolls
// it back, returning whether it would apply. A live console session, unexpected
// object or dependency makes it refuse; it never terminates sessions.
func ApplyConsoleRetirement(ctx context.Context, conn *pgx.Conn, commit bool) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tx, err := conn.Begin(ctx)
	if err != nil {
		return false, errors.New("console retirement transaction unavailable")
	}
	defer rollbackQuietly(tx)
	refuse := func() (bool, error) { return false, errors.New("console retirement forward upgrade refused") }
	if err = forwardPrelude(ctx, tx); err != nil {
		return refuse()
	}
	applied, err := applyConsoleRetirementTx(ctx, tx)
	if err != nil {
		return refuse()
	}
	if !commit {
		return applied, nil
	}
	if err = tx.Commit(ctx); err != nil {
		return refuse()
	}
	return applied, nil
}

// applyConsoleRetirementTx assumes forwardPrelude ran in tx.
func applyConsoleRetirementTx(ctx context.Context, tx pgx.Tx) (bool, error) {
	var retired bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM operations.forward_upgrades WHERE id=$1)`, ConsoleRetirementUpgrade).Scan(&retired); err != nil {
		return false, err
	}
	if retired {
		return false, VerifyConsoleRetirement(ctx, tx)
	}
	if err := VerifyForwardUpgrade(ctx, tx); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, consoleRetirementSQL); err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO operations.forward_upgrades(id,artifact_sha256,base_sha256) VALUES($1,$2,$3)`, ConsoleRetirementUpgrade, ConsoleRetirementSHA256(), checksum()); err != nil {
		return false, err
	}
	if err := VerifyConsoleRetirement(ctx, tx); err != nil {
		return false, err
	}
	return true, nil
}
