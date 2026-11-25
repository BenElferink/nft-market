package baseline

import (
	"strings"
	"testing"
)

// The revert artifact must restore the exact base body; the upgrade must
// differ from it only by the reclaim branch.
func TestUTxORPCReclaimArtifactsMatchBase(t *testing.T) {
	original := originalSessionAdmitBody()
	if got := recoveryBody(utxorpcReclaimRevertSQL); got != original {
		t.Fatal("revert artifact differs from the base function body")
	}
	upgraded := recoveryBody(utxorpcReclaimSQL)
	if upgraded == original || !strings.Contains(upgraded, "'automatic-expiry'") || !strings.Contains(upgraded, "interval '30 seconds'") {
		t.Fatal("upgrade artifact lacks the reclaim branch")
	}
	head := func(sql string) string { h, _, _ := strings.Cut(sql, "AS $_$"); return h }
	if head(utxorpcReclaimSQL) != head(utxorpcReclaimRevertSQL) {
		t.Fatal("upgrade and revert declare different function headers")
	}
	if strings.Count(utxorpcReclaimSQL, "CREATE ") != 1 || strings.Count(utxorpcReclaimRevertSQL, "CREATE ") != 1 {
		t.Fatal("artifacts must replace exactly one function")
	}
}
