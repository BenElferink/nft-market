package main

import (
	"context"
	"strings"
	"testing"

	"github.com/benelferink/nft-market/backend/baseline"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/internal/testdb"
)

func TestRenderActiveRequiresMetadataIndexBeforeIngestion(t *testing.T) {
	db := &store.DB{Pool: testdb.Open(t)}
	ctx := context.Background()
	// Invalid source/archive configuration must never be reached while the
	// bounded metadata repair prerequisite is missing.
	t.Setenv("EVIDENCE_ARCHIVE_ENABLED", "true")
	t.Setenv("EVIDENCE_ARCHIVE_BUCKET", "")
	c := config.Config{BrokerMode: config.BrokerActive, HistorySource: "adder"}
	err := runRenderBroker(ctx, ctx, db, c)
	if err == nil || !strings.Contains(err.Error(), "required metadata datum paging index") {
		t.Fatalf("active ingestion did not fail at its index prerequisite: %v", err)
	}
	var jobs int
	if err := db.Pool.QueryRow(ctx, `SELECT count(*) FROM indexer_jobs`).Scan(&jobs); err != nil || jobs != 0 {
		t.Fatalf("missing prerequisite started work: %d %v", jobs, err)
	}
}

func TestRenderActiveRequiresTraitFacetTablesBeforeIngestion(t *testing.T) {
	db := &store.DB{Pool: testdb.Open(t)}
	ctx := context.Background()
	conn, err := db.Pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = baseline.InstallMetadataDatumIndex(ctx, conn.Conn())
	conn.Release()
	if err != nil {
		t.Fatal(err)
	}
	mustExec(t, db.Pool, `DROP TABLE catalogue.collection_trait_facets,catalogue.collection_trait_facet_sets`)
	t.Setenv("EVIDENCE_ARCHIVE_ENABLED", "true")
	t.Setenv("EVIDENCE_ARCHIVE_BUCKET", "")
	err = runRenderBroker(ctx, ctx, db, config.Config{BrokerMode: config.BrokerActive, HistorySource: "adder"})
	if err == nil || !strings.Contains(err.Error(), "required collection trait facet tables") {
		t.Fatalf("active ingestion did not fail at its facet prerequisite: %v", err)
	}
}
