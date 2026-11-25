package baseline_test

import (
	"context"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/baseline"
	"github.com/jackc/pgx/v5"
)

const sessionAdmit = "operations.provider_session_admit(text,text,text,text,text,smallint,bigint,integer,integer,integer)"

func sessionAdmitSource(t *testing.T, c *pgx.Conn) string {
	t.Helper()
	var src string
	if err := c.QueryRow(context.Background(), "SELECT prosrc FROM pg_proc WHERE oid=$1::regprocedure", sessionAdmit).Scan(&src); err != nil {
		t.Fatal(err)
	}
	return src
}

func TestUTxORPCReclaimUpgradeReceiptAndRevert(t *testing.T) {
	c := fixture(t)
	applyPre(t, c)
	ctx := context.Background()
	base := sessionAdmitSource(t, c)
	if err := baseline.VerifyUTxORPCReclaim(ctx, c); err == nil {
		t.Fatal("missing reclaim receipt admitted")
	}
	for _, want := range []bool{true, false} {
		if applied, err := baseline.ApplyUTxORPCReclaim(ctx, c); err != nil || applied != want {
			t.Fatal(applied, err)
		}
	}
	if got := receipts(t, c); strings.Count(got, "\n") != 1 || !strings.Contains(got, baseline.UTxORPCReclaimUpgrade+"|"+baseline.UTxORPCReclaimSHA256()+"|") {
		t.Fatal("reclaim receipt not recorded", got)
	}
	if sessionAdmitSource(t, c) == base {
		t.Fatal("function not replaced")
	}
	if err := baseline.VerifyIdentity(ctx, c); err != nil {
		t.Fatal("base identity changed", err)
	}
	for _, role := range baseline.Groups {
		exec(t, c, "SET ROLE "+role)
		if err := baseline.VerifyForwardUpgrade(ctx, c); err != nil {
			t.Fatal(role, err)
		}
		expectDenied(t, c, "DELETE FROM operations.forward_upgrades")
		exec(t, c, "RESET ROLE")
	}
	// Console retirement still applies on top of the reclaim receipt.
	if applied, err := retire(c); err != nil || !applied {
		t.Fatal("retirement after reclaim", applied, err)
	}
	if err := baseline.VerifyUTxORPCReclaim(ctx, c); err != nil {
		t.Fatal(err)
	}
	for _, want := range []bool{true, false} {
		if reverted, err := baseline.RevertUTxORPCReclaim(ctx, c); err != nil || reverted != want {
			t.Fatal(reverted, err)
		}
	}
	if sessionAdmitSource(t, c) != base {
		t.Fatal("revert did not restore the base body")
	}
	if got := receipts(t, c); strings.Contains(got, baseline.UTxORPCReclaimUpgrade) {
		t.Fatal("revert kept the receipt", got)
	}
	if err := baseline.VerifyForwardUpgrade(ctx, c); err != nil {
		t.Fatal("reverted database refused", err)
	}
	if applied, err := baseline.ApplyUTxORPCReclaim(ctx, c); err != nil || !applied {
		t.Fatal("reapply after revert", applied, err)
	}
}

func TestUTxORPCReclaimFreshInstall(t *testing.T) {
	c := fixture(t)
	apply(t, c)
	if err := baseline.VerifyUTxORPCReclaim(context.Background(), c); err != nil {
		t.Fatal("fresh install lacks the reclaim upgrade", err)
	}
}

func TestUTxORPCReclaimUpgradeRefusals(t *testing.T) {
	ctx := context.Background()
	t.Run("no forward receipt", func(t *testing.T) {
		c := baseOnly(t)
		applied, err := baseline.ApplyUTxORPCReclaim(ctx, c)
		if applied {
			t.Fatal("applied without the recovery receipt")
		}
		wantRefusal(t, err, "receipt-mismatch")
	})
	for _, mutation := range []string{
		"ALTER FUNCTION " + sessionAdmit + " SECURITY INVOKER",
		"GRANT EXECUTE ON FUNCTION " + sessionAdmit + " TO PUBLIC",
		"ALTER FUNCTION " + sessionAdmit + " SET search_path=public",
	} {
		t.Run("pre "+mutation, func(t *testing.T) {
			c := fixture(t)
			applyPre(t, c)
			exec(t, c, mutation)
			applied, err := baseline.ApplyUTxORPCReclaim(ctx, c)
			if applied {
				t.Fatal("changed base function replaced")
			}
			wantRefusal(t, err, "function-mismatch")
			if got := receipts(t, c); strings.Contains(got, baseline.UTxORPCReclaimUpgrade) {
				t.Fatal("partial upgrade", got)
			}
		})
	}
	t.Run("unexpected prior body", func(t *testing.T) {
		c := fixture(t)
		applyPre(t, c)
		var definition string
		if err := c.QueryRow(ctx, "SELECT pg_get_functiondef($1::regprocedure)", sessionAdmit).Scan(&definition); err != nil {
			t.Fatal(err)
		}
		exec(t, c, strings.Replace(definition, "RETURN NEXT;\nEND", "RETURN NEXT; -- changed\nEND", 1))
		applied, err := baseline.ApplyUTxORPCReclaim(ctx, c)
		if applied {
			t.Fatal("unexpected body replaced")
		}
		wantRefusal(t, err, "function-mismatch")
	})
	for _, mutation := range []string{
		"ALTER FUNCTION " + sessionAdmit + " SECURITY INVOKER",
		"GRANT EXECUTE ON FUNCTION " + sessionAdmit + " TO aggro_render_api",
		"UPDATE operations.forward_upgrades SET artifact_sha256=repeat('a',64) WHERE id='utxorpc-expiry-reclaim-v1'",
		"INSERT INTO operations.forward_upgrades SELECT 'unknown',artifact_sha256,base_sha256,installed_at FROM operations.forward_upgrades WHERE id='utxorpc-expiry-reclaim-v1'",
	} {
		t.Run("post "+mutation, func(t *testing.T) {
			c := fixture(t)
			applyPre(t, c)
			if applied, err := baseline.ApplyUTxORPCReclaim(ctx, c); err != nil || !applied {
				t.Fatal(applied, err)
			}
			exec(t, c, mutation)
			if err := baseline.VerifyForwardUpgrade(ctx, c); err == nil {
				t.Fatal("tampering admitted")
			}
			if applied, err := baseline.ApplyUTxORPCReclaim(ctx, c); err == nil || applied {
				t.Fatal("tampering silently repaired")
			}
			if reverted, err := baseline.RevertUTxORPCReclaim(ctx, c); err == nil || reverted {
				t.Fatal("tampered state reverted")
			}
		})
	}
	t.Run("changed reclaim body", func(t *testing.T) {
		c := fixture(t)
		applyPre(t, c)
		if applied, err := baseline.ApplyUTxORPCReclaim(ctx, c); err != nil || !applied {
			t.Fatal(applied, err)
		}
		var definition string
		if err := c.QueryRow(ctx, "SELECT pg_get_functiondef($1::regprocedure)", sessionAdmit).Scan(&definition); err != nil {
			t.Fatal(err)
		}
		exec(t, c, strings.Replace(definition, "hour_reclaims<6", "hour_reclaims<60", 1))
		if err := baseline.VerifyForwardUpgrade(ctx, c); err == nil {
			t.Fatal("changed reclaim budget admitted")
		}
	})
	t.Run("runtime role", func(t *testing.T) {
		c := fixture(t)
		applyPre(t, c)
		exec(t, c, "SET ROLE aggro_render_broker")
		applied, err := baseline.ApplyUTxORPCReclaim(ctx, c)
		exec(t, c, "RESET ROLE")
		if applied {
			t.Fatal("runtime upgraded")
		}
		wantRefusal(t, err, "owner-required")
	})
}
