package store

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/archive"
	"github.com/benelferink/nft-market/backend/internal/archive/archivetest"
	"github.com/benelferink/nft-market/backend/internal/evidence"
	"github.com/benelferink/nft-market/backend/internal/testsupport"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/blake2b"
)

func archiveDB(t *testing.T) (*EvidenceArchive, *archivetest.Memory) {
	t.Helper()
	db := &DB{Pool: testsupport.ObjectDatabase(t)}
	objects := &archivetest.Memory{}
	a := &EvidenceArchive{DB: db, Objects: objects, Policy: archive.Policy{Bucket: "private-evidence-test", Prefix: "evidence/", Network: "mainnet"}, LegacyReadsReady: true}
	return a, objects
}
func originalDatum(t *testing.T, raw []byte, txHash string) (evidence.Payload, archive.Context) {
	t.Helper()
	hash := blake2b.Sum256(raw)
	index := uint32(0)
	p, err := evidence.Capture(evidence.Key{Network: "mainnet", Kind: evidence.Datum, Hash: hex.EncodeToString(hash[:])}, raw, evidence.Provenance{Source: "retained-fixture", BlockHash: strings.Repeat("c", 64), TransactionIndex: &index})
	if err != nil {
		t.Fatal(err)
	}
	return p, archive.Context{Reason: "history", BlockSlot: 100, TransactionID: txHash, Outref: txHash + "#0", ObservedAt: time.Now().UTC()}
}
func captureArchive(t *testing.T, a *EvidenceArchive, p evidence.Payload, c archive.Context) int64 {
	t.Helper()
	var id int64
	if err := a.DB.WithTx(context.Background(), func(tx pgx.Tx) error { var err error; id, err = a.Capture(context.Background(), tx, p, c); return err }); err != nil {
		t.Fatal(err)
	}
	return id
}
func runArchive(t *testing.T, a *EvidenceArchive) {
	t.Helper()
	if done, err := (archive.Worker{Repository: a, Objects: a.Objects, Policy: a.Policy}).RunOnce(context.Background()); !done || err != nil {
		t.Fatal(done, err)
	}
}
func ageArchive(t *testing.T, a *EvidenceArchive) {
	t.Helper()
	if _, err := a.DB.Pool.Exec(context.Background(), `UPDATE evidence_archive_records SET captured_at=now()-interval '31 days'`); err != nil {
		t.Fatal(err)
	}
}
func proveArchive(t *testing.T, a *EvidenceArchive, id string) {
	t.Helper()
	rows, err := a.DB.Pool.Query(context.Background(), `SELECT sha256 FROM evidence_archive_manifests ORDER BY sha256`)
	if err != nil {
		t.Fatal(err)
	}
	hashes := []string{}
	for rows.Next() {
		var h string
		if err = rows.Scan(&h); err != nil {
			t.Fatal(err)
		}
		hashes = append(hashes, h)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	if err = a.RecordBackup(context.Background(), id, archive.Digest([]byte(id)), hashes, time.Now(), time.Now().Add(7*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err = a.ProveRestore(context.Background(), id); err != nil {
		t.Fatal(err)
	}
}
func insertLegacyDatum(t *testing.T, a *EvidenceArchive, p evidence.Payload, txHash string, spent bool) {
	t.Helper()
	var slot any
	if spent {
		slot = int64(200)
	}
	_, err := a.DB.Pool.Exec(context.Background(), `INSERT INTO chain_history_outputs(outref,transaction_id,output_index,address,created_slot,spent_slot,units,body,created_tx_index) VALUES($1,$2,0,'watched-fixture',100,$3,'{}',$4,0)`, txHash+"#0", txHash, slot, JSON(Document{"transaction_id": txHash, "output_index": 0, "datum_hash": p.Key.Hash, "created_at": Document{"slot_no": 100, "header_hash": strings.Repeat("c", 64)}}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.DB.Pool.Exec(context.Background(), `INSERT INTO chain_history_datums(hash,cbor) VALUES($1,$2)`, p.Key.Hash, hex.EncodeToString(p.CBOR)); err != nil {
		t.Fatal(err)
	}
}
func TestArchiveOutboxIsAtomicAndImmutable(t *testing.T) {
	a, _ := archiveDB(t)
	ctx := context.Background()
	p, c := originalDatum(t, []byte{0x18, 0x01}, strings.Repeat("a", 64))
	sentinel := errors.New("rollback-source")
	err := a.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if _, err := a.Capture(ctx, tx, p, c); err != nil {
			return err
		}
		return sentinel
	})
	if !errors.Is(err, sentinel) {
		t.Fatal(err)
	}
	var count int
	if err = a.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM evidence_archive_outbox`).Scan(&count); err != nil || count != 0 {
		t.Fatal("orphaned outbox", count, err)
	}
	id := captureArchive(t, a, p, c)
	if again := captureArchive(t, a, p, c); again != id {
		t.Fatal("duplicate identity", id, again)
	}
	bad, _ := evidence.Capture(p.Key, []byte{2}, p.Provenance)
	if err = a.DB.WithTx(ctx, func(tx pgx.Tx) error { _, err := a.Capture(ctx, tx, bad, c); return err }); !errors.Is(err, archive.ErrConflict) {
		t.Fatal("changed original accepted", err)
	}
	runArchive(t, a)
	if _, err = a.DB.Pool.Exec(ctx, `UPDATE evidence_archive_records SET metadata=metadata||'{"schemaVersion":2}' WHERE id=$1`, id); err == nil {
		t.Fatal("mutable original provenance")
	}
	if _, err = a.DB.Pool.Exec(ctx, `UPDATE evidence_archive_manifests SET pack_version_id='999'`); err == nil {
		t.Fatal("mutable manifest")
	}
}

type archiveCommitCrash struct {
	*EvidenceArchive
	crash bool
}

func (r *archiveCommitCrash) Complete(ctx context.Context, b archive.Batch, m archive.Manifest, raw []byte, name string, obj archive.Object) error {
	if r.crash {
		return errors.New("fixture process crash before commit")
	}
	return r.EvidenceArchive.Complete(ctx, b, m, raw, name, obj)
}
func TestArchiveSQLCrashRecoveryAndNoObjectIOInTransaction(t *testing.T) {
	a, objects := archiveDB(t)
	ctx := context.Background()
	p, c := originalDatum(t, []byte{0x18, 0x01}, strings.Repeat("a", 64))
	captureArchive(t, a, p, c)
	objects.BeforeRange = func() {
		var n int
		if err := a.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND state='idle in transaction'`).Scan(&n); err != nil || n != 0 {
			t.Fatalf("object I/O held SQL transaction: %d %v", n, err)
		}
	}
	r := &archiveCommitCrash{EvidenceArchive: a, crash: true}
	w := archive.Worker{Repository: r, Objects: objects, Policy: a.Policy}
	if _, err := w.RunOnce(ctx); err == nil {
		t.Fatal("crash accepted")
	}
	var verified int
	if err := a.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM evidence_archive_records WHERE locator IS NOT NULL`).Scan(&verified); err != nil || verified != 0 {
		t.Fatal("verified before SQL commit", verified, err)
	}
	if objects.Count() != 2 {
		t.Fatal("crash did not leave recoverable objects")
	}
	if _, err := a.DB.Pool.Exec(ctx, `UPDATE evidence_archive_batches SET lease_until=now()-interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	r.crash = false
	if _, err := w.RunOnce(ctx); err != nil {
		t.Fatal(err)
	}
	if objects.Count() != 2 {
		t.Fatal("restart duplicated immutable objects")
	}
	if done, err := w.RunOnce(ctx); err != nil || done {
		t.Fatal("duplicate verified outbox delivered", done, err)
	}
}
func TestArchiveSelectiveDatumsRetentionAndHydration(t *testing.T) {
	a, objects := archiveDB(t)
	ctx := context.Background()
	p, _ := originalDatum(t, []byte{0x18, 0x01}, strings.Repeat("a", 64))
	insertLegacyDatum(t, a, p, strings.Repeat("a", 64), true)
	// An unrelated original is not eligible for selective collection.
	other, _ := originalDatum(t, []byte{2}, strings.Repeat("b", 64))
	if _, err := a.DB.Pool.Exec(ctx, `INSERT INTO chain_history_datums(hash,cbor) VALUES($1,$2)`, other.Key.Hash, hex.EncodeToString(other.CBOR)); err != nil {
		t.Fatal(err)
	}
	if _, count, err := a.EnqueueHistoricalDatums(ctx, "", 64); err != nil || count != 1 {
		t.Fatal(count, err)
	}
	runArchive(t, a)
	ageArchive(t, a)
	plan, err := a.PlanRetention(ctx, 0, 64)
	if err != nil || len(plan.Candidates) != 1 || plan.Candidates[0].Hold != "backup-or-restore-unproven" {
		t.Fatal(plan, err)
	}
	if _, err = a.Evict(ctx, []int64{plan.Candidates[0].ID}); !errors.Is(err, archive.ErrDisabled) {
		t.Fatal("default enabled", err)
	}
	proveArchive(t, a, "local-backup-1")
	a.EvictionEnabled = true
	plan, err = a.PlanRetention(ctx, 0, 64)
	if err != nil || plan.EligibleBytes != int64(len(p.CBOR)) || plan.ProvisionedDiskReclaimed != 0 {
		t.Fatal(plan, err)
	}
	if n, err := a.Evict(ctx, []int64{plan.Candidates[0].ID}); err != nil || n != int64(len(p.CBOR)) {
		t.Fatal(n, err)
	}
	var cold bool
	if err = a.DB.Pool.QueryRow(ctx, `SELECT cbor IS NULL FROM chain_history_datums WHERE hash=$1`, p.Key.Hash).Scan(&cold); err != nil || !cold {
		t.Fatal("legacy original not evicted", cold, err)
	}
	got, err := a.ReadEvidence(ctx, p.Key)
	if err != nil || !bytes.Equal(got.CBOR, p.CBOR) {
		t.Fatal("read-through changed bytes", got, err)
	}
	release, err := a.PinHistoricalDatums(ctx, []string{p.Key.Hash})
	if err != nil {
		t.Fatal(err)
	}
	plan, err = a.PlanRetention(ctx, 0, 64)
	if err != nil || plan.Candidates[0].Hold != "dependency-pin" {
		t.Fatal("read not pinned", plan, err)
	}
	release()
	if n, err := a.Evict(ctx, []int64{plan.Candidates[0].ID}); err != nil || n != int64(len(p.CBOR)) {
		t.Fatal("released reader cannot re-evict", n, err)
	}
	stored, err := a.Lookup(ctx, p.Key)
	if err != nil {
		t.Fatal(err)
	}
	objects.Corrupt(a.Policy.Bucket, stored.Locator.Object)
	if raw, err := a.ReadEvidence(ctx, p.Key); err == nil || len(raw.CBOR) > 0 {
		t.Fatal("corruption returned evidence", err)
	}
	if _, err = a.PinHistoricalDatums(ctx, []string{p.Key.Hash}); err == nil {
		t.Fatal("corruption hydrated source")
	}
}
func TestArchivePinRaceAndDependencyClosure(t *testing.T) {
	a, objects := archiveDB(t)
	ctx := context.Background()
	p, c := originalDatum(t, []byte{1}, strings.Repeat("a", 64))
	id := captureArchive(t, a, p, c)
	child, cc := originalDatum(t, []byte{2}, strings.Repeat("b", 64))
	childID := captureArchive(t, a, child, cc)
	runArchive(t, a)
	ageArchive(t, a)
	proveArchive(t, a, "local-backup-race")
	a.EvictionEnabled = true
	once := true
	objects.BeforeRange = func() {
		if !once {
			return
		}
		once = false
		if err := a.DB.WithTx(ctx, func(tx pgx.Tx) error { return a.Pin(ctx, tx, "pending-submission", "intent:one", []int64{id}) }); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := a.Evict(ctx, []int64{id}); err != nil || n != 0 {
		t.Fatal("pin lost race", n, err)
	}
	objects.BeforeRange = nil
	if err := a.DB.WithTx(ctx, func(tx pgx.Tx) error { return a.Depend(ctx, tx, id, childID) }); err != nil {
		t.Fatal(err)
	}
	plan, err := a.PlanRetention(ctx, 0, 64)
	if err != nil {
		t.Fatal(err)
	}
	for _, candidate := range plan.Candidates {
		if candidate.Hold != "dependency-pin" {
			t.Fatal("transitive pin lost", candidate)
		}
	}
	if err = a.Unpin(ctx, "pending-submission", "intent:one"); err != nil {
		t.Fatal(err)
	}
	if n, err := a.Evict(ctx, []int64{childID}); err != nil || n != int64(len(child.CBOR)) {
		t.Fatal(n, err)
	}
	// A new edge must inspect the full child closure, even with a hot child.
	grand, gc := originalDatum(t, []byte{3}, strings.Repeat("d", 64))
	grandID := captureArchive(t, a, grand, gc)
	if err = a.DB.WithTx(ctx, func(tx pgx.Tx) error { return a.Depend(ctx, tx, grandID, id) }); !errors.Is(err, archive.ErrNeedsHydration) {
		t.Fatal("cold descendant accepted", err)
	}
	if err = a.DB.WithTx(ctx, func(tx pgx.Tx) error { return a.Pin(ctx, tx, "replay", "restart:one", []int64{id}) }); !errors.Is(err, archive.ErrNeedsHydration) {
		t.Fatal("cold replay dependency accepted", err)
	}
}
func TestArchiveInferredLiveRootsProtectNativeComponentsAndChildren(t *testing.T) {
	a, _ := archiveDB(t)
	ctx := context.Background()
	txHash := strings.Repeat("a", 64)
	index := uint32(0)
	p, err := evidence.Capture(evidence.Key{Network: "mainnet", Kind: evidence.TransactionBody, Hash: txHash}, []byte{0x80}, evidence.Provenance{Source: "original-body", BlockHash: strings.Repeat("c", 64), TransactionIndex: &index})
	if err != nil {
		t.Fatal(err)
	}
	id := captureArchive(t, a, p, archive.Context{Reason: "history", BlockSlot: 100, TransactionID: txHash, ObservedAt: time.Now().UTC()})
	child, c := originalDatum(t, []byte{2}, strings.Repeat("b", 64))
	childID := captureArchive(t, a, child, c)
	if err = a.DB.WithTx(ctx, func(tx pgx.Tx) error { return a.Depend(ctx, tx, id, childID) }); err != nil {
		t.Fatal(err)
	}
	insertLegacyDatum(t, a, child, txHash, false)
	runArchive(t, a)
	ageArchive(t, a)
	proveArchive(t, a, "local-live-backup")
	plan, err := a.PlanRetention(ctx, 0, 64)
	if err != nil || len(plan.Candidates) != 2 {
		t.Fatal(plan, err)
	}
	for _, c := range plan.Candidates {
		if c.Hold != "dependency-pin" {
			t.Fatal("derived live closure not pinned", c)
		}
	}
	var guarded bool
	if err = a.DB.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_trigger WHERE tgrelid='index_sync_failures'::regclass AND tgname='evidence_archive_guard')`).Scan(&guarded); err != nil || !guarded {
		t.Fatal("failure race unguarded", guarded, err)
	}
}
func TestArchiveOldRecoveryManifestRemainsReadable(t *testing.T) {
	a, objects := archiveDB(t)
	ctx := context.Background()
	p, c := originalDatum(t, []byte{0x18, 0x01}, strings.Repeat("a", 64))
	captureArchive(t, a, p, c)
	runArchive(t, a)
	page, digest, err := a.ExportRecoveryPage(ctx, 0, 64)
	if err != nil {
		t.Fatal(err)
	}
	var changed ArchiveRecoveryPage
	if err = json.Unmarshal(page, &changed); err != nil {
		t.Fatal(err)
	}
	for hash, m := range changed.Manifests {
		m.VersionID = "different-version"
		changed.Manifests[hash] = m
	}
	wrong, _ := json.Marshal(changed)
	if err = a.RestoreRecoveryPage(ctx, wrong, archive.Digest(wrong)); err == nil {
		t.Fatal("recovery accepted wrong manifest object version")
	}
	proveArchive(t, a, "older-local-backup")
	other, oc := originalDatum(t, []byte{2}, strings.Repeat("b", 64))
	captureArchive(t, a, other, oc)
	runArchive(t, a)
	before := objects.Count()
	// Simulate restoring older SQL archive references, with newer objects retained.
	if _, err = a.DB.Pool.Exec(ctx, `TRUNCATE evidence_archive_records,evidence_archive_manifests,evidence_archive_batches CASCADE`); err != nil {
		t.Fatal(err)
	}
	if err = a.RestoreRecoveryPage(ctx, page, digest); err != nil {
		t.Fatal(err)
	}
	restored, err := a.ReadEvidence(ctx, p.Key)
	if err != nil || !bytes.Equal(restored.CBOR, p.CBOR) {
		t.Fatal("older manifest lost", restored, err)
	}
	if _, err = a.ReadEvidence(ctx, other.Key); !errors.Is(err, evidence.ErrUnavailable) {
		t.Fatal("newer reference invented in old restore", err)
	}
	if objects.Count() != before {
		t.Fatal("backup restore deleted object versionIds")
	}
}

func TestArchiveOriginalPositionConflictsAndDatumReuse(t *testing.T) {
	a, _ := archiveDB(t)
	ctx := context.Background()
	index := uint32(1)
	txHash := strings.Repeat("a", 64)
	p, err := evidence.Capture(evidence.Key{Network: "mainnet", Kind: evidence.TransactionBody, Hash: txHash}, []byte{0x80}, evidence.Provenance{Source: "original-source", BlockHash: strings.Repeat("c", 64), TransactionIndex: &index})
	if err != nil {
		t.Fatal(err)
	}
	c := archive.Context{Reason: "history", BlockSlot: 100, TransactionID: txHash, ObservedAt: time.Now().UTC()}
	captureArchive(t, a, p, c)
	other := p
	other.Provenance.BlockHash = strings.Repeat("d", 64)
	if err = a.DB.WithTx(ctx, func(tx pgx.Tx) error { _, err := a.Capture(ctx, tx, other, c); return err }); !errors.Is(err, archive.ErrConflict) {
		t.Fatal("wrong original block accepted", err)
	}
	other = p
	second := uint32(2)
	other.Provenance.TransactionIndex = &second
	if err = a.DB.WithTx(ctx, func(tx pgx.Tx) error { _, err := a.Capture(ctx, tx, other, c); return err }); !errors.Is(err, archive.ErrConflict) {
		t.Fatal("wrong original ordinal accepted", err)
	}
	datum, dc := originalDatum(t, []byte{0x18, 0x01}, strings.Repeat("b", 64))
	id := captureArchive(t, a, datum, dc)
	dc.TransactionID = strings.Repeat("e", 64)
	dc.Outref = dc.TransactionID + "#1"
	dc.ObservedAt = time.Now().UTC()
	datum.Provenance.BlockHash = strings.Repeat("f", 64)
	if reused := captureArchive(t, a, datum, dc); reused != id {
		t.Fatal("datum reuse duplicated bytes")
	}
	var n int
	if err = a.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM evidence_archive_observations WHERE record_id=$1`, id).Scan(&n); err != nil || n != 2 {
		t.Fatal("datum dependency origin lost", n, err)
	}
}
func TestArchiveRecoveryClaimIsBoundToNetwork(t *testing.T) {
	a, _ := archiveDB(t)
	ctx := context.Background()
	p, c := originalDatum(t, []byte{1}, strings.Repeat("a", 64))
	p.Key.Network = "preview"
	if err := a.DB.WithTx(ctx, func(tx pgx.Tx) error { _, err := CaptureEvidence(ctx, tx, p, c); return err }); err != nil {
		t.Fatal(err)
	}
	preview := *a
	preview.Policy.Network = "preview"
	first, err := preview.Claim(ctx)
	if err != nil || first == nil {
		t.Fatal(first, err)
	}
	if _, err = a.DB.Pool.Exec(ctx, `UPDATE evidence_archive_batches SET lease_until=now()-interval '1 second'`); err != nil {
		t.Fatal(err)
	}
	if wrong, err := a.Claim(ctx); err != nil || wrong != nil {
		t.Fatal("cross-network batch claimed", wrong, err)
	}
	second, err := preview.Claim(ctx)
	if err != nil || second == nil || second.ID != first.ID || second.Token <= first.Token {
		t.Fatal("same-network restart not recovered", second, err)
	}
}

func TestArchiveHydrationAndWitnessUseSameRowLockOrder(t *testing.T) {
	a, _ := archiveDB(t)
	ctx := context.Background()
	p, _ := originalDatum(t, []byte{0x18, 0x01}, strings.Repeat("a", 64))
	insertLegacyDatum(t, a, p, strings.Repeat("a", 64), true)
	if _, _, err := a.EnqueueHistoricalDatums(ctx, "", 64); err != nil {
		t.Fatal(err)
	}
	runArchive(t, a)
	ageArchive(t, a)
	proveArchive(t, a, "lock-order-backup")
	a.EvictionEnabled = true
	plan, err := a.PlanRetention(ctx, 0, 64)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.Evict(ctx, []int64{plan.Candidates[0].ID}); err != nil {
		t.Fatal(err)
	}
	witness, err := a.DB.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer witness.Rollback(ctx)
	if _, err = witness.Exec(ctx, `SET LOCAL lock_timeout='500ms'; SELECT id FROM evidence_archive_guard WHERE id=1 FOR SHARE`); err != nil {
		t.Fatal(err)
	}
	var hash string
	if err = witness.QueryRow(ctx, `SELECT hash FROM chain_history_datums WHERE hash=$1 FOR UPDATE`, p.Key.Hash).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	type result struct {
		release func()
		err     error
	}
	done := make(chan result, 1)
	go func() {
		release, err := a.PinHistoricalDatums(ctx, []string{p.Key.Hash})
		done <- result{release: release, err: err}
	}()
	// Wait only for the bounded fixture interleaving, not an uncontrolled watcher.
	waiting := false
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err = a.DB.Pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_stat_activity WHERE datname=current_database() AND wait_event_type='Lock' AND query LIKE '%chain_history_datums%')`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !waiting {
		_ = witness.Rollback(ctx)
		t.Fatal("hydration never reached source-row lock")
	}
	// The source owner can reach its archive mirror while hydration waits for the
	// source row. An archive->source lock inversion would time out right here.
	if _, err = witness.Exec(ctx, `UPDATE chain_history_datums SET cbor=$2 WHERE hash=$1`, p.Key.Hash, hex.EncodeToString(p.CBOR)); err != nil {
		_ = witness.Rollback(ctx)
		t.Fatal("hydration inverted witness row order", err)
	}
	if err = witness.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatal(r.err)
		}
		r.release()
	case <-time.After(2 * time.Second):
		t.Fatal("hydration did not resume after witness commit")
	}
}

// NFT-461: discovery may hold the next datum row for its whole commit. The pass
// must neither wait on it nor move the keyset past it, and must still succeed.
func TestArchiveRunDefersBusyDatumSelection(t *testing.T) {
	a, _ := archiveDB(t)
	ctx := context.Background()
	p, _ := originalDatum(t, []byte{0x18, 0x01}, strings.Repeat("a", 64))
	insertLegacyDatum(t, a, p, strings.Repeat("a", 64), false)
	holder, err := a.DB.Pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Rollback(ctx)
	if _, err = holder.Exec(ctx, `SELECT FROM chain_history_datums WHERE hash=$1 FOR UPDATE`, p.Key.Hash); err != nil {
		t.Fatal(err)
	}
	if _, count, err := a.EnqueueHistoricalDatums(ctx, "", 64); !errors.Is(err, ErrDatumSelectionBusy) || count != 0 {
		t.Fatal("busy datum row was not deferred", count, err)
	}
	if err = a.RunArchiveOnce(ctx); err != nil {
		t.Fatal(err)
	}
	var after string
	if err = a.DB.Pool.QueryRow(ctx, `SELECT after_hash FROM evidence_archive_selection WHERE name='datum-selection:mainnet'`).Scan(&after); err != nil || after != "" {
		t.Fatal("busy pass moved the keyset", after, err)
	}
	if err = holder.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if _, count, err := a.EnqueueHistoricalDatums(ctx, after, 64); err != nil || count != 1 {
		t.Fatal("deferred datum was not selected later", count, err)
	}
}
