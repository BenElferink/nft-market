package releaserehearsal

import (
	"context"
	"testing"

	"github.com/benelferink/nft-market/backend/internal/testdb"
	"github.com/benelferink/nft-market/backend/registry"
)

func TestFreshBaselinePreservedReleaseCohort(t *testing.T) {
	p := testdb.Open(t)
	ctx := context.Background()
	watch, err := fixtureWatchHash(registry.Venues)
	if err != nil {
		t.Fatal(err)
	}
	if err = seed(ctx, p, watch); err != nil {
		t.Fatal(err)
	}
	before, err := captureCohort(ctx, p)
	if err != nil || before.rows < 10 {
		t.Fatal(before, err)
	}
	var intact bool
	err = p.QueryRow(ctx, `SELECT EXISTS(SELECT FROM fee_authorizations WHERE wallet_cbor='d8799f00ff' AND signed_cbor='d8799f1800ff' AND state='submitted' AND lease_token='synthetic-retained-claim') AND EXISTS(SELECT FROM chain_history_transactions WHERE reference_inputs IS NULL AND transaction_fee IS NULL) AND EXISTS(SELECT FROM chain_history_transactions WHERE reference_inputs='[]' AND transaction_fee='0') AND EXISTS(SELECT FROM sales WHERE price_lovelace='9007199254740993')`).Scan(&intact)
	if err != nil || !intact {
		t.Fatal("economic/original-byte/NULL continuity", err)
	}
	tx, err := p.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `UPDATE fee_authorizations SET signed_cbor='changed' WHERE quote_id='nft321-preserved-quote'`); err != nil {
		t.Fatal(err)
	}
	changed, err := captureCohort(ctx, tx)
	if err != nil || changed == before {
		t.Fatal("changed signed bytes escaped cohort digest", err)
	}
	if err = tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	after, err := captureCohort(ctx, p)
	if err != nil || after != before {
		t.Fatal("cohort changed", err)
	}
}
