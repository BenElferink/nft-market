package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/baseline"
	"github.com/benelferink/nft-market/backend/internal/archive"
	"github.com/benelferink/nft-market/backend/internal/objectstore"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// A database whose last backups were v1 (the checked-in fixture, with the pins
// the v1 writer committed for it) moves to v2: each v2 day pins only the
// references no earlier complete backup pins, and every point still restores.
func TestPostgreSQL18V2DaysAfterV1Fixture(t *testing.T) {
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
	if _, err = admin.Exec(ctx, `CREATE DATABASE aggro_writer_ci`); err != nil {
		t.Fatal(err)
	}
	u.Path = "/aggro_writer_ci"
	owner, err := pgx.Connect(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close(ctx)
	if err = baseline.ProvisionGroups(ctx, owner); err != nil {
		t.Fatal(err)
	}
	if _, err = baseline.Install(ctx, owner); err != nil {
		t.Fatal(err)
	}
	password := "backup_fixture_password_0123456789_ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	if err = baseline.ProvisionLogin(ctx, owner, "aggro_render_backup", password); err != nil {
		t.Fatal(err)
	}
	login := *u
	login.User = url.UserPassword("aggro_render_backup_login", password)
	config, err := pgxpool.ParseConfig(login.String())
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
	addMedia := func(id string, l objectstore.Locator) {
		t.Helper()
		execSQL(`INSERT INTO application.media(object_bucket,id,content_type,object_key,object_version_id,content_hash,size_bytes) VALUES($1,$2,'image/png',$3,$4,$5,$6)`, l.Bucket, id, l.Key, l.VersionID, l.SHA256, l.Size)
	}
	pinRowsOf := func(id string) []objectstore.Locator {
		t.Helper()
		rows, err := owner.Query(ctx, `SELECT bucket,object_key,version_id,sha256 FROM operations.backup_object_versions WHERE backup_id=$1 AND bucket<>'test-backups' ORDER BY bucket COLLATE "C",object_key COLLATE "C",version_id COLLATE "C"`, id)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []objectstore.Locator
		for rows.Next() {
			var l objectstore.Locator
			if err := rows.Scan(&l.Bucket, &l.Key, &l.VersionID, &l.SHA256); err != nil {
				t.Fatal(err)
			}
			out = append(out, l)
		}
		return out
	}
	countPins := func(id string) (n int) {
		t.Helper()
		if err := owner.QueryRow(ctx, `SELECT count(*) FROM operations.backup_object_versions WHERE backup_id=$1`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// The v1 restore point: its source rows, its complete receipt and every pin
	// the v1 writer committed (all references, chunks and the manifest).
	objects, v1Loc := loadV1Fixture(t)
	v1, err := readManifest(ctx, objects, v1Loc)
	if err != nil {
		t.Fatal(err)
	}
	for i, l := range v1.References {
		addMedia("v1-"+string(rune('a'+i)), l)
	}
	execSQL(`INSERT INTO operations.backup_runs(id,started_at,completed_at,database_identity,state,bucket,object_key,version_id,sha256,size_bytes) VALUES($1,'2026-11-25T19:42:30Z','2026-11-25T19:43:00Z','aggro-render-v1','complete',$2,$3,$4,$5,$6)`, v1.ID, v1Loc.Bucket, v1Loc.Key, v1Loc.VersionID, v1Loc.SHA256, v1Loc.Size)
	for _, l := range append(append(append([]objectstore.Locator{}, v1.References...), v1.Chunks...), v1Loc) {
		execSQL(`INSERT INTO operations.backup_object_versions VALUES($1,$2,$3,$4,$5)`, v1.ID, l.Bucket, l.Key, l.VersionID, l.SHA256)
	}

	// Day 1 adds one media version and one archived evidence window (two objects).
	day1Media := objectstore.Locator{Bucket: "aggro-media-fixture", Key: "cardano/cccc/banner/0003", VersionID: "day1+v", SHA256: strings.Repeat("4", 64), Size: 900}
	addMedia("day1", day1Media)
	packDigest := strings.Repeat("5", 64)
	pack := objectstore.Locator{Bucket: "aggro-evidence-fixture", Key: "evidence/packs/" + packDigest + ".gzpack", VersionID: "pack+v1", SHA256: packDigest, Size: 4096}
	body, _ := json.Marshal(archive.Manifest{SchemaVersion: 1, Compression: "zstd", Bucket: pack.Bucket, Object: pack.Key, VersionID: pack.VersionID, PackSHA256: packDigest, CompressedLength: 4096, UncompressedLength: 8192, Entries: []archive.Entry{}})
	sum := sha256.Sum256(body)
	docDigest := hex.EncodeToString(sum[:])
	doc := objectstore.Locator{Bucket: pack.Bucket, Key: "evidence/manifests/" + docDigest + ".json", VersionID: "doc+v1", SHA256: docDigest, Size: int64(len(body))}
	execSQL(`INSERT INTO operations.evidence_archive_manifests(sha256,body,bucket,pack_object,pack_version_id,manifest_object,manifest_version_id,compressed_bytes,raw_bytes) VALUES($1,$2,$3,$4,$5,$6,$7,4096,8192)`, docDigest, body, pack.Bucket, pack.Key, pack.VersionID, doc.Key, doc.VersionID)

	var verified atomic.Int32
	opts := Options{Bucket: "test-backups", Prefix: "database/", MaxBytes: 32 << 20,
		VerifyReference: func(context.Context, objectstore.Locator) error { verified.Add(1); return nil },
		Dump: func(ctx context.Context, c *pgx.Conn, snapshot string, w io.Writer) error {
			return pgDump(ctx, filepath.Join(bin, "pg_dump"), c, snapshot, w, true)
		}}
	run := func(wantNew, wantRefs int, newPins []objectstore.Locator) Result {
		t.Helper()
		verified.Store(0)
		result, err := Run(ctx, pool, objects, opts)
		if err != nil {
			t.Fatal(err)
		}
		if result.AlreadyComplete || result.NewReferences == nil || *result.NewReferences != wantNew || result.SourceReferences != wantRefs || result.ReferenceSegments != 1 ||
			result.VerifiedReferences == nil || int(verified.Load()) != *result.VerifiedReferences || result.VerifySeconds == nil || *result.VerifySeconds < 0 ||
			opts.sweepSlice == 0 && (*result.VerifiedReferences != wantRefs || result.SweepCycleDays != 1) {
			t.Fatal("v2 receipt", result, verified.Load())
		}
		// This day's rows: exactly the new references, its chunks, its segment and its manifest.
		got := pinRowsOf(result.ID)
		if countPins(result.ID) != wantNew+result.Chunks+result.ReferenceSegments+1 || len(got) != len(newPins) {
			t.Fatal("daily pins are not the new references", countPins(result.ID), got)
		}
		for i := range got {
			if want := newPins[i]; got[i].Key != want.Key || got[i].VersionID != want.VersionID || got[i].SHA256 != want.SHA256 {
				t.Fatal("pinned", got[i], "want", want)
			}
		}
		refs, err := readAll(objects, result.Manifest)
		if err != nil || len(refs) != wantRefs {
			t.Fatal("v2 references", len(refs), err)
		}
		// The next run is another UTC day.
		execSQL(`UPDATE operations.backup_runs SET started_at=started_at-interval '1 day' WHERE id=$1`, result.ID)
		return result
	}
	day1 := run(3, 6, []objectstore.Locator{doc, pack, day1Media})
	day2Media := objectstore.Locator{Bucket: "aggro-media-fixture", Key: "cardano/dddd/avatar/0004", VersionID: "day2+v", SHA256: strings.Repeat("6", 64), Size: 1200}
	addMedia("day2", day2Media)
	day2 := run(1, 7, []objectstore.Locator{day2Media})
	day3 := run(0, 7, nil)
	if receipt, _ := json.Marshal(day3); !bytes.Contains(receipt, []byte(`"newReferences":0`)) {
		t.Fatalf("a day without new references must report 0: %s", receipt)
	}
	// Above the slice (1 here, so 8 references give an 8-day cycle) a run HEADs
	// its new reference plus only today's slice of the pinned ones (#306).
	day4Media := objectstore.Locator{Bucket: "aggro-media-fixture", Key: "cardano/eeee/avatar/0005", VersionID: "day4+v", SHA256: strings.Repeat("7", 64), Size: 1300}
	addMedia("day4", day4Media)
	opts.sweepSlice = 1
	day4 := run(1, 8, []objectstore.Locator{day4Media})
	opts.sweepSlice = 0
	all, err := readAll(objects, day4.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	slot := newSweep(len(all), 1, time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC))
	wantHeads := 0
	for _, l := range all {
		if l == day4Media || slot.selected(l) {
			wantHeads++
		}
	}
	if day4.SweepCycleDays != 8 || *day4.VerifiedReferences != wantHeads || wantHeads >= len(all) {
		t.Fatal("day 4 sweep", day4.SweepCycleDays, *day4.VerifiedReferences, wantHeads)
	}

	// Every point reconstructs: the v1 fixture and each v2 day.
	for name, loc := range map[string]objectstore.Locator{"v1 fixture": v1Loc, "v2 day 1": day1.Manifest, "v2 day 2": day2.Manifest, "v2 day 3": day3.Manifest} {
		file, err := Reconstruct(ctx, objects, loc)
		if err != nil {
			t.Fatal(name, "does not reconstruct:", err)
		}
		file.Close()
		os.Remove(file.Name())
	}
	// Day 2 restores with real PG18 pg_restore and holds the source state of its snapshot.
	file, err := Reconstruct(ctx, objects, day2.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(file.Name())
	defer file.Close()
	execSQL(`CREATE DATABASE aggro_writer_restore_ci`)
	ownerConfig, err := pgx.ParseConfig(raw)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, filepath.Join(bin, "pg_restore"), "--exit-on-error", "--no-owner", "--no-privileges", "--dbname=aggro_writer_restore_ci", file.Name())
	cmd.Env = []string{"PGHOST=127.0.0.1", "PGPORT=" + u.Port(), "PGUSER=" + ownerConfig.User, "PGPASSWORD=" + ownerConfig.Password, "PGSSLMODE=disable", "PGGSSENCMODE=disable", "PGPASSFILE=/dev/null"}
	cmd.Stderr = io.Discard
	if err = cmd.Run(); err != nil {
		t.Fatal("real PG18 restore of a v2 day failed", err)
	}
	restoredURL, _ := url.Parse(raw)
	restoredURL.Path = "/aggro_writer_restore_ci"
	restored, err := pgx.Connect(ctx, restoredURL.String())
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close(ctx)
	var media, evidence, v1Pins, day1Pins int
	if err = restored.QueryRow(ctx, `SELECT (SELECT count(*) FROM application.media),(SELECT count(*) FROM operations.evidence_archive_manifests),(SELECT count(*) FROM operations.backup_object_versions WHERE backup_id=$1),(SELECT count(*) FROM operations.backup_object_versions WHERE backup_id=$2)`, v1.ID, day1.ID).Scan(&media, &evidence, &v1Pins, &day1Pins); err != nil {
		t.Fatal(err)
	}
	// The restored pins keep every version retained: v1's and day 1's rows.
	if media != 5 || evidence != 1 || v1Pins != len(v1.References)+len(v1.Chunks)+1 || day1Pins != countPins(day1.ID) {
		t.Fatal("restored v2 day differs", media, evidence, v1Pins, day1Pins)
	}
}
