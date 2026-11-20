package baseline_test

import (
	"context"
	"github.com/benelferink/nft-market/backend/baseline"
	"github.com/jackc/pgx/v5"
	"strings"
	"testing"
	"time"
)

func baseOnly(t *testing.T) *pgx.Conn {
	t.Helper()
	c := fixture(t)
	if installed, err := baseline.Apply(context.Background(), c); err != nil || !installed {
		t.Fatal(installed, err)
	}
	return c
}
func TestForwardUpgradePreservesBaseAndIsIdempotent(t *testing.T) {
	c := baseOnly(t)
	ctx := context.Background()
	if err := baseline.VerifyForwardUpgrade(ctx, c); err == nil {
		t.Fatal("base-only database admitted")
	}
	var before, after string
	if err := c.QueryRow(ctx, "SELECT sha256 FROM operations.database_identity").Scan(&before); err != nil {
		t.Fatal(err)
	}
	for _, want := range []bool{true, false} {
		got, err := baseline.ApplyProviderRecoveryUpgrade(ctx, c)
		if err != nil || got != want {
			t.Fatal(got, err)
		}
	}
	if err := c.QueryRow(ctx, "SELECT sha256 FROM operations.database_identity").Scan(&after); err != nil || before != after {
		t.Fatal("base receipt changed", err)
	}
	if err := baseline.VerifyIdentity(ctx, c); err != nil {
		t.Fatal("old runtime base admission changed", err)
	}
	for _, role := range baseline.Groups {
		exec(t, c, "SET ROLE "+role)
		if err := baseline.VerifyForwardUpgrade(ctx, c); err != nil {
			t.Fatal(role, err)
		}
		expectDenied(t, c, "UPDATE operations.forward_upgrades SET artifact_sha256=repeat('a',64)")
		exec(t, c, "RESET ROLE")
	}
}
func TestForwardUpgradeRefusesTampering(t *testing.T) {
	const fn = "operations.provider_ogmios_session_admit(text,text,text,text,text,smallint,bigint,integer,integer,integer)"
	for _, mutation := range []string{
		"ALTER FUNCTION " + fn + " SECURITY INVOKER",
		"GRANT EXECUTE ON FUNCTION " + fn + " TO PUBLIC",
		"UPDATE operations.database_identity SET sha256=repeat('a',64)",
	} {
		t.Run(mutation, func(t *testing.T) {
			c := baseOnly(t)
			exec(t, c, mutation)
			if applied, err := baseline.ApplyProviderRecoveryUpgrade(context.Background(), c); err == nil || applied {
				t.Fatal("tampered base accepted")
			}
			var exists bool
			if err := c.QueryRow(context.Background(), "SELECT to_regclass('operations.forward_upgrades') IS NOT NULL").Scan(&exists); err != nil || exists {
				t.Fatal("partial upgrade", err)
			}
		})
	}
	for _, mutation := range []string{
		"UPDATE operations.forward_upgrades SET artifact_sha256=repeat('a',64)",
		"INSERT INTO operations.forward_upgrades SELECT 'unknown',artifact_sha256,base_sha256,installed_at FROM operations.forward_upgrades",
		"GRANT INSERT ON operations.forward_upgrades TO aggro_render_broker",
		"GRANT UPDATE(artifact_sha256) ON operations.forward_upgrades TO aggro_render_broker",
		"ALTER FUNCTION " + fn + " SECURITY INVOKER",
		"ALTER FUNCTION " + fn + " SET search_path=public",
		"ALTER FUNCTION " + fn + " STRICT",
	} {
		t.Run(mutation, func(t *testing.T) {
			c := fixture(t)
			applyPre(t, c)
			exec(t, c, mutation)
			if err := baseline.VerifyForwardUpgrade(context.Background(), c); err == nil {
				t.Fatal("tampering admitted")
			}
			if applied, err := baseline.ApplyProviderRecoveryUpgrade(context.Background(), c); err == nil || applied {
				t.Fatal("tampering silently repaired")
			}
		})
	}
}
func TestForwardUpgradeRejectsRuntimeAndFenceAndCancellation(t *testing.T) {
	c := baseOnly(t)
	ctx := context.Background()
	exec(t, c, "SET ROLE aggro_render_broker")
	if applied, err := baseline.ApplyProviderRecoveryUpgrade(ctx, c); err == nil || applied {
		t.Fatal("runtime upgraded")
	}
	exec(t, c, "RESET ROLE")
	// An existing maintenance lock prevents replacement, with no partial receipt.
	blocker, err := pgx.Connect(ctx, c.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	defer blocker.Close(ctx)
	exec(t, blocker, "SELECT pg_advisory_lock(1095191378)")
	if applied, err := baseline.ApplyProviderRecoveryUpgrade(ctx, c); err == nil || applied {
		t.Fatal("maintenance fence ignored")
	}
	exec(t, blocker, "SELECT pg_advisory_unlock(1095191378)")
	// Cancel while waiting on the baseline lock: transaction must roll back.
	exec(t, blocker, "SELECT pg_advisory_lock(1095191382)")
	bounded, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if applied, err := baseline.ApplyProviderRecoveryUpgrade(bounded, c); err == nil || applied {
		t.Fatal("canceled upgrade accepted")
	}
	exec(t, blocker, "SELECT pg_advisory_unlock(1095191382)")
	// pgx may close a canceled connection; read back on the independent owner.
	var exists bool
	if err := blocker.QueryRow(ctx, "SELECT to_regclass('operations.forward_upgrades') IS NOT NULL").Scan(&exists); err != nil || exists {
		t.Fatal("partial canceled upgrade", err)
	}
	if applied, err := baseline.ApplyProviderRecoveryUpgrade(ctx, blocker); err != nil || !applied {
		t.Fatal(applied, err)
	}
}

func TestForwardUpgradeConcurrentInstall(t *testing.T) {
	c := baseOnly(t)
	ctx := context.Background()
	second, err := pgx.Connect(ctx, c.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close(ctx)
	type result struct {
		applied bool
		err     error
	}
	results := make(chan result, 2)
	for _, conn := range []*pgx.Conn{c, second} {
		go func(conn *pgx.Conn) {
			applied, err := baseline.ApplyProviderRecoveryUpgrade(ctx, conn)
			results <- result{applied, err}
		}(conn)
	}
	n := 0
	for range 2 {
		r := <-results
		if r.err != nil {
			t.Fatal(r.err)
		}
		if r.applied {
			n++
		}
	}
	if n != 1 {
		t.Fatal("concurrent upgrade did not install exactly once", n)
	}
}
func TestForwardUpgradeRejectsChangedBodyAndRollsBackAfterDDL(t *testing.T) {
	c := baseOnly(t)
	ctx := context.Background()
	const fn = "operations.provider_ogmios_session_admit(text,text,text,text,text,smallint,bigint,integer,integer,integer)"
	// The DDL event trigger is a local fault-injection fixture: fail the receipt
	// table creation after CREATE OR REPLACE has executed in the same transaction.
	exec(t, c, `CREATE FUNCTION public.reject_upgrade_receipt() RETURNS event_trigger LANGUAGE plpgsql AS $$ BEGIN IF TG_TAG='CREATE TABLE' THEN RAISE EXCEPTION 'synthetic receipt failure'; END IF; END $$`)
	exec(t, c, `CREATE EVENT TRIGGER reject_upgrade_receipt ON ddl_command_end EXECUTE FUNCTION public.reject_upgrade_receipt()`)
	t.Cleanup(func() {
		c.Exec(ctx, "DROP EVENT TRIGGER IF EXISTS reject_upgrade_receipt")
		c.Exec(ctx, "DROP FUNCTION IF EXISTS public.reject_upgrade_receipt()")
	})
	var before, after string
	if err := c.QueryRow(ctx, "SELECT prosrc FROM pg_proc WHERE oid=$1::regprocedure", fn).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if applied, err := baseline.ApplyProviderRecoveryUpgrade(ctx, c); err == nil || applied {
		t.Fatal("injected DDL failure accepted")
	}
	if err := c.QueryRow(ctx, "SELECT prosrc FROM pg_proc WHERE oid=$1::regprocedure", fn).Scan(&after); err != nil || before != after {
		t.Fatal("function replacement escaped rollback", err)
	}
	exec(t, c, "DROP EVENT TRIGGER reject_upgrade_receipt")
	exec(t, c, "DROP FUNCTION public.reject_upgrade_receipt()")
	if applied, err := baseline.ApplyProviderRecoveryUpgrade(ctx, c); err != nil || !applied {
		t.Fatal(applied, err)
	}
	var definition string
	if err := c.QueryRow(ctx, "SELECT pg_get_functiondef($1::regprocedure)", fn).Scan(&definition); err != nil {
		t.Fatal(err)
	}
	exec(t, c, strings.Replace(definition, "recent[6]", "recent[7]", 1))
	if err := baseline.VerifyForwardUpgrade(ctx, c); err == nil {
		t.Fatal("changed quota body admitted")
	}
}

func TestForwardUpgradeRejectsRenamedFunctionArguments(t *testing.T) {
	c := fixture(t)
	apply(t, c)
	ctx := context.Background()
	const fn = "operations.provider_ogmios_session_admit(text,text,text,text,text,smallint,bigint,integer,integer,integer)"
	var definition string
	if err := c.QueryRow(ctx, "SELECT pg_get_functiondef($1::regprocedure)", fn).Scan(&definition); err != nil {
		t.Fatal(err)
	}
	// PostgreSQL forbids changing input names via CREATE OR REPLACE. Recreate
	// the same signature and exact body, altering only its input name contract.
	exec(t, c, "DROP FUNCTION "+fn)
	exec(t, c, strings.Replace(definition, "p_action text", "renamed_action text", 1))
	exec(t, c, "REVOKE ALL ON FUNCTION "+fn+" FROM PUBLIC")
	exec(t, c, "GRANT EXECUTE ON FUNCTION "+fn+" TO aggro_render_broker")
	if err := baseline.VerifyForwardUpgrade(ctx, c); err == nil {
		t.Fatal("renamed input contract accepted")
	}
}
