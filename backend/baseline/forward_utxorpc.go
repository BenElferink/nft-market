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

const UTxORPCReclaimUpgrade = "utxorpc-expiry-reclaim-v1"
const sessionAdmitFunction = "operations.provider_session_admit(text,text,text,text,text,smallint,bigint,integer,integer,integer)"

// The UTxO RPC expiry reclaim replaces only operations.provider_session_admit,
// with the same signature and capabilities, and records a third forward
// receipt. The immutable base files, Identity and checksum are unchanged.
//
//go:embed upgrades/utxorpc-expiry-reclaim-v1.sql
var utxorpcReclaimSQL string

// The revert artifact restores the base body of the same function. The Go
// wrapper deletes the receipt in the same transaction.
//
//go:embed upgrades/utxorpc-expiry-reclaim-v1-revert.sql
var utxorpcReclaimRevertSQL string

func UTxORPCReclaimSHA256() string {
	sum := sha256.Sum256([]byte(utxorpcReclaimSQL))
	return hex.EncodeToString(sum[:])
}

func originalSessionAdmitBody() string {
	raw, err := files.ReadFile("schema.sql")
	if err != nil {
		panic(err)
	}
	name := sessionAdmitFunction[:strings.Index(sessionAdmitFunction, "(")]
	_, sql, ok := strings.Cut(string(raw), "CREATE FUNCTION "+name+"(")
	if !ok {
		panic("original session admission function missing")
	}
	return recoveryBody(sql)
}

func verifySessionAdmitFunction(ctx context.Context, q Querier, body string) error {
	if err := verifyAdmitFunction(ctx, q, sessionAdmitFunction, body, []string{"allowed", "token", "usable_ms", "retry_after_ms"},
		"TABLE(allowed boolean, token bigint, usable_ms integer, retry_after_ms integer)"); err != nil {
		return stepError(StepSessionAdmitFn, "provider session admission function differs from reviewed artifact", err)
	}
	return nil
}

func reclaimReceipt(ctx context.Context, tx pgx.Tx) (table, present bool, err error) {
	if err = tx.QueryRow(ctx, `SELECT to_regclass('operations.forward_upgrades') IS NOT NULL`).Scan(&table); err != nil || !table {
		return table, false, err
	}
	err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM operations.forward_upgrades WHERE id=$1)`, UTxORPCReclaimUpgrade).Scan(&present)
	return table, present, err
}

// VerifyUTxORPCReclaim is read-only: the exact reclaim receipt and function,
// plus every other forward receipt check.
func VerifyUTxORPCReclaim(ctx context.Context, q Querier) error {
	var installed bool
	if err := q.QueryRow(ctx, `SELECT EXISTS(SELECT FROM operations.forward_upgrades WHERE id=$1 AND artifact_sha256=$2 AND base_sha256=$3)`,
		UTxORPCReclaimUpgrade, UTxORPCReclaimSHA256(), checksum()).Scan(&installed); err != nil || !installed {
		return errors.New("utxorpc expiry reclaim receipt unavailable or differs")
	}
	return VerifyForwardUpgrade(ctx, q)
}

// ApplyUTxORPCReclaim is the explicit owner step for an existing database. It
// replaces exactly one known function and records its receipt in one owner
// transaction; a repeat verifies and returns false. Provider consumers must be
// quiesced first. It refuses, never repairs, a changed function or receipt set.
func ApplyUTxORPCReclaim(ctx context.Context, conn *pgx.Conn) (bool, error) {
	return ownerForwardTx(ctx, conn, applyUTxORPCReclaimTx)
}

// RevertUTxORPCReclaim restores the base provider_session_admit body and
// deletes the reclaim receipt in one owner transaction, so an image that does
// not know the receipt can run again. Without the receipt it verifies the base
// body and returns false.
func RevertUTxORPCReclaim(ctx context.Context, conn *pgx.Conn) (bool, error) {
	return ownerForwardTx(ctx, conn, revertUTxORPCReclaimTx)
}

func ownerForwardTx(ctx context.Context, conn *pgx.Conn, step func(context.Context, pgx.Tx) (bool, error)) (bool, error) {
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
	changed, err := step(ctx, tx)
	if err != nil {
		return false, refusalOf(err)
	}
	if err = tx.Commit(ctx); err != nil {
		return false, refusalOf(err)
	}
	return changed, nil
}

// applyUTxORPCReclaimTx assumes forwardPrelude ran in tx.
func applyUTxORPCReclaimTx(ctx context.Context, tx pgx.Tx) (bool, error) {
	table, present, err := reclaimReceipt(ctx, tx)
	if err != nil {
		return false, err
	}
	if !table {
		return false, &Refusal{"receipt-mismatch"}
	}
	if present {
		if err = VerifyUTxORPCReclaim(ctx, tx); err != nil {
			return false, &Refusal{"post-state-mismatch"}
		}
		return false, nil
	}
	if err = VerifyForwardUpgrade(ctx, tx); err != nil {
		return false, &Refusal{"receipt-mismatch"}
	}
	if err = verifySessionAdmitFunction(ctx, tx, originalSessionAdmitBody()); err != nil {
		return false, &Refusal{"function-mismatch"}
	}
	if _, err = tx.Exec(ctx, utxorpcReclaimSQL); err != nil {
		return false, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO operations.forward_upgrades(id,artifact_sha256,base_sha256) VALUES($1,$2,$3)`, UTxORPCReclaimUpgrade, UTxORPCReclaimSHA256(), checksum()); err != nil {
		return false, err
	}
	if err = VerifyUTxORPCReclaim(ctx, tx); err != nil {
		return false, &Refusal{"post-state-mismatch"}
	}
	return true, nil
}

// revertUTxORPCReclaimTx assumes forwardPrelude ran in tx.
func revertUTxORPCReclaimTx(ctx context.Context, tx pgx.Tx) (bool, error) {
	table, present, err := reclaimReceipt(ctx, tx)
	if err != nil {
		return false, err
	}
	if !table {
		return false, &Refusal{"receipt-mismatch"}
	}
	if !present {
		if err = verifySessionAdmitFunction(ctx, tx, originalSessionAdmitBody()); err != nil {
			return false, &Refusal{"function-mismatch"}
		}
		if err = VerifyForwardUpgrade(ctx, tx); err != nil {
			return false, &Refusal{"receipt-mismatch"}
		}
		return false, nil
	}
	if err = VerifyUTxORPCReclaim(ctx, tx); err != nil {
		return false, &Refusal{"receipt-mismatch"}
	}
	if _, err = tx.Exec(ctx, utxorpcReclaimRevertSQL); err != nil {
		return false, err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM operations.forward_upgrades WHERE id=$1`, UTxORPCReclaimUpgrade); err != nil {
		return false, err
	}
	if err = verifySessionAdmitFunction(ctx, tx, originalSessionAdmitBody()); err != nil {
		return false, &Refusal{"post-state-mismatch"}
	}
	if err = VerifyForwardUpgrade(ctx, tx); err != nil {
		return false, &Refusal{"post-state-mismatch"}
	}
	return true, nil
}
