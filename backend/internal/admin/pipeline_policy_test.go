package admin

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestPipelinePolicyStoredCountsPreserveZeroUnknownAndContext(t *testing.T) {
	db := adminIntegrationDB(t)
	f := seedPipelineFixture(t, db)
	ctx := context.Background()
	unknown := "08" + strings.Repeat("c", 54)
	if _, err := db.Pool.Exec(ctx, `UPDATE collections SET asset_count=CASE WHEN policy_id=$1 THEN 7 ELSE 0 END,nft_count=CASE WHEN policy_id=$1 THEN 3 ELSE 0 END,on_chain_asset_count=CASE WHEN policy_id=$1 THEN 11 ELSE 0 END,assets_complete=policy_id=$2,body=body||'{"password":"SECRET"}' WHERE chain='cardano' AND policy_id IN($1,$2)`, f.Policy, f.Complete); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `INSERT INTO collections(chain,policy_id,body)VALUES('cardano',$1,'{}')`, unknown); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool.Exec(ctx, `SELECT console_observe.reconcile_grants()`); err != nil {
		t.Fatal(err)
	}
	web := diagnosticRoleDB(t, db, "aggro_console_web")
	check := func(key string, want []*float64, completeness string) {
		t.Helper()
		node, err := ReadPipelineDetail(ctx, web, pipelineID(pipelineIdentity{Kind: "policy", Key: key}))
		if err != nil {
			t.Fatal(err)
		}
		for i, name := range []string{"assetIdentities", "nftUnits", "assetUnits"} {
			got, ok := node.Metrics[name]
			if !ok || (got == nil) != (want[i] == nil) || (got != nil && *got != *want[i]) {
				t.Fatalf("stored %s: %v want%v", name, got, want[i])
			}
		}
		if node.Details["countsSource"] != "storedCatalog" || node.Details["countsCompleteness"] != completeness {
			t.Fatal("count context", node.Details)
		}
		raw, _ := json.Marshal(node)
		if strings.Contains(string(raw), "SECRET") || strings.Contains(string(raw), "countsMeasuredAt") {
			t.Fatal("unsafe or misleading count evidence", string(raw))
		}
	}
	number := func(n float64) *float64 { return &n }
	check(f.Policy, []*float64{number(7), number(3), number(11)}, "partial")
	check(f.Complete, []*float64{number(0), number(0), number(0)}, "complete")
	check(unknown, []*float64{nil, nil, nil}, "unknown")
	// The stored aggregates deliberately differ from current asset rows. Reading
	// the hierarchy must not silently replace them with a live per-policy COUNT.
	var assetRows int
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM assets WHERE chain='cardano' AND policy_id=$1`, f.Policy).Scan(&assetRows); err != nil || assetRows != 0 {
		t.Fatal(assetRows, err)
	}
	page, err := ReadPipelineChildren(ctx, web, pipelineID(pipelineIdentity{Kind: "shard", Key: "0"}), "", "", 100)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, node := range page.Items {
		if node.ID == pipelineID(pipelineIdentity{Kind: "policy", Key: f.Policy}) {
			found = true
			if node.Metrics["assetUnits"] == nil || *node.Metrics["assetUnits"] != 11 {
				t.Fatal("tree and inspector disagree")
			}
		}
	}
	if !found {
		t.Fatal("policy missing from hierarchy")
	}
	window, err := ReadPipelineDetail(ctx, web, pipelineID(pipelineIdentity{Kind: "window", Key: "catalog-window"}))
	if err != nil || window.Details["countsSource"] != nil {
		t.Fatal("counts leaked into unrelated node", err)
	}
}

type policyEvidenceTx struct {
	pgx.Tx
	queries int
	keys    int
}

func (tx *policyEvidenceTx) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	tx.queries++
	tx.keys = len(args[0].([]string))
	return tx.Tx.Query(ctx, sql, args...)
}

func TestPipelinePolicyCountsAreBatchedAfterPageAndReadOnly(t *testing.T) {
	db := adminIntegrationDB(t)
	seedPipelineFixture(t, db)
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `INSERT INTO collections(chain,policy_id,asset_count,nft_count,on_chain_asset_count,body)
 SELECT 'cardano','04'||lpad(to_hex(g),54,'0'),g,g,g,'{}' FROM generate_series(1,103)g`); err != nil {
		t.Fatal(err)
	}
	web := diagnosticRoleDB(t, db, "aggro_console_web")
	page, err := ReadPipelineChildren(ctx, web, pipelineID(pipelineIdentity{Kind: "shard", Key: "0"}), "", "", 100)
	if err != nil || len(page.Items) != 100 || page.NextCursor == nil {
		t.Fatalf("bounded policy page: %d %v", len(page.Items), err)
	}
	for _, node := range page.Items {
		if _, ok := node.Metrics["assetIdentities"]; !ok {
			t.Fatal("unenriched policy page")
		}
	}
	err = readOnly(ctx, web, func(raw pgx.Tx) error {
		tx := &policyEvidenceTx{Tx: raw}
		if err := enrichPipelinePolicies(ctx, tx, page.Items); err != nil {
			return err
		}
		if tx.queries != 1 || tx.keys != 100 {
			t.Fatalf("expected one100-key bounded lookup, got%d queries/%d keys", tx.queries, tx.keys)
		}
		tooMany := append([]PipelineNode{}, page.Items...)
		tooMany = append(tooMany, PipelineNode{ID: pipelineID(pipelineIdentity{Kind: "policy", Key: "fc" + strings.Repeat("a", 54)}), Kind: "policy"})
		if err := enrichPipelinePolicies(ctx, tx, tooMany); !errors.Is(err, ErrInvalidObservationRequest) || tx.queries != 1 {
			t.Fatalf("oversized enrichment reached database: %v", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var rawRead, safeRead, safeWrite bool
	if err := db.Pool.QueryRow(ctx, `SELECT has_table_privilege('aggro_console_web','public.collections','SELECT'),has_table_privilege('aggro_console_web','console_observe.pipeline_policy_evidence','SELECT'),has_table_privilege('aggro_console_web','console_observe.pipeline_policy_evidence','UPDATE')`).Scan(&rawRead, &safeRead, &safeWrite); err != nil || rawRead || !safeRead || safeWrite {
		t.Fatalf("policy evidence grants: raw%t safe%t write%t %v", rawRead, safeRead, safeWrite, err)
	}
	_, err = web.Pool.Exec(ctx, `UPDATE console_observe.pipeline_policy_evidence SET asset_units=0 WHERE key=$1`, "04"+strings.Repeat("0", 53)+"1")
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Fatal("policy evidence mutation not denied", err)
	}
}
