package indexer

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestExpiredAssetFailureCannotUndoCompletion(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	seedCollection(t, e, p, 1, 100)
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE collections SET assets_complete=true WHERE policy_id=$1`, p); err != nil {
		t.Fatal(err)
	}
	j := claimWork(t, e, Work{Kind: "sync-asset", Policy: p, Unit: p + "41", Epoch: 1})
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE indexer_jobs SET locked_until=now()-interval '1 second' WHERE id=$1`, j.ID); err != nil {
		t.Fatal(err)
	}
	e.recordFailure(ctx, j, errors.New("late worker"))
	var complete bool
	var failures int
	if err := e.DB.Pool.QueryRow(ctx, `SELECT assets_complete,(SELECT count(*) FROM index_sync_failures) FROM collections WHERE policy_id=$1`, p).Scan(&complete, &failures); err != nil || !complete || failures != 0 {
		t.Fatalf("expired asset failure undid completion: complete=%v failures=%d error=%v", complete, failures, err)
	}
}
