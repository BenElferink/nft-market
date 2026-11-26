package backup

import (
	"context"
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
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestDailyResultJSONUnchanged(t *testing.T) {
	raw, err := json.Marshal(Result{})
	var fields map[string]json.RawMessage
	if err != nil || json.Unmarshal(raw, &fields) != nil || len(fields) != 3 || fields["qualification"] != nil {
		t.Fatalf("daily JSON changed: %s", raw)
	}
}

func TestPostgreSQL18QualificationBackup(t *testing.T) {
	raw := os.Getenv("BACKUP_TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("disposable PG18 backup fixture not provided")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() != "127.0.0.1" || u.Path != "/aggro_backup_ci" || u.RawQuery != "" {
		t.Fatal("refuse non-disposable backup target")
	}
	bin := os.Getenv("BACKUP_TEST_CLIENT_BIN")
	if !filepath.IsAbs(bin) {
		t.Fatal("PG18 clients required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	admin, err := pgx.Connect(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	if _, err = admin.Exec(ctx, `CREATE DATABASE aggro_qualification_ci`); err != nil {
		t.Fatal(err)
	}
	u.Path = "/aggro_qualification_ci"
	owner, err := pgx.Connect(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close(ctx)
	if err = baseline.ProvisionGroups(ctx, owner); err != nil {
		t.Fatal(err)
	}
	if _, err := baseline.Install(ctx, owner); err != nil {
		t.Fatal(err)
	}
	password := "backup_fixture_password_0123456789_ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	if err = baseline.ProvisionLogin(ctx, owner, "aggro_render_backup", password); err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword("aggro_render_backup_login", password)
	config, err := pgxpool.ParseConfig(u.String())
	if err != nil {
		t.Fatal(err)
	}
	config.MaxConns = 1
	config.ConnConfig.RuntimeParams = map[string]string{"search_path": baseline.SearchPath}
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	execSQL := func(q string, args ...any) {
		t.Helper()
		if _, err := owner.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	execSQL(`INSERT INTO application.media(object_bucket,id,content_type,object_key,object_version_id,content_hash,size_bytes) VALUES('fixture-media','qualification','image/png','media/fixture','before+version',$1,4)`, strings.Repeat("a", 64))
	objects := &memoryObjects{}
	dumps := 0
	opts := Options{Bucket: "test-backups", Prefix: "database/", MaxBytes: 32 << 20, QualificationID: uuid.NewString(), VerifyReference: func(context.Context, objectstore.Locator) error { return nil }, Dump: func(ctx context.Context, c *pgx.Conn, snapshot string, w io.Writer) error {
		dumps++
		// Change the source after exported snapshot acquisition. Both the dump and
		// manifest must still retain before+version.
		if _, err := owner.Exec(ctx, `UPDATE application.media SET object_version_id='after+version' WHERE id='qualification'`); err != nil {
			return err
		}
		return pgDump(ctx, filepath.Join(bin, "pg_dump"), c, snapshot, w, true)
	}}
	t.Run("qualification shares daily lock", func(t *testing.T) {
		execSQL(`SELECT pg_advisory_lock($1)`, lockID)
		_, err := Run(ctx, pool, objects, opts)
		execSQL(`SELECT pg_advisory_unlock($1)`, lockID)
		if !errors.Is(err, ErrBusy) || dumps != 0 {
			t.Fatal("lock not preserved", err)
		}
	})
	result, err := Run(ctx, pool, objects, opts)
	if err != nil {
		t.Fatal(err)
	}
	if result.ID != opts.QualificationID || result.AlreadyComplete || result.Manifest.Key != "database/qualification/"+result.ID+"/manifest.json" || result.Qualification == nil {
		t.Fatal("qualification identity/proof missing")
	}
	var manifest ManifestV2
	if err = json.Unmarshal(objects.data[result.Manifest.Key], &manifest); err != nil || manifest.Version != 2 {
		t.Fatal("not a v2 manifest", err)
	}
	refs, err := readAll(objects, result.Manifest)
	if err != nil || len(refs) != 1 || refs[0].VersionID != "before+version" || !result.Qualification.SnapshotAt.Equal(manifest.SnapshotAt) {
		t.Fatal("snapshot proof mismatch", err)
	}
	// The first backup pins its one reference, its chunks, its segment and its manifest.
	if result.NewReferences == nil || *result.NewReferences != 1 || result.ReferenceSegments != 1 || result.Qualification.Pins != len(manifest.Chunks)+3 || result.Qualification.SourceReferences != 1 {
		t.Fatal("v2 receipt mismatch", result)
	}
	t.Run("actual snapshot restores before concurrent mutation", func(t *testing.T) {
		file, err := Reconstruct(ctx, objects, result.Manifest)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		defer os.Remove(file.Name())
		execSQL(`CREATE DATABASE aggro_qualification_restore_ci`)
		ownerConfig, err := pgx.ParseConfig(raw)
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(ctx, filepath.Join(bin, "pg_restore"), "--exit-on-error", "--no-owner", "--no-privileges", "--dbname=aggro_qualification_restore_ci", file.Name())
		cmd.Env = []string{"PGHOST=127.0.0.1", "PGPORT=" + u.Port(), "PGUSER=" + ownerConfig.User, "PGPASSWORD=" + ownerConfig.Password, "PGSSLMODE=disable", "PGGSSENCMODE=disable", "PGPASSFILE=/dev/null"}
		cmd.Stderr = io.Discard
		if err = cmd.Run(); err != nil {
			t.Fatal("actual qualification restore", err)
		}
		restoredURL, _ := url.Parse(raw)
		restoredURL.Path = "/aggro_qualification_restore_ci"
		restored, err := pgx.Connect(ctx, restoredURL.String())
		if err != nil {
			t.Fatal(err)
		}
		defer restored.Close(ctx)
		var version string
		if err = restored.QueryRow(ctx, `SELECT object_version_id FROM application.media WHERE id='qualification'`).Scan(&version); err != nil || version != "before+version" {
			t.Fatal("snapshot changed", err)
		}
	})
	t.Run("completed qualification repeats exact committed proof", func(t *testing.T) {
		again, err := Run(ctx, pool, objects, opts)
		a, _ := json.Marshal(result.Qualification)
		b, _ := json.Marshal(again.Qualification)
		if err != nil || !again.AlreadyComplete || again.ID != result.ID || again.Manifest != result.Manifest || string(a) != string(b) || dumps != 1 {
			t.Fatal("qualification replay", err)
		}
	})
	t.Run("changed manifest refuses without new dump", func(t *testing.T) {
		objects.data[result.Manifest.Key][0] ^= 1
		_, err := Run(ctx, pool, objects, opts)
		objects.data[result.Manifest.Key][0] ^= 1
		if err == nil || dumps != 1 {
			t.Fatal("modified manifest accepted")
		}
	})
	t.Run("completed ID refuses different object scope", func(t *testing.T) {
		for _, scope := range [][2]string{{"other-backups", "database/"}, {"test-backups", "other/"}} {
			changed := opts
			changed.Bucket = scope[0]
			changed.Prefix = scope[1]
			if _, err := Run(ctx, pool, objects, changed); err == nil || dumps != 1 {
				t.Fatal("qualification scope collision accepted")
			}
		}
	})
	t.Run("changed SQL pin hash refuses at identical count", func(t *testing.T) {
		pin := manifest.Chunks[0]
		execSQL(`UPDATE operations.backup_object_versions SET sha256=$3 WHERE backup_id=$1 AND object_key=$2`, result.ID, pin.Key, strings.Repeat("0", 64))
		if _, err := Run(ctx, pool, objects, opts); err == nil {
			t.Fatal("changed pin accepted")
		}
		execSQL(`UPDATE operations.backup_object_versions SET sha256=$3 WHERE backup_id=$1 AND object_key=$2`, result.ID, pin.Key, pin.SHA256)
	})
	t.Run("missing and extra SQL pins refuse", func(t *testing.T) {
		pin := manifest.Chunks[0]
		execSQL(`DELETE FROM operations.backup_object_versions WHERE backup_id=$1 AND object_key=$2`, result.ID, pin.Key)
		if _, err := Run(ctx, pool, objects, opts); err == nil {
			t.Fatal("missing pin accepted")
		}
		execSQL(`INSERT INTO operations.backup_object_versions VALUES($1,$2,$3,$4,$5)`, result.ID, pin.Bucket, pin.Key, pin.VersionID, pin.SHA256)
		execSQL(`INSERT INTO operations.backup_object_versions VALUES($1,'test-backups','unexpected','unexpected',$2)`, result.ID, strings.Repeat("a", 64))
		if _, err := Run(ctx, pool, objects, opts); err == nil {
			t.Fatal("extra pin accepted")
		}
		execSQL(`DELETE FROM operations.backup_object_versions WHERE backup_id=$1 AND object_key='unexpected'`, result.ID)
	})
	t.Run("changed or missing reference pin refuses", func(t *testing.T) {
		ref := refs[0]
		execSQL(`UPDATE operations.backup_object_versions SET sha256=$3 WHERE backup_id=$1 AND object_key=$2`, result.ID, ref.Key, strings.Repeat("0", 64))
		if _, err := Run(ctx, pool, objects, opts); err == nil || err.Error() != "conflicting backup pin" {
			t.Fatal("changed reference pin accepted", err)
		}
		execSQL(`DELETE FROM operations.backup_object_versions WHERE backup_id=$1 AND object_key=$2`, result.ID, ref.Key)
		if _, err := Run(ctx, pool, objects, opts); err == nil || err.Error() != "backup pins incomplete" {
			t.Fatal("unretained reference accepted", err)
		}
		execSQL(`INSERT INTO operations.backup_object_versions VALUES($1,$2,$3,$4,$5)`, result.ID, ref.Bucket, ref.Key, ref.VersionID, ref.SHA256)
		if _, err := Run(ctx, pool, objects, opts); err != nil || dumps != 1 {
			t.Fatal("restored pins refused", err)
		}
	})
	daily := opts
	daily.QualificationID = ""
	dailyResult, err := Run(ctx, pool, objects, daily)
	if err != nil || dailyResult.AlreadyComplete || dailyResult.ID == result.ID || dailyResult.Qualification != nil || dumps != 2 {
		t.Fatal("qualification suppressed daily snapshot", err)
	}
	t.Run("daily replay excludes newer qualification", func(t *testing.T) {
		newer := opts
		newer.QualificationID = uuid.NewString()
		if _, err := Run(ctx, pool, objects, newer); err != nil {
			t.Fatal(err)
		}
		again, err := Run(ctx, pool, objects, daily)
		if err != nil || !again.AlreadyComplete || again.ID != dailyResult.ID || dumps != 3 {
			t.Fatal("daily scope changed", err)
		}
	})
	t.Run("daily ID cannot become qualification", func(t *testing.T) {
		collision := opts
		collision.QualificationID = dailyResult.ID
		if _, err := Run(ctx, pool, objects, collision); err == nil || dumps != 3 {
			t.Fatal("daily UUID collision accepted")
		}
	})
	t.Run("pending and failed attempts never repeat", func(t *testing.T) {
		for _, state := range []string{"pending", "failed"} {
			attempt := opts
			attempt.QualificationID = uuid.NewString()
			execSQL(`INSERT INTO operations.backup_runs(id,database_identity,bucket,object_key,state) VALUES($1,'aggro-render-v1','test-backups',$2,$3)`, attempt.QualificationID, "database/qualification/"+attempt.QualificationID+"/manifest.json", state)
			if _, err := Run(ctx, pool, objects, attempt); err == nil || dumps != 3 {
				t.Fatal("incomplete UUID re-executed", state)
			}
		}
	})
	t.Run("upload failure stays failed and cannot retry UUID", func(t *testing.T) {
		attempt := opts
		attempt.QualificationID = uuid.NewString()
		objects.fail = true
		_, err := Run(ctx, pool, objects, attempt)
		objects.fail = false
		if err == nil {
			t.Fatal("upload failure accepted")
		}
		previous := dumps
		if _, err := Run(ctx, pool, objects, attempt); err == nil || dumps != previous {
			t.Fatal("failed upload repeated")
		}
	})
	t.Run("deferred commit failure has no complete receipt or pins", func(t *testing.T) {
		attempt := opts
		attempt.QualificationID = uuid.NewString()
		execSQL(`CREATE FUNCTION operations.fixture_reject_completion() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.state='complete' THEN RAISE EXCEPTION 'fixture commit rejection'; END IF; RETURN NEW; END $$`)
		execSQL(`CREATE CONSTRAINT TRIGGER fixture_reject_completion AFTER UPDATE ON operations.backup_runs DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION operations.fixture_reject_completion()`)
		_, err := Run(ctx, pool, objects, attempt)
		execSQL(`DROP TRIGGER fixture_reject_completion ON operations.backup_runs`)
		if err == nil {
			t.Fatal("failed commit accepted")
		}
		var state string
		var pins int
		if err := owner.QueryRow(ctx, `SELECT state,(SELECT count(*) FROM operations.backup_object_versions WHERE backup_id=$1) FROM operations.backup_runs WHERE id=$1`, attempt.QualificationID).Scan(&state, &pins); err != nil || state != "failed" || pins != 0 {
			t.Fatal("failed commit retained proof", err)
		}
		previous := dumps
		if _, err := Run(ctx, pool, objects, attempt); err == nil || dumps != previous {
			t.Fatal("failed commit repeated")
		}
	})
	t.Run("references across segments complete and replay", func(t *testing.T) {
		// About 12 KB per escaped line: 1,500 of them span two 16 MiB segments.
		execSQL(`INSERT INTO application.media(object_bucket,id,content_type,object_key,object_version_id,content_hash,size_bytes) SELECT 'fixture-media','large-'||g,'image/png','cardano/'||g||'/'||repeat('<',990),repeat('<',1000),encode(sha256(g::text::bytea),'hex'),4 FROM generate_series(1,1500) g`)
		large := opts
		large.Prefix, large.QualificationID = "large/", ""
		large.Dump = func(_ context.Context, _ *pgx.Conn, _ string, w io.Writer) error {
			_, err := w.Write([]byte("synthetic dump"))
			return err
		}
		for i, id := range []string{"", uuid.NewString()} {
			large.QualificationID = id
			done, err := Run(ctx, pool, objects, large)
			if err != nil || done.AlreadyComplete || done.ReferenceSegments != 2 || done.SourceReferences != 1501 || done.Manifest.Size > 4<<10 {
				t.Fatal("segmented manifest not written", done, err)
			}
			// The daily run pins the 1,500 new references; the qualification after it none.
			if want := []int{1500, 0}[i]; done.NewReferences == nil || *done.NewReferences != want {
				t.Fatal("new references", done.NewReferences, want)
			}
			if got, err := readAll(objects, done.Manifest); err != nil || len(got) != 1501 {
				t.Fatal("segmented manifest not read", err)
			}
			file, err := Reconstruct(ctx, objects, done.Manifest)
			if err != nil {
				t.Fatal("segmented manifest not reconstructed", err)
			}
			body, err := os.ReadFile(file.Name())
			file.Close()
			os.Remove(file.Name())
			if err != nil || string(body) != "synthetic dump" {
				t.Fatal("segmented manifest reconstructed differently", err)
			}
			again, err := Run(ctx, pool, objects, large)
			if err != nil || !again.AlreadyComplete || again.Manifest != done.Manifest || (id != "" && again.Qualification.Pins != done.Qualification.Pins) {
				t.Fatal("segmented manifest not reused", err)
			}
		}
	})
	noDump := func(t *testing.T) func(context.Context, *pgx.Conn, string, io.Writer) error {
		return func(context.Context, *pgx.Conn, string, io.Writer) error { t.Error("dumped"); return nil }
	}
	failedWithoutPins := func(t *testing.T, id string) {
		t.Helper()
		var state string
		var pins int
		if err := owner.QueryRow(ctx, `SELECT state,(SELECT count(*) FROM operations.backup_object_versions WHERE backup_id=$1) FROM operations.backup_runs WHERE id=$1`, id).Scan(&state, &pins); err != nil || state != "failed" || pins != 0 {
			t.Fatal("failed run retained proof", state, pins, err)
		}
		for key := range objects.data {
			if strings.Contains(key, id) && strings.HasSuffix(key, ".dump") {
				t.Fatal("chunk uploaded before the failure", key)
			}
		}
	}
	t.Run("reference bound fails before the dump", func(t *testing.T) {
		attempt := opts
		attempt.Prefix, attempt.QualificationID, attempt.maxReferences = "bound/", uuid.NewString(), 2
		attempt.Dump = noDump(t)
		if _, err := Run(ctx, pool, objects, attempt); err == nil || err.Error() != "backup source reference bound exceeded" {
			t.Fatal("reference bound not enforced", err)
		}
		failedWithoutPins(t, attempt.QualificationID)
	})
	t.Run("pin conflict fails before the dump", func(t *testing.T) {
		// The live row's version is pinned already; a changed digest for the same
		// version is a conflict that would recur every day.
		execSQL(`UPDATE application.media SET content_hash=$1 WHERE id='qualification'`, strings.Repeat("d", 64))
		defer execSQL(`UPDATE application.media SET content_hash=$1 WHERE id='qualification'`, strings.Repeat("a", 64))
		attempt := opts
		attempt.Prefix, attempt.QualificationID = "conflict/", uuid.NewString()
		attempt.Dump = noDump(t)
		if _, err := Run(ctx, pool, objects, attempt); err == nil || err.Error() != "conflicting backup pin" {
			t.Fatal("pin conflict not refused before the dump", err)
		}
		failedWithoutPins(t, attempt.QualificationID)
	})
}
