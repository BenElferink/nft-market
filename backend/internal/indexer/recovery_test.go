package indexer

import (
	"context"
	"encoding/json"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestParkedGapRetriesWithCurrentEpochAndDoesNotRewindCursor(t *testing.T) {
	e := integrationEngine(t)
	ctx := context.Background()
	p := strings.Repeat("a", 56)
	seedCollection(t, e, p, 2, 100)
	old := time.Now().Add(-31 * time.Minute).UnixMilli()
	body := store.Document{"policyId": p, "epoch": 1, "window": store.Document{"createdAfter": 1, "createdBefore": 50}}
	if _, err := e.DB.Pool.Exec(ctx, `INSERT INTO index_sync_failures(id,chain,pipeline,entity_type,entity_key,policy_id,reason,retryable,attempts,first_failed_at,last_failed_at,body) VALUES('parked','cardano','chain','policy_window','parked',$1,'policy_window_parked',true,1,$2,$2,$3::jsonb)`, p, old, store.JSON(body)); err != nil {
		t.Fatal(err)
	}
	if _, err := e.DB.Pool.Exec(ctx, `UPDATE collections SET catalog_gap_parked=true,body=body||'{"catalogGapParked":true}' WHERE policy_id=$1`, p); err != nil {
		t.Fatal(err)
	}
	if err := e.DB.WithTx(ctx, func(tx pgx.Tx) error { return e.retryGaps(ctx, tx) }); err != nil {
		t.Fatal(err)
	}
	job, err := e.Queue.Claim(ctx, "chain-indexer-policy")
	if err != nil || job == nil {
		t.Fatalf("gap retry missing %v %v", job, err)
	}
	var work Work
	if err = json.Unmarshal(job.Payload, &work); err != nil {
		t.Fatal(err)
	}
	if work.Epoch != 2 || work.Start != 1 || work.End != 50 || work.GapID != "parked" {
		t.Fatalf("gap retry lost bounds/current epoch %+v", work)
	}
	e.Provider.Config.KupoURL = "https://kupo.fixture"
	e.Provider.Config.OgmiosURL = "https://ogmios.fixture"
	e.Provider.HTTP = &http.Client{Transport: checkpointTransport(t, mockUpstreams(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "ogmios.fixture" {
			return upstreamJSON(store.Document{"result": store.Document{"slot": 10000}}), nil
		}
		if r.URL.Query().Get("created_after") != "1" || r.URL.Query().Get("created_before") != "50" {
			t.Errorf("parked gap bounds changed %s", r.URL)
		}
		return upstreamJSON([]any{}), nil
	}))}
	if err = e.Process(ctx, job); err != nil {
		t.Fatal(err)
	}
	row, err := e.DB.Collection(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	if store.Number(row, "catalogCursorSlot") != 100 || row["catalogGapParked"] != false {
		t.Errorf("gap recovery state %s", store.JSON(row))
	}
	var resolved, retryable bool
	if err = e.DB.Pool.QueryRow(ctx, `SELECT resolved_at IS NOT NULL,retryable FROM index_sync_failures WHERE id='parked'`).Scan(&resolved, &retryable); err != nil || !resolved || retryable {
		t.Fatalf("failure not resolved=%v retryable=%v error=%v", resolved, retryable, err)
	}
}
