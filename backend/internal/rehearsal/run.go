package rehearsal

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/benelferink/nft-market/backend/internal/archive"
	"github.com/benelferink/nft-market/backend/internal/evidence"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Report struct {
	SchemaVersion            int                   `json:"schemaVersion"`
	Kind                     string                `json:"kind"`
	VerifiedAt               time.Time             `json:"verifiedAt"`
	Migrations               []Migration           `json:"sourceMigrations"`
	AppliedUpgrade           []string              `json:"appliedUpgrade"`
	Legacy                   map[string]Digest     `json:"legacyBeforeUpgrade"`
	Snapshot                 Snapshot              `json:"snapshot"`
	DiagnosticBindingSHA256  string                `json:"diagnosticBindingSha256"`
	SourceVersion            string                `json:"sourcePostgreSQLVersion"`
	TargetVersion            string                `json:"restoredPostgreSQLVersion,omitempty"`
	ArchiveRecords           int                   `json:"verifiedArchiveRanges"`
	ColdRecords              int                   `json:"coldPayloadRows"`
	Checks                   []string              `json:"checks"`
	Gaps                     []string              `json:"gatesStillOpen"`
	RecoveryContinuation     *RecoveryContinuation `json:"providerRecoveryContinuation,omitempty"`
	RecoveryMutationControls []string              `json:"recoveryMutationControls,omitempty"`
}

var targetGaps = []string{
	"No Cloud SQL target, scoped bootstrap/diagnostic privilege, connector/TLS or actual target capacity qualification.",
	"No native daily backup, seven-day PITR, transaction-marker recovery, RPO<=5min or RTO<=4h proof; local logical restore is not PITR.",
	"No source writer quiescence, production transfer, rollback reconciliation, cloud cleanup, deployment, signing or activation.",
}

func WriteReport(name string, r Report) error {
	b, e := json.MarshalIndent(r, "", "  ")
	if e != nil {
		return e
	}
	b = append(b, '\n')
	f, e := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	_, e = f.Write(b)
	if e == nil {
		e = f.Sync()
	}
	return errors.Join(e, f.Close())
}
func ReadReport(name string) (Report, error) {
	var r Report
	s, e := os.Stat(name)
	if e != nil || s.Size() > 4*1024*1024 {
		return r, errors.New("bounded private preparation report required")
	}
	b, e := os.ReadFile(name)
	if e != nil {
		return r, e
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	e = d.Decode(&r)
	if e != nil || d.Decode(new(any)) != io.EOF || r.SchemaVersion != 1 || r.Kind != "local-pg16-preparation" {
		return r, errors.New("invalid preparation report")
	}
	return r, nil
}
func BindDiagnostics(ctx context.Context, raw string, binding []byte) error {
	if len(binding) == 0 || len(binding) > 64*1024 {
		return errors.New("bounded reviewed diagnostic binding SQL required")
	}
	p, e := connect(ctx, raw, Admin, Database)
	if e != nil {
		return e
	}
	defer p.Close()
	_, e = p.Exec(ctx, string(binding))
	return e
}
func Prepare(ctx context.Context, source, target, objectsDir string, binding []byte) (Report, error) {
	r := Report{SchemaVersion: 1, Kind: "local-pg16-preparation", VerifiedAt: time.Now().UTC(), Gaps: targetGaps}
	if e := Pair(source, target); e != nil {
		return r, e
	}
	for _, raw := range []string{source, target} {
		if e := Bootstrap(ctx, raw); e != nil {
			return r, e
		}
	}
	p, e := connect(ctx, source, "aggro_migrator", Database)
	if e != nil {
		return r, e
	}
	defer p.Close()
	db := &store.DB{Pool: p}
	if e = p.QueryRow(ctx, `SELECT version()`).Scan(&r.SourceVersion); e != nil {
		return r, e
	}
	if e = SeedThrough029(ctx, p); e != nil {
		return r, e
	}
	if r.Legacy, e = legacyDigests(ctx, p); e != nil {
		return r, e
	}
	if r.AppliedUpgrade, e = db.Migrate(ctx); e != nil {
		return r, e
	}
	after, e := legacyDigests(ctx, p)
	if e != nil {
		return r, e
	}
	if e = sameLegacy(r.Legacy, after); e != nil {
		return r, e
	}
	if e = BindDiagnostics(ctx, source, binding); e != nil {
		return r, e
	}
	objects, e := OpenObjects(objectsDir)
	if e != nil {
		return r, e
	}
	if e = seedArchive(ctx, db, objects); e != nil {
		return r, e
	}
	if e = seedSQLObserver(ctx, p); e != nil {
		return r, e
	}
	if e = seedProviderRecovery(ctx, p); e != nil {
		return r, e
	}
	if e = checkProviderRecovery(ctx, p); e != nil {
		return r, e
	}
	if r.RecoveryMutationControls, e = recoveryMutationControls(ctx, p); e != nil {
		return r, e
	}
	if e = checkSchema(ctx, p); e != nil {
		return r, e
	}
	if e = roleChecks(ctx, source); e != nil {
		return r, e
	}
	admin, e := connect(ctx, source, Admin, Database)
	if e != nil {
		return r, e
	}
	e = recoveryRoleChecks(ctx, admin)
	admin.Close()
	if e != nil {
		return r, e
	}
	if r.Snapshot, e = Capture(ctx, p); e != nil {
		return r, e
	}
	if r.Migrations, e = Inventory(); e != nil {
		return r, e
	}
	sum := sha256.Sum256(binding)
	r.DiagnosticBindingSHA256 = hex.EncodeToString(sum[:])
	r.Checks = []string{"fresh separate PG16 servers and explicit NOSUPERUSER/NOCREATEROLE/NOCREATEDB roles", "immutable through029 fixture followed by production additive Migrate and concurrent-index phases", "legacy economic/pending/signed/claim/NULL semantics unchanged by upgrade", "actual restricted-role positive and negative SQL probes including migration040 observer metadata and migration041 fixed routines/helpers", "dormant SQL observer owner/fence/lease and five distinct task deadlines included in table digests", "migration041 retrying/escalated/resolved episodes, fourteen ordered attempts, exact failure/429/resolved-backoff deadlines/FKs/sequence gaps and real provider-deferred unfinished job seeded", "rolled-back recovery/history/backoff/queue/FK/unique/fidelity mutation controls preserve original snapshot and sequence state", "local NOLOGIN diagnostic-owner binding; no runtime statistics-role membership", "scoped-role caps 76 plus local internal reserve10 <=70% of actual max_connections; actual>=reviewed local minimum125"}
	return r, nil
}
func Verify(ctx context.Context, source, target, objectsDir string, binding []byte, expected Report) (Report, error) {
	r := expected
	r.Kind = "local-pg16-logical-restore"
	r.VerifiedAt = time.Now().UTC()
	if e := Pair(source, target); e != nil {
		return r, e
	}
	sum := sha256.Sum256(binding)
	if hex.EncodeToString(sum[:]) != expected.DiagnosticBindingSHA256 {
		return r, errors.New("diagnostic binding changed between dump and restore")
	}
	inv, e := Inventory()
	if e != nil {
		return r, e
	}
	x, _ := json.Marshal(inv)
	y, _ := json.Marshal(expected.Migrations)
	if !bytes.Equal(x, y) {
		return r, errors.New("embedded migration bytes changed during rehearsal")
	}
	// Binding is a separate explicit bootstrap/operator stage, not a runtime grant.
	if e = BindDiagnostics(ctx, target, binding); e != nil {
		return r, e
	}
	src, e := connect(ctx, source, "aggro_migrator", Database)
	if e != nil {
		return r, e
	}
	defer src.Close()
	dst, e := connect(ctx, target, "aggro_migrator", Database)
	if e != nil {
		return r, e
	}
	defer dst.Close()
	if e = dst.QueryRow(ctx, `SELECT version()`).Scan(&r.TargetVersion); e != nil {
		return r, e
	}
	if r.TargetVersion != r.SourceVersion {
		return r, errors.New("restore server binary version differs")
	}
	before, e := Capture(ctx, src)
	if e != nil {
		return r, e
	}
	if e = Equal(expected.Snapshot, before); e != nil {
		return r, fmt.Errorf("source changed after preparation: %w", e)
	}
	restored, e := Capture(ctx, dst)
	if e != nil {
		return r, e
	}
	if e = Equal(before, restored); e != nil {
		return r, e
	}
	if e = checkSchema(ctx, dst); e != nil {
		return r, e
	}
	if e = checkSemantics(ctx, dst); e != nil {
		return r, e
	}
	if e = checkProviderRecovery(ctx, dst); e != nil {
		return r, e
	}
	if e = roleChecks(ctx, target); e != nil {
		return r, e
	}
	admin, e := connect(ctx, target, Admin, Database)
	if e != nil {
		return r, e
	}
	defer admin.Close()
	if e = recoveryRoleChecks(ctx, admin); e != nil {
		return r, e
	}
	if controls, err := recoveryMutationControls(ctx, dst); err != nil {
		return r, err
	} else if len(controls) != len(expected.RecoveryMutationControls) {
		return r, errors.New("restored recovery mutation-control coverage differs")
	}
	objects, e := OpenObjects(objectsDir)
	if e != nil {
		return r, e
	}
	a := &store.EvidenceArchive{DB: &store.DB{Pool: dst}, Objects: objects, Policy: archivePolicy}
	keys, e := dst.Query(ctx, `SELECT network,kind,hash FROM evidence_archive_records ORDER BY id`)
	if e != nil {
		return r, e
	}
	var all []evidence.Key
	for keys.Next() {
		var k evidence.Key
		if e = keys.Scan(&k.Network, &k.Kind, &k.Hash); e != nil {
			keys.Close()
			return r, e
		}
		all = append(all, k)
	}
	keys.Close()
	if e = keys.Err(); e != nil {
		return r, e
	}
	if len(all) == 0 || len(all) > 64 {
		return r, errors.New("missing bounded archived fixture")
	}
	for _, k := range all {
		stored, e := a.Lookup(ctx, k)
		if e != nil {
			return r, e
		}
		if len(stored.Payload.CBOR) == 0 {
			r.ColdRecords++
		}
		got, e := (archive.Reader{Repository: a, Objects: objects, Policy: archivePolicy}).ReadArchived(ctx, k, stored)
		if e != nil {
			return r, e
		}
		if e = got.Verify(); e != nil {
			return r, e
		}
		var original []byte
		for _, c := range archiveOriginals() {
			if c.kind == k.Kind && c.hash == k.Hash {
				original = c.raw
			}
		}
		if original == nil || !bytes.Equal(got.CBOR, original) {
			return r, errors.New("original CBOR changed through logical restore")
		}
		if k.Kind == evidence.Datum {
			fresh, e := a.ReadEvidence(ctx, k)
			if e != nil || !bytes.Equal(fresh.CBOR, original) {
				return r, errors.New("restored cold datum reader failed")
			}
		}
		// A changed immutable generation and a corrupt range must fail closed, even
		// though the SQL locator itself came from a successful full dump/restore.
		for _, mode := range []string{"generation", "corruption", "missing"} {
			_, e = (archive.Reader{Repository: a, Objects: brokenObjects{objects, mode}, Policy: archivePolicy}).ReadArchived(ctx, k, stored)
			if e == nil {
				return r, fmt.Errorf("archive %s did not fail closed", mode)
			}
		}
		r.ArchiveRecords++
	}
	var coverage bool
	e = dst.QueryRow(ctx, `SELECT (SELECT count(*) FROM evidence_archive_manifests)=3 AND (SELECT count(*) FROM evidence_archive_observations)>4 AND (SELECT count(*) FROM evidence_archive_pins)>0 AND (SELECT count(*) FROM evidence_archive_dependencies)>0 AND (SELECT count(*) FROM evidence_archive_backups)=1 AND (SELECT count(*) FROM evidence_archive_backup_manifests)=3 AND (SELECT count(*) FROM evidence_archive_restore_proofs)=3`).Scan(&coverage)
	if e != nil || !coverage || r.ArchiveRecords != 4 || r.ColdRecords != 2 {
		return r, errors.New("archive parent/pin/observation/backup coverage lost")
	}
	// Reusing the actual migration runner must apply nothing and preserve all
	// application state. A durable maintenance token may advance legitimately.
	db := &store.DB{Pool: dst}
	applied, e := db.Migrate(ctx)
	if e != nil {
		return r, e
	}
	if len(applied) != 0 {
		return r, errors.New("restore lost migration ledger")
	}
	after, e := Capture(ctx, dst)
	if e != nil {
		return r, e
	}
	for _, n := range []string{"public.platform_change_fence", "public.platform_change_recoveries"} {
		delete(restored.Tables, n)
		delete(after.Tables, n)
	}
	if e = Equal(restored, after); e != nil {
		return r, fmt.Errorf("migration replay changed restored data: %w", e)
	}
	if e = sequenceNextChecks(ctx, dst); e != nil {
		return r, e
	}
	runtime, e := connect(ctx, target, "aggro_indexer", Database)
	if e != nil {
		return r, e
	}
	r.RecoveryContinuation, e = continueProviderRecovery(ctx, admin, runtime)
	runtime.Close()
	if e != nil {
		return r, e
	}
	finalSource, e := Capture(ctx, src)
	if e != nil {
		return r, e
	}
	if e = Equal(before, finalSource); e != nil {
		return r, fmt.Errorf("source changed during restored continuation: %w", e)
	}
	r.Snapshot = before
	r.Checks = append(r.Checks, "real full pg_dump custom archive / single-transaction pg_restore as aggro_migrator with ACLs retained", "all table counts and canonical row digests, schema/index/function/ACL/default/role/trigger/sequence state equal before any continuation", "original cold CBOR, old immutable generation/range/hash/provenance and repeat observations survive restore", "missing/corrupt/wrong-generation objects fail closed", "production migration replay applies zero changes; restored sequences generate unused next identities", "same transferred loopback provider origin admits exactly one network-proved logical successor without resetting retry/cooldown/job deadlines; original source remains unchanged", "one synthetic original-byte submission observed without acknowledgement or retry; old provider/job tokens refused; only explicit measured successor rows/columns/sequence increments normalized")
	return r, nil
}

type brokenObjects struct {
	archive.Objects
	mode string
}

func (b brokenObjects) Range(ctx context.Context, bucket, name, generation string, offset, length uint64) (archive.Object, []byte, error) {
	o, p, e := b.Objects.Range(ctx, bucket, name, generation, offset, length)
	if e != nil {
		return o, p, e
	}
	switch b.mode {
	case "generation":
		o.Generation = "1"
	case "corruption":
		if len(p) > 0 {
			p[0] ^= 0xff
		}
	case "missing":
		return archive.Object{}, nil, evidence.ErrUnavailable
	}
	return o, p, nil
}
func checkSchema(ctx context.Context, p *pgxpool.Pool) error {
	inv, e := Inventory()
	if e != nil {
		return e
	}
	for _, m := range inv {
		if m.Phase == "transactional" {
			var sum string
			e = p.QueryRow(ctx, `SELECT checksum FROM schema_migrations WHERE id=$1`, strings.TrimSuffix(m.ID, ".sql")).Scan(&sum)
			if e != nil || sum != m.SHA256 {
				return fmt.Errorf("migration ledger mismatch: %s", m.ID)
			}
		} else {
			var ok bool
			e = p.QueryRow(ctx, `SELECT indisvalid AND indisready FROM pg_index WHERE indexrelid=to_regclass($1)`, "public."+m.Index).Scan(&ok)
			if e != nil || !ok {
				return fmt.Errorf("concurrent index invalid/missing: %s", m.ID)
			}
		}
	}
	var ok bool
	e = p.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_extension e JOIN pg_namespace n ON n.oid=e.extnamespace WHERE extname='pg_trgm' AND n.nspname='public') AND current_setting('server_version_num')::int BETWEEN 160000 AND 169999 AND current_setting('max_connections')::int>=125 AND 86<=current_setting('max_connections')::int*70/100`).Scan(&ok)
	if e != nil || !ok {
		return errors.New("extension, PG16 or local connection budget not qualified")
	}
	return nil
}
func roleChecks(ctx context.Context, raw string) error {
	probes := map[string]struct{ allow, deny []string }{
		"aggro_api":               {[]string{`SELECT id FROM listings LIMIT 1`}, []string{`SELECT wallet_cbor FROM fee_authorizations`, `UPDATE loyalty_credits SET actor=actor`, `UPDATE schema_migrations SET checksum=checksum`, `SELECT hot_payload FROM evidence_archive_records`, `SELECT * FROM console_observe.sql_observer`}},
		"aggro_authorizer":        {[]string{`SELECT signed_cbor FROM fee_authorizations LIMIT 1`, `SELECT id FROM loyalty_quotes LIMIT 1`}, []string{`UPDATE listings SET seller=seller`, `SELECT hot_payload FROM evidence_archive_records`, `SELECT * FROM console_observe.sql_observer`}},
		"aggro_indexer":           {[]string{`SELECT hash FROM evidence_archive_records LIMIT 1`, `SELECT suspend_loyalty_program('preview')`}, []string{`SELECT wallet_cbor FROM fee_authorizations`, `UPDATE schema_migrations SET checksum=checksum`, `SELECT * FROM console_observe.sql_observer`}},
		"aggro_console_web":       {[]string{`SELECT * FROM console_observe.pipeline_stage_summary LIMIT 1`}, []string{`SELECT * FROM fee_authorizations`, `SELECT * FROM evidence_archive_records`, `SELECT console_observe.database_activity()`, `SELECT * FROM console_observe.sql_observer`, `UPDATE console_observe.sql_observer SET fence=fence WHERE false`}},
		"aggro_console_collector": {[]string{`SELECT console_observe.database_activity()`, `SELECT console_observe.database_diagnostics()`, `SELECT * FROM console_observe.sql_observer`, `UPDATE console_observe.sql_observer SET fence=fence WHERE false`, `INSERT INTO console_observe.sql_observer SELECT * FROM console_observe.sql_observer WHERE false`}, []string{`SELECT * FROM fee_authorizations`, `SELECT * FROM evidence_archive_records`, `DELETE FROM console_observe.sql_observer WHERE false`}},
	}
	for role, probe := range probes {
		p, e := connect(ctx, raw, role, Database)
		if e != nil {
			return e
		}
		var unsafe bool
		e = p.QueryRow(ctx, `SELECT r.rolsuper OR r.rolcreatedb OR r.rolcreaterole OR r.rolreplication OR r.rolbypassrls OR pg_has_role(current_user,'aggro_console_diagnostics','MEMBER') OR pg_has_role(current_user,'pg_read_all_stats','MEMBER') FROM pg_roles r WHERE r.rolname=current_user`).Scan(&unsafe)
		if e != nil || unsafe {
			p.Close()
			return fmt.Errorf("unsafe runtime role: %s", role)
		}
		for _, q := range probe.allow {
			if _, e = p.Exec(ctx, q); e != nil {
				p.Close()
				return fmt.Errorf("positive role probe %s: %w", role, e)
			}
		}
		for _, q := range probe.deny {
			_, e = p.Exec(ctx, q)
			var pg *pgconn.PgError
			if !errors.As(e, &pg) || pg.Code != "42501" {
				p.Close()
				return fmt.Errorf("role denial not established: %s", role)
			}
		}
		p.Close()
	}
	return nil
}
func sequenceNextChecks(ctx context.Context, p *pgxpool.Pool) error {
	rows, e := p.Query(ctx, `SELECT ns.nspname,s.relname,nt.nspname,t.relname,a.attname FROM pg_class s JOIN pg_namespace ns ON ns.oid=s.relnamespace JOIN pg_depend d ON d.objid=s.oid AND d.deptype IN('a','i') JOIN pg_class t ON t.oid=d.refobjid JOIN pg_namespace nt ON nt.oid=t.relnamespace JOIN pg_attribute a ON a.attrelid=t.oid AND a.attnum=d.refobjsubid WHERE s.relkind='S' AND ns.nspname='public' ORDER BY s.relname`)
	if e != nil {
		return e
	}
	type seq struct{ ns, s, nt, t, a string }
	var all []seq
	for rows.Next() {
		var s seq
		if e = rows.Scan(&s.ns, &s.s, &s.nt, &s.t, &s.a); e != nil {
			rows.Close()
			return e
		}
		all = append(all, s)
	}
	rows.Close()
	if e = rows.Err(); e != nil {
		return e
	}
	for _, s := range all {
		var next, max int64
		e = p.QueryRow(ctx, `SELECT COALESCE(max(`+pgxIdentifier(s.a)+`),0)::bigint FROM `+pgxIdentifier(s.nt, s.t)).Scan(&max)
		if e != nil {
			return e
		}
		e = p.QueryRow(ctx, `SELECT nextval($1::regclass)`, pgxIdentifier(s.ns, s.s)).Scan(&next)
		if e != nil || next <= max {
			return fmt.Errorf("restored sequence next value collides: %s", s.s)
		}
	}
	return nil
}
func pgxIdentifier(parts ...string) string {
	for i, s := range parts {
		parts[i] = `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
	}
	return strings.Join(parts, ".")
}

// ArtifactPath prevents an accidental overwrite of a prior run's evidence.
func ArtifactPath(dir, name string) (string, error) {
	s, e := os.Lstat(dir)
	if e != nil || !s.IsDir() || s.Mode().Perm()&0077 != 0 || s.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("private output directory required")
	}
	if filepath.Base(name) != name {
		return "", errors.New("invalid artifact name")
	}
	return filepath.Join(dir, name), nil
}

// RecordLocalBackup is called only after the launcher successfully fsyncs a full
// custom dump. Its local receipt covers the manifests already in that dump.
// ProveRestore establishes archive range reads, not Cloud SQL PITR or SQL RTO.
func RecordLocalBackup(ctx context.Context, source, objectsDir, dump string, expected Report) (Report, error) {
	r := expected
	p, e := connect(ctx, source, "aggro_migrator", Database)
	if e != nil {
		return r, e
	}
	defer p.Close()
	before, e := Capture(ctx, p)
	if e != nil {
		return r, e
	}
	if e = Equal(expected.Snapshot, before); e != nil {
		return r, errors.New("source changed before local dump receipt")
	}
	f, e := os.Open(dump)
	if e != nil {
		return r, e
	}
	defer f.Close()
	stat, e := f.Stat()
	if e != nil || !stat.Mode().IsRegular() || stat.Size() < 5 || stat.Size() > 128*1024*1024 {
		return r, errors.New("bounded full local custom dump required")
	}
	head := make([]byte, 5)
	if _, e = io.ReadFull(f, head); e != nil || string(head) != "PGDMP" {
		return r, errors.New("not a PostgreSQL custom dump")
	}
	if _, e = f.Seek(0, 0); e != nil {
		return r, e
	}
	h := sha256.New()
	if _, e = io.Copy(h, f); e != nil {
		return r, e
	}
	digest := hex.EncodeToString(h.Sum(nil))
	objects, e := OpenObjects(objectsDir)
	if e != nil {
		return r, e
	}
	a := &store.EvidenceArchive{DB: &store.DB{Pool: p}, Objects: objects, Policy: archivePolicy}
	rows, e := p.Query(ctx, `SELECT sha256 FROM evidence_archive_manifests ORDER BY sha256`)
	if e != nil {
		return r, e
	}
	var hashes []string
	for rows.Next() {
		var x string
		if e = rows.Scan(&x); e != nil {
			rows.Close()
			return r, e
		}
		hashes = append(hashes, x)
	}
	rows.Close()
	if e = rows.Err(); e != nil {
		return r, e
	}
	id := "local-dump-" + digest[:24]
	now := time.Now().UTC()
	if e = a.RecordBackup(ctx, id, digest, hashes, now, now.Add(time.Hour)); e != nil {
		return r, e
	}
	if e = a.ProveRestore(ctx, id); e != nil {
		return r, e
	}
	if r.Snapshot, e = Capture(ctx, p); e != nil {
		return r, e
	}
	r.Checks = append(r.Checks, "successful fsynced baseline pg_dump SHA256 registered with its exact existing manifests; every covered immutable range actually reread")
	return r, nil
}
