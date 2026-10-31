package rehearsal

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/archive"
	"github.com/benelferink/nft-market/backend/internal/evidence"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/internal/testdb"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestFreshBaselinePreservesEconomicRecoveryAndOriginalBytes(t *testing.T) {
	p := testdb.Open(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := Seed(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := seedSQLObserver(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := seedProviderRecovery(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := checkProviderRecovery(ctx, p); err != nil {
		t.Fatal(err)
	}
	controls, err := recoveryMutationControls(ctx, p)
	if err != nil || len(controls) == 0 {
		t.Fatal(controls, err)
	}
	dir := t.TempDir()
	if err = os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	objects, err := OpenObjects(dir)
	if err != nil {
		t.Fatal(err)
	}
	db := &store.DB{Pool: p}
	if err = seedArchive(ctx, db, objects); err != nil {
		t.Fatal(err)
	}
	repository := &store.EvidenceArchive{DB: db, Objects: objects, Policy: archivePolicy}
	reader := archive.Reader{Repository: repository, Objects: objects, Policy: archivePolicy}
	for _, original := range archiveOriginals() {
		ref := evidence.Key{Network: "preview", Kind: original.kind, Hash: original.hash}
		stored, err := repository.Lookup(ctx, ref)
		if err != nil {
			t.Fatal(err)
		}
		got, err := reader.ReadArchived(ctx, ref, stored)
		if err != nil || got.Verify() != nil || got.Key != ref || !bytes.Equal(got.CBOR, original.raw) || got.Provenance.Source != "local-recovery-fixture" || got.Provenance.BlockHash != strings.Repeat("1", 64) || got.Provenance.TransactionIndex == nil || *got.Provenance.TransactionIndex != 2 {
			t.Fatalf("original archived bytes/provenance %s: %v", original.kind, err)
		}
		if original.kind == evidence.Datum {
			fresh, err := reader.ReadEvidence(ctx, ref)
			if err != nil || !bytes.Equal(fresh.CBOR, original.raw) {
				t.Fatal("cold reader differs", err)
			}
		}
		for _, mode := range []string{"version", "corruption", "missing"} {
			broken := reader
			broken.Objects = brokenObjects{objects, mode}
			if _, err = broken.ReadArchived(ctx, ref, stored); err == nil {
				t.Fatal("archive fault accepted", mode)
			}
		}

	}
	var coverage bool
	if err = p.QueryRow(ctx, `SELECT (SELECT count(*) FROM evidence_archive_manifests)=3 AND (SELECT count(*) FROM evidence_archive_observations)>4 AND (SELECT count(*) FROM evidence_archive_pins)>0 AND (SELECT count(*) FROM evidence_archive_dependencies)>0 AND (SELECT count(*) FROM evidence_archive_records WHERE hot_payload IS NULL)=2`).Scan(&coverage); err != nil || !coverage {
		t.Fatal("archive fixture coverage lost", err)
	}
	cfg := p.Config()
	cfg.MaxConns = 1
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, "SET ROLE aggro_render_broker")
		return err
	}
	runtime, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	result, err := continueProviderRecovery(ctx, p, runtime)
	if err != nil {
		t.Fatal(err)
	}
	if result.SubmissionDispatches != 1 || result.SubmissionAcknowledged || result.SubmissionRetrySafe || !result.StaleClaimRejected || !result.StaleOutcomeRejected {
		t.Fatalf("unsafe recovery: %+v", result)
	}
	if err = checkSemantics(ctx, p); err != nil {
		t.Fatal(err)
	}
}

type brokenObjects struct {
	archive.Objects
	mode string
}

func (b brokenObjects) Range(ctx context.Context, bucket, name, version string, offset, length uint64) (archive.Object, []byte, error) {
	o, p, err := b.Objects.Range(ctx, bucket, name, version, offset, length)
	if err != nil {
		return o, p, err
	}
	switch b.mode {
	case "version":
		o.VersionID = "wrong-version"
	case "corruption":
		if len(p) > 0 {
			p[0] ^= 0xff
		}
	case "missing":
		return archive.Object{}, nil, evidence.ErrUnavailable
	}
	return o, p, nil
}
