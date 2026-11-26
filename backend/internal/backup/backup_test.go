package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/baseline"
	"github.com/benelferink/nft-market/backend/internal/objectstore"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type memoryObjects struct {
	data map[string][]byte
	fail bool
}

func (m *memoryObjects) Put(ctx context.Context, key string, r io.ReadSeeker, size int64, sha, mime string) (objectstore.Locator, error) {
	b, e := io.ReadAll(r)
	if e != nil {
		return objectstore.Locator{}, e
	}
	if int64(len(b)) != size {
		return objectstore.Locator{}, errors.New("size")
	}
	return m.PutBytes(ctx, key, b, mime)
}
func (m *memoryObjects) PutBytes(_ context.Context, key string, b []byte, _ string) (objectstore.Locator, error) {
	if m.fail {
		return objectstore.Locator{}, errors.New("synthetic upload failure")
	}
	h := sha256.Sum256(b)
	l := objectstore.Locator{Bucket: "test-backups", Key: key, VersionID: "opaque-version+fixture", SHA256: hex.EncodeToString(h[:]), Size: int64(len(b))}
	if m.data == nil {
		m.data = map[string][]byte{}
	}
	m.data[key] = append([]byte{}, b...)
	return l, nil
}
func (m *memoryObjects) Copy(_ context.Context, l objectstore.Locator, w io.Writer) error {
	b, ok := m.data[l.Key]
	if !ok {
		return errors.New("missing")
	}
	h := sha256.Sum256(b)
	if int64(len(b)) != l.Size || hex.EncodeToString(h[:]) != l.SHA256 {
		return errors.New("checksum")
	}
	_, e := w.Write(b)
	return e
}

func TestReconstructRejectsChangedChunkAndAggregate(t *testing.T) {
	objects := &memoryObjects{}
	ctx := context.Background()
	part, _ := objects.PutBytes(ctx, "database/day/id/part-000000.dump", []byte("original sql archive"), "")
	m := Manifest{Version: 1, ID: "c09e5322-5483-476f-a719-fd177811db66", DatabaseIdentity: baseline.Identity, SchemaChecksum: strings.Repeat("a", 64), SnapshotAt: time.Now(), Format: "postgresql-18-custom", DumpSHA256: part.SHA256, DumpBytes: part.Size, Chunks: []objectstore.Locator{part}}
	raw, _ := json.Marshal(m)
	loc, _ := objects.PutBytes(ctx, "database/day/id/manifest.json", raw, "")
	f, e := Reconstruct(ctx, objects, loc)
	if e != nil {
		t.Fatal(e)
	}
	name := f.Name()
	got, _ := io.ReadAll(f)
	f.Close()
	os.Remove(name)
	if !bytes.Equal(got, []byte("original sql archive")) {
		t.Fatal("changed bytes")
	}
	objects.data[part.Key][0] ^= 1
	if _, e = Reconstruct(ctx, objects, loc); e == nil {
		t.Fatal("changed object accepted")
	}
	objects.data[part.Key][0] ^= 1
	m.DumpSHA256 = strings.Repeat("0", 64)
	raw, _ = json.Marshal(m)
	loc, _ = objects.PutBytes(ctx, loc.Key, raw, "")
	if _, e = Reconstruct(ctx, objects, loc); e == nil {
		t.Fatal("wrong aggregate accepted")
	}
	m.DumpSHA256 = part.SHA256
	m.Chunks = append(m.Chunks, part)
	m.DumpBytes *= 2
	raw, _ = json.Marshal(m)
	loc, _ = objects.PutBytes(ctx, loc.Key, raw, "")
	if _, e = Reconstruct(ctx, objects, loc); e == nil {
		t.Fatal("duplicate chunk accepted")
	}
}
func TestBoundedDumpWriter(t *testing.T) {
	var b bytes.Buffer
	w := &boundedWriter{Writer: &b, remaining: 3}
	if _, e := w.Write([]byte("four")); e == nil || b.Len() != 0 {
		t.Fatal("bound ignored")
	}
}

func TestPostgreSQL18SnapshotBackupAndRestore(t *testing.T) {
	raw := os.Getenv("BACKUP_TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("disposable PG18 backup fixture not provided")
	}
	u, e := url.Parse(raw)
	if e != nil || u.Hostname() != "127.0.0.1" || u.Path != "/aggro_backup_ci" || u.RawQuery != "" {
		t.Fatal("refuse non-disposable backup target")
	}
	bin := os.Getenv("BACKUP_TEST_CLIENT_BIN")
	if !filepath.IsAbs(bin) {
		t.Fatal("PG18 clients required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	owner, e := pgx.Connect(ctx, raw)
	if e != nil {
		t.Fatal("fixture unavailable")
	}
	defer owner.Close(ctx)
	if e = baseline.ProvisionGroups(ctx, owner); e != nil {
		t.Fatal(e)
	}
	if _, err := baseline.Install(ctx, owner); err != nil {
		t.Fatal(err)
	}
	password := "backup_fixture_password_0123456789_ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	if e = baseline.ProvisionLogin(ctx, owner, "aggro_render_backup", password); e != nil {
		t.Fatal(e)
	}
	u.User = url.UserPassword("aggro_render_backup_login", password)
	pc, e := pgxpool.ParseConfig(u.String())
	if e != nil {
		t.Fatal(e)
	}
	pc.MaxConns = 1
	pc.ConnConfig.RuntimeParams = map[string]string{"search_path": baseline.SearchPath}
	pool, e := pgxpool.NewWithConfig(ctx, pc)
	if e != nil {
		t.Fatal(e)
	}
	defer pool.Close()
	hash := strings.Repeat("a", 64)
	_, e = owner.Exec(ctx, `INSERT INTO application.media(object_bucket,id,content_type,object_key,object_version_id,content_hash,size_bytes) VALUES('fixture-media','fixture','image/png','media/fixture','before+version',$1,4)`, hash)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = owner.Exec(ctx, `WITH f AS (INSERT INTO catalogue.collection_trait_facets VALUES('cardano','policy','Trait','Value',3))
	 INSERT INTO catalogue.collection_trait_facet_sets VALUES('cardano','policy',now())`); e != nil {
		t.Fatal(e)
	}
	objects := &memoryObjects{}
	var locked bool
	if e = owner.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, lockID).Scan(&locked); e != nil || !locked {
		t.Fatal("synthetic lock unavailable")
	}
	_, e = Run(ctx, pool, objects, Options{Bucket: "test-backups", Prefix: "database/", MaxBytes: 1, Dump: func(context.Context, *pgx.Conn, string, io.Writer) error { return nil }})
	if !errors.Is(e, ErrBusy) {
		t.Fatal("overlapping backup admitted", e)
	}
	_, _ = owner.Exec(ctx, `SELECT pg_advisory_unlock($1)`, lockID)
	dumps := 0
	opts := Options{VerifyReference: func(context.Context, objectstore.Locator) error { return nil }, Bucket: "test-backups", Prefix: "database/", MaxBytes: 32 << 20, Dump: func(ctx context.Context, c *pgx.Conn, snapshot string, w io.Writer) error {
		dumps++
		if _, e := owner.Exec(ctx, `UPDATE application.media SET object_version_id='after+version' WHERE id='fixture'`); e != nil {
			return e
		}
		return pgDump(ctx, filepath.Join(bin, "pg_dump"), c, snapshot, w, true)
	}}
	// The dump streams in chunks: it must not need any writable temp directory.
	opts.chunkBytes = 16 << 10
	tmp := os.Getenv("TMPDIR")
	t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "missing"))
	result, e := Run(ctx, pool, objects, opts)
	t.Setenv("TMPDIR", tmp)
	if e != nil {
		t.Fatal(e)
	}
	var m ManifestV2
	if e = json.Unmarshal(objects.data[result.Manifest.Key], &m); e != nil || m.Version != 2 {
		t.Fatal("not a v2 manifest", e)
	}
	refs, e := readAll(objects, result.Manifest)
	if e != nil || len(refs) != 1 || refs[0].VersionID != "before+version" || refs[0].Bucket != "fixture-media" {
		t.Fatal("object references did not share snapshot", e)
	}
	if len(m.Chunks) < 2 {
		t.Fatal("streamed dump did not exercise multiple chunks", len(m.Chunks))
	}
	if result.SourceReferences != len(refs) || result.Chunks != len(m.Chunks) || result.DumpBytes != m.DumpBytes || result.DumpBytes < 1 || result.ReferenceSegments != len(m.ReferenceSegments) || result.NewReferences == nil || *result.NewReferences != 1 {
		t.Fatal("receipt sizes do not match the manifest", result)
	}
	again, e := Run(ctx, pool, objects, opts)
	if e != nil || !again.AlreadyComplete || again.ID != result.ID || dumps != 1 {
		t.Fatal("daily retry was not idempotent", e)
	}
	var pins int
	if e = owner.QueryRow(ctx, `SELECT count(*) FROM operations.backup_object_versions WHERE backup_id=$1`, result.ID).Scan(&pins); e != nil || pins != len(refs)+len(m.Chunks)+len(m.ReferenceSegments)+1 {
		t.Fatal("retention pins missing", e)
	}
	file, e := Reconstruct(ctx, objects, result.Manifest)
	if e != nil {
		t.Fatal(e)
	}
	defer os.Remove(file.Name())
	defer file.Close()
	// Actual PG18 custom-format restore into a separate, empty synthetic database.
	_, e = owner.Exec(ctx, `CREATE DATABASE aggro_backup_restore_ci`)
	if e != nil {
		t.Fatal(e)
	}
	restoreURL, _ := url.Parse(raw)
	restoreURL.Path = "/aggro_backup_restore_ci"
	restoreCfg, e := pgx.ParseConfig(restoreURL.String())
	if e != nil {
		t.Fatal(e)
	}
	cmd := exec.CommandContext(ctx, filepath.Join(bin, "pg_restore"), "--exit-on-error", "--no-owner", "--no-privileges", "--dbname=aggro_backup_restore_ci", file.Name())
	cmd.Env = []string{"PGHOST=127.0.0.1", "PGPORT=" + u.Port(), "PGUSER=" + restoreCfg.User, "PGPASSWORD=" + restoreCfg.Password, "PGSSLMODE=disable", "PGGSSENCMODE=disable", "PGPASSFILE=/dev/null"}
	cmd.Stderr = io.Discard
	if e = cmd.Run(); e != nil {
		t.Fatal("real PG18 restore failed", e)
	}
	restored, e := pgx.Connect(ctx, restoreURL.String())
	if e != nil {
		t.Fatal("restore database unavailable")
	}
	defer restored.Close(ctx)
	var version, identity string
	if e = restored.QueryRow(ctx, `SELECT object_version_id FROM application.media WHERE id='fixture'`).Scan(&version); e != nil || version != "before+version" {
		t.Fatal("restored SQL did not share object snapshot", e)
	}
	if e = restored.QueryRow(ctx, `SELECT identity FROM operations.database_identity`).Scan(&identity); e != nil || identity != baseline.Identity {
		t.Fatal("restored schema identity missing", e)
	}
	// The immutable base checksum alone is insufficient: the forward receipt and
	// exact replacement body must survive the same real dump/restore snapshot.
	var upgrade, artifact, sourceBody, restoredBody string
	if e = restored.QueryRow(ctx, `SELECT id,artifact_sha256 FROM operations.forward_upgrades WHERE id=$1`, baseline.ProviderRecoveryUpgrade).Scan(&upgrade, &artifact); e != nil || upgrade != baseline.ProviderRecoveryUpgrade || artifact != baseline.ProviderRecoveryUpgradeSHA256() {
		t.Fatal("restored forward receipt differs", e)
	}
	// A post-retirement dump carries both receipts and no console reference.
	var receipts int
	var consolePresent bool
	if e = restored.QueryRow(ctx, `SELECT (SELECT count(*) FROM operations.forward_upgrades WHERE id IN ($1,$2)),to_regnamespace('console_observe') IS NOT NULL OR EXISTS(SELECT FROM pg_roles WHERE rolname LIKE 'aggro\_render\_console%')`, baseline.ProviderRecoveryUpgrade, baseline.ConsoleRetirementUpgrade).Scan(&receipts, &consolePresent); e != nil || receipts != 2 || consolePresent {
		t.Fatal("restored retirement state differs", receipts, consolePresent, e)
	}
	// The restricted backup login could read, and so dump, the additive tables.
	var facetRow string
	if e = restored.QueryRow(ctx, `SELECT f.trait||'='||f.value||'#'||f.count FROM catalogue.collection_trait_facets f JOIN catalogue.collection_trait_facet_sets s USING (chain,policy_id)`).Scan(&facetRow); e != nil || facetRow != "Trait=Value#3" {
		t.Fatal("restored facet rows differ", facetRow, e)
	}
	const recoveryFunction = "operations.provider_ogmios_session_admit(text,text,text,text,text,smallint,bigint,integer,integer,integer)"
	if e = owner.QueryRow(ctx, `SELECT prosrc FROM pg_proc WHERE oid=$1::regprocedure`, recoveryFunction).Scan(&sourceBody); e != nil {
		t.Fatal(e)
	}
	if e = restored.QueryRow(ctx, `SELECT prosrc FROM pg_proc WHERE oid=$1::regprocedure`, recoveryFunction).Scan(&restoredBody); e != nil || sourceBody != restoredBody {
		t.Fatal("restored recovery function differs", e)
	}
	// --no-privileges deliberately leaves grants uninstalled; no runtime-ready
	// claim is permitted until the separate restore capability stage reapplies them.
	if e = baseline.VerifyForwardUpgrade(ctx, restored); e == nil {
		t.Fatal("restore without restricted grants admitted")
	}
	// Failed uploads cannot produce complete receipts or retention proof.
	_, _ = owner.Exec(ctx, `UPDATE operations.backup_runs SET started_at=started_at-interval '1 day' WHERE id=$1`, result.ID)
	objects.fail = true
	if _, e = Run(ctx, pool, objects, opts); e == nil || !strings.Contains(e.Error(), "reference segment 0 upload failed") {
		t.Fatal("upload failure accepted or unclassified", e)
	}
	objects.fail = false
	opts.VerifyReference = nil
	if _, e = Run(ctx, pool, objects, opts); e == nil {
		t.Fatal("unverified source version accepted")
	}
	// A failed HEAD fails the run before pg_dump starts, so no chunk is written (#306).
	before := dumps
	opts.VerifyReference = func(context.Context, objectstore.Locator) error { return errors.New("missing") }
	if _, e = Run(ctx, pool, objects, opts); e == nil || e.Error() != "pinned source object verification failed" || dumps != before {
		t.Fatal("failed source HEAD reached the dump", e, dumps-before)
	}
	opts.VerifyReference = func(context.Context, objectstore.Locator) error { return nil }
	opts.MaxBytes = 1
	if _, e = Run(ctx, pool, objects, opts); e == nil || !strings.Contains(e.Error(), "exceeded the 1 byte output bound") {
		t.Fatal("oversized dump accepted or unclassified", e)
	}
	var complete, failed int
	if e = owner.QueryRow(ctx, `SELECT count(*) FILTER(WHERE state='complete'),count(*) FILTER(WHERE state='failed') FROM operations.backup_runs`).Scan(&complete, &failed); e != nil || complete != 1 || failed != 4 {
		t.Fatal("incomplete run misreported", e)
	}
}
