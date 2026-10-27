package rehearsal

// This is a deliberately local fixture, not a production fence or rollback engine.
import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/benelferink/nft-market/backend/internal/archive"
	"github.com/benelferink/nft-market/backend/internal/evidence"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const cutoverJob = "00000000-0000-4000-8000-000000000294"
const cutoverReceipt = "local-cutover-drained-receipt"

var ErrCutoverWriters = errors.New("cutover checkpoint refused: source clients remain")
var ErrCutoverDestination = errors.New("target is not the verified empty local destination")

// Cluster identity is independent of a URL or a role name. Database OIDs may
// legitimately coincide on independent freshly initialized PostgreSQL clusters.
type CutoverIdentity struct {
	SystemID    string `json:"systemId"`
	DatabaseOID uint32 `json:"databaseOid"`
}
type CutoverActor struct {
	Role             string   `json:"role"`
	PID              uint32   `json:"pid"`
	StartAuthorities []string `json:"simulatedStartAuthorities"`
	Exercise         string   `json:"exercise"`
	Outcome          string   `json:"drainOutcome"`
}
type CutoverEmptyControl struct {
	ObjectKind                     string `json:"objectKind"`
	ObjectOID                      uint32 `json:"objectOid"`
	NamespaceDependencies          int    `json:"namespaceDependencies"`
	LegacyTableFunctionGuardPassed bool   `json:"legacyTableFunctionGuardPassed"`
	GuardRefused                   bool   `json:"guardRefused"`
	RemovedBeforeTransfer          bool   `json:"removedBeforeTransfer"`
}

type CutoverCheckpoint struct {
	SchemaVersion            int                   `json:"schemaVersion"`
	Kind                     string                `json:"kind"`
	CapturedAt               time.Time             `json:"capturedAt"`
	Source                   CutoverIdentity       `json:"source"`
	Target                   CutoverIdentity       `json:"target"`
	SourceSnapshot           Snapshot              `json:"sourceSnapshot"`
	Migrations               []Migration           `json:"sourceMigrations"`
	CanonicalCheckpoint      Digest                `json:"canonicalCheckpoint"`
	DiagnosticBindingSHA256  string                `json:"diagnosticBindingSha256"`
	Actors                   []CutoverActor        `json:"actors"`
	EmptyTargetControls      []CutoverEmptyControl `json:"emptyTargetControls"`
	Checks                   []string              `json:"checks"`
	Limitations              []string              `json:"limitations"`
	RecoveryMutationControls []string              `json:"recoveryMutationControls"`
}
type CutoverResult struct {
	Kind                       string                `json:"kind"`
	Scenario                   string                `json:"scenario"`
	CheckpointSHA256           string                `json:"checkpointSha256"`
	At                         time.Time             `json:"at"`
	SourceRestartAllowed       bool                  `json:"sourceRestartAllowed"`
	RollbackDisposition        string                `json:"rollbackDisposition"`
	TargetWriteState           string                `json:"targetWriteState"`
	Checks                     []string              `json:"checks"`
	TargetSnapshot             *Snapshot             `json:"targetSnapshot,omitempty"`
	TargetLineage              string                `json:"targetLineage,omitempty"`
	CommitAcknowledged         *bool                 `json:"commitAcknowledged,omitempty"`
	ObservedTargetAttempts     int                   `json:"observedTargetAttempts,omitempty"`
	VerifiedArchiveRecords     int                   `json:"verifiedArchiveRecords,omitempty"`
	ProductionCutoverQualified bool                  `json:"productionCutoverQualified"`
	RecoveryContinuation       *RecoveryContinuation `json:"providerRecoveryContinuation,omitempty"`
	BeforeUncertainCommit      *Snapshot             `json:"targetAfterRecoveryBeforeUncertainCommit,omitempty"`
}

func cutoverRoles() []string {
	r := make([]string, 0, len(roleCaps))
	for n := range roleCaps {
		r = append(r, n)
	}
	sort.Strings(r)
	return r
}
func identity(ctx context.Context, p *pgxpool.Pool) (CutoverIdentity, error) {
	var r CutoverIdentity
	e := p.QueryRow(ctx, `SELECT (pg_control_system()).system_identifier::text,(SELECT oid FROM pg_database WHERE datname=current_database())`).Scan(&r.SystemID, &r.DatabaseOID)
	return r, e
}
func sameCutoverIdentity(want, got CutoverIdentity) error {
	if want.SystemID == "" || want.DatabaseOID == 0 || want != got {
		return errors.New("exact rehearsal cluster/database identity differs; no mutation allowed")
	}
	return nil
}
func boundPair(ctx context.Context, source, target string, c CutoverCheckpoint) (*pgxpool.Pool, *pgxpool.Pool, error) {
	if e := Pair(source, target); e != nil {
		return nil, nil, e
	}
	s, e := connect(ctx, source, Admin, Database)
	if e != nil {
		return nil, nil, e
	}
	t, e := connect(ctx, target, Admin, Database)
	if e != nil {
		s.Close()
		return nil, nil, e
	}
	closeBad := func(e error) (*pgxpool.Pool, *pgxpool.Pool, error) { s.Close(); t.Close(); return nil, nil, e }
	si, e := identity(ctx, s)
	if e != nil {
		return closeBad(e)
	}
	ti, e := identity(ctx, t)
	if e != nil {
		return closeBad(e)
	}
	if e = sameCutoverIdentity(c.Source, si); e != nil {
		return closeBad(e)
	}
	if e = sameCutoverIdentity(c.Target, ti); e != nil {
		return closeBad(e)
	}
	if si.SystemID == ti.SystemID {
		return closeBad(errors.New("source and target clusters must have distinct native system IDs"))
	}
	return s, t, nil
}
func setPaused(ctx context.Context, p *pgxpool.Pool) error {
	for _, n := range cutoverRoles() {
		if _, e := p.Exec(ctx, `ALTER ROLE `+pgx.Identifier{n}.Sanitize()+` NOLOGIN`); e != nil {
			return e
		}
	}
	return nil
}
func paused(ctx context.Context, p *pgxpool.Pool) error {
	var n int
	if e := p.QueryRow(ctx, `SELECT count(*) FROM pg_roles WHERE rolname=ANY($1) AND NOT rolcanlogin`, cutoverRoles()).Scan(&n); e != nil {
		return e
	}
	if n != len(roleCaps) {
		return errors.New("all eight local application identities must remain NOLOGIN")
	}
	return nil
}
func noClients(ctx context.Context, p *pgxpool.Pool) error {
	var n int
	e := p.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND backend_type='client backend' AND pid<>pg_backend_pid()`).Scan(&n)
	if e != nil {
		return e
	}
	if n != 0 {
		return ErrCutoverWriters
	}
	return nil
}

// Close/pg_terminate_backend acknowledges local dispatch, not synchronous server
// exit. Only the owned fixture's post-close phase waits; every checkpoint still
// requires the original all-client absence predicate to succeed.
func awaitClientDrain(ctx context.Context, check func(context.Context) error) error {
	wait, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for {
		if err := wait.Err(); err != nil {
			return errors.Join(ErrCutoverWriters, err)
		}
		err := check(wait)
		if err == nil {
			return nil
		}
		if !errors.Is(err, ErrCutoverWriters) {
			return err
		}
		select {
		case <-wait.Done():
			return errors.Join(err, wait.Err())
		case <-tick.C:
		}
	}
}

// Namespace dependencies include non-relation objects such as enums, domains,
// operators, collations and text-search objects. A table/function-only inventory
// misses those objects. This is an empty-fixture namespace guard, not a universal
// inventory of every object in an arbitrary PostgreSQL cluster.
func emptyDestination(ctx context.Context, p *pgxpool.Pool) error {
	var ok bool
	e := p.QueryRow(ctx, `SELECT NOT EXISTS(SELECT FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname IN('public','console_auth','console_observe')) AND NOT EXISTS(SELECT FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace WHERE n.nspname IN('public','console_auth','console_observe')) AND NOT EXISTS(SELECT FROM pg_depend d JOIN pg_namespace n ON n.oid=d.refobjid WHERE d.refclassid='pg_namespace'::regclass AND n.nspname IN('public','console_auth','console_observe')) AND NOT EXISTS(SELECT FROM pg_namespace WHERE nspname NOT IN('public','pg_catalog','information_schema','pg_toast') AND nspname !~ '^pg_(temp|toast_temp)_')`).Scan(&ok)
	if e != nil {
		return e
	}
	if !ok {
		return ErrCutoverDestination
	}
	return nil
}

// These two committed local-control-only objects reproduce the former false
// positive through the real guard. Each is dropped and native emptiness rechecked
// before the frozen checkpoint and either transfer scenario can be reached.
func emptyTargetNegativeControls(ctx context.Context, p *pgxpool.Pool) ([]CutoverEmptyControl, error) {
	var result []CutoverEmptyControl
	for _, test := range []struct{ kind, name, create, drop string }{
		{"enum", "nft294_leftover_enum", `CREATE TYPE public.nft294_leftover_enum AS ENUM ('old')`, `DROP TYPE public.nft294_leftover_enum`},
		{"domain", "nft294_leftover_domain", `CREATE DOMAIN public.nft294_leftover_domain AS integer CHECK(VALUE>0)`, `DROP DOMAIN public.nft294_leftover_domain`},
	} {
		if e := emptyDestination(ctx, p); e != nil {
			return result, e
		}
		if _, e := p.Exec(ctx, test.create); e != nil {
			return result, e
		}
		r := CutoverEmptyControl{ObjectKind: test.kind}
		if e := p.QueryRow(ctx, `SELECT t.oid,(SELECT count(*) FROM pg_depend d WHERE d.classid='pg_type'::regclass AND d.objid=t.oid AND d.refclassid='pg_namespace'::regclass AND d.refobjid=n.oid) FROM pg_type t JOIN pg_namespace n ON n.oid=t.typnamespace WHERE n.nspname='public' AND t.typname=$1`, test.name).Scan(&r.ObjectOID, &r.NamespaceDependencies); e != nil {
			return result, e
		}
		if e := p.QueryRow(ctx, `SELECT NOT EXISTS(SELECT FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname IN('public','console_auth','console_observe')) AND NOT EXISTS(SELECT FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace WHERE n.nspname IN('public','console_auth','console_observe'))`).Scan(&r.LegacyTableFunctionGuardPassed); e != nil {
			return result, e
		}
		e := emptyDestination(ctx, p)
		if !errors.Is(e, ErrCutoverDestination) {
			return result, fmt.Errorf("%s empty-target negative was not natively refused: %v", test.kind, e)
		}
		r.GuardRefused = true
		if r.ObjectOID == 0 || r.NamespaceDependencies == 0 || !r.LegacyTableFunctionGuardPassed {
			return result, errors.New("non-table namespace control did not exercise former false positive")
		}
		if _, e = p.Exec(ctx, test.drop); e != nil {
			return result, e
		}
		if e = emptyDestination(ctx, p); e != nil {
			return result, e
		}
		r.RemovedBeforeTransfer = true
		result = append(result, r)
	}
	return result, nil
}

func actorConn(ctx context.Context, raw, role, lineage string) (*pgx.Conn, error) {
	u, e := LocalURL(raw)
	if e != nil {
		return nil, e
	}
	u.User = url.User(role)
	u.Path = "/" + Database
	cfg, e := pgx.ParseConfig(u.String())
	if e != nil {
		return nil, e
	}
	cfg.RuntimeParams["application_name"] = lineage
	return pgx.ConnectConfig(ctx, cfg)
}
func deniedRestarts(ctx context.Context, raw string) error {
	for _, n := range cutoverRoles() {
		for _, authority := range []string{"request", "continuous", "schedule", "ci", "manual"} {
			c, e := actorConn(ctx, raw, n, "nft294-refused-"+authority)
			if e == nil {
				c.Close(ctx)
				return fmt.Errorf("unexpected restart admitted for %s", n)
			}
			var pe *pgconn.PgError
			if !errors.As(e, &pe) || pe.Code != "28000" {
				return fmt.Errorf("restart denial for %s is not native NOLOGIN evidence: %w", n, e)
			}
		}
	}
	return nil
}

// Compare every pre-existing application row, with only the two specifically
// introduced cutover markers excluded. Original signed/claim assertions stay intact.
func originalTables(ctx context.Context, p *pgxpool.Pool, expected map[string]Digest) error {
	got, e := Capture(ctx, p)
	if e != nil {
		return e
	}
	for table, q := range map[string]string{
		"public.indexer_jobs":          `SELECT to_jsonb(t)::text FROM indexer_jobs t WHERE id<>'` + cutoverJob + `' ORDER BY to_jsonb(t)::text`,
		"public.signed_write_receipts": `SELECT to_jsonb(t)::text FROM signed_write_receipts t WHERE id<>'` + cutoverReceipt + `' ORDER BY to_jsonb(t)::text`,
	} {
		d, e := fingerprint(ctx, p, q)
		if e != nil {
			return e
		}
		got.Tables[table] = d
	}
	return Equal(Snapshot{Tables: expected}, Snapshot{Tables: got.Tables})
}

// PrepareCutover owns a single in-process initialization/drain context. Freshness
// checks precede Bootstrap; native system IDs are read before and after bootstrap
// and database OIDs are bound before any actor or freeze mutation.
func PrepareCutover(ctx context.Context, source, target, objects string, binding []byte) (CutoverCheckpoint, error) {
	c := CutoverCheckpoint{SchemaVersion: 1, Kind: "local-pg16-frozen-cutover", CapturedAt: time.Now().UTC()}
	if e := Pair(source, target); e != nil {
		return c, e
	}
	systems := make([]string, 0, 2)
	for _, raw := range []string{source, target} {
		p, e := connect(ctx, raw, Admin, "postgres")
		if e != nil {
			return c, e
		}
		var sid string
		e = p.QueryRow(ctx, `SELECT (pg_control_system()).system_identifier::text`).Scan(&sid)
		p.Close()
		if e != nil {
			return c, e
		}
		systems = append(systems, sid)
	}
	if systems[0] == systems[1] {
		return c, errors.New("same native cluster refused before bootstrap")
	}
	preparation, e := Prepare(ctx, source, target, objects, binding)
	if e != nil {
		return c, e
	}
	s, e := connect(ctx, source, Admin, Database)
	if e != nil {
		return c, e
	}
	defer s.Close()
	t, e := connect(ctx, target, Admin, Database)
	if e != nil {
		return c, e
	}
	defer t.Close()
	c.Source, e = identity(ctx, s)
	if e != nil {
		return c, e
	}
	c.Target, e = identity(ctx, t)
	if e != nil {
		return c, e
	}
	if c.Source.SystemID != systems[0] || c.Target.SystemID != systems[1] {
		return c, errors.New("cluster changed during fresh bootstrap")
	}
	if e = emptyDestination(ctx, t); e != nil {
		return c, e
	}
	c.EmptyTargetControls, e = emptyTargetNegativeControls(ctx, t)
	if e != nil {
		return c, e
	}
	c.Checks = append(c.Checks, "committed enum and domain each pass legacy table/function-only check but are refused by namespace guard; exact objects removed and empty target reverified before transfer")
	// Actual immutable identity negative control: the guard rejects before opening
	// actor sessions or reaching ALTER ROLE. No intentionally wrong cluster is touched.
	wrong := c
	wrong.Target.DatabaseOID++
	if a, b, err := boundPair(ctx, source, target, wrong); err == nil {
		a.Close()
		b.Close()
		return c, errors.New("mismatched identity negative control unexpectedly passed")
	}
	c.Checks = append(c.Checks, "changed target database identity refused before role mutation")
	type actor struct {
		conn   *pgx.Conn
		tx     pgx.Tx
		record CutoverActor
	}
	actors := make([]actor, 0, 8)
	defer func() {
		for _, a := range actors {
			cc, cancel := context.WithTimeout(context.Background(), time.Second)
			a.conn.Close(cc)
			cancel()
		}
	}()
	for _, role := range cutoverRoles() {
		conn, err := actorConn(ctx, source, role, "nft294-source-"+role)
		if err != nil {
			return c, err
		}
		tx, err := conn.Begin(ctx)
		if err != nil {
			conn.Close(ctx)
			return c, err
		}
		rec := CutoverActor{Role: role, PID: conn.PgConn().PID(), StartAuthorities: []string{"request", "continuous", "schedule", "ci", "manual"}, Exercise: "existing SQL session only; not a deployed process inventory", Outcome: "rolled back and closed"}
		switch role {
		case "aggro_api":
			_, err = tx.Exec(ctx, `INSERT INTO signed_write_receipts(id,created_at) VALUES($1,294)`, cutoverReceipt)
			rec.Exercise = "real request receipt INSERT held until drain"
			rec.Outcome = "commit acknowledged then closed"
		case "aggro_indexer":
			_, err = tx.Exec(ctx, `INSERT INTO indexer_jobs(id,queue,payload,idempotency_key,claim_token,attempts,locked_until) VALUES($1,'local-cutover','{"fixture":"NFT-294"}','local-cutover-294',17,1,'2099-01-01')`, cutoverJob)
			rec.Exercise = "real unfinished claim INSERT held until drain"
			rec.Outcome = "commit acknowledged then closed"
		case "aggro_authorizer":
			_, err = tx.Exec(ctx, `UPDATE fee_authorizations SET wallet_cbor=wallet_cbor WHERE quote_id='local-pending'`)
			rec.Exercise = "real submitted signed-intent no-op UPDATE; terminated during drain"
			rec.Outcome = "backend terminated; uncommitted transaction rolled back"
		case "aggro_console_collector":
			_, err = tx.Exec(ctx, `UPDATE console_observe.sql_observer SET fence=fence WHERE singleton`)
			rec.Exercise = "real observer metadata no-op UPDATE held until drain"
			rec.Outcome = "commit acknowledged then closed"
		case "aggro_console_web":
			_, err = tx.Exec(ctx, `INSERT INTO console_auth.attempts(client_hash,window_start,attempts) VALUES($1,'2026-01-01',1)`, strings.Repeat("2", 64))
			rec.Exercise = "real auth-metadata INSERT rolled back; operational observations remain read-only"
		default:
			_, err = tx.Exec(ctx, `SELECT current_user`)
		}
		actors = append(actors, actor{conn, tx, rec})
		if err != nil {
			return c, fmt.Errorf("actor %s: %w", role, err)
		}
	}
	if e = setPaused(ctx, s); e != nil {
		return c, e
	}
	if e = setPaused(ctx, t); e != nil {
		return c, e
	}
	if e = paused(ctx, s); e != nil {
		return c, e
	}
	if e = noClients(ctx, s); !errors.Is(e, ErrCutoverWriters) {
		return c, errors.New("held transactions failed to block checkpoint")
	}
	c.Checks = append(c.Checks, "all eight source sessions survive NOLOGIN; checkpoint refused until drain outcomes resolve")
	for _, a := range actors {
		switch a.record.Role {
		case "aggro_authorizer":
			var terminated bool
			e = s.QueryRow(ctx, `SELECT pg_terminate_backend($1)`, a.record.PID).Scan(&terminated)
			if e == nil && !terminated {
				e = errors.New("authorizer termination not confirmed")
			}
		case "aggro_api", "aggro_indexer", "aggro_console_collector":
			e = a.tx.Commit(ctx)
		default:
			e = a.tx.Rollback(ctx)
		}
		if e != nil {
			return c, e
		}
		if e = a.conn.Close(ctx); e != nil && a.record.Role != "aggro_authorizer" {
			return c, e
		}
		c.Actors = append(c.Actors, a.record)
	}
	if e = awaitClientDrain(ctx, func(check context.Context) error { return noClients(check, s) }); e != nil {
		return c, e
	}
	if e = awaitClientDrain(ctx, func(check context.Context) error { return noClients(check, t) }); e != nil {
		return c, e
	}
	if e = deniedRestarts(ctx, source); e != nil {
		return c, e
	}
	if e = deniedRestarts(ctx, target); e != nil {
		return c, e
	}
	if e = checkSemantics(ctx, s); e != nil {
		return c, e
	}
	if e = originalTables(ctx, s, preparation.Snapshot.Tables); e != nil {
		return c, e
	}
	c.SourceSnapshot, e = Capture(ctx, s)
	if e != nil {
		return c, e
	}
	c.CanonicalCheckpoint, e = fingerprint(ctx, s, `SELECT to_jsonb(c)::text FROM chain_history_cursor c ORDER BY chain`)
	if e != nil {
		return c, e
	}
	c.Migrations = preparation.Migrations
	c.RecoveryMutationControls = preparation.RecoveryMutationControls
	c.DiagnosticBindingSHA256 = preparation.DiagnosticBindingSHA256
	c.CapturedAt = time.Now().UTC()
	c.Checks = append(c.Checks, "all eight new login/restart attempts denied natively on source and target", "no surviving application sessions; original rows/bytes/economics/NULL/claims unchanged", "schema041 recovery/history/deferred-job state and final canonical cursor captured only after drain; target empty")
	c.Limitations = []string{"Disposable local SQL sessions simulate restart paths; no live resource inventory, production application or scheduler stop is proven.", "The privileged local fixture admin/SET ROLE channel remains available solely for capture, transfer and checks; it is not a production grant or writer barrier.", "Catalog comparison covers the supported fixture queries; it is not a complete arbitrary PostgreSQL object inventory.", "The synthetic loopback peer cannot prove externally hosted provider closure/accounting, cloud billing, PITR, seven-day recovery coverage, production cutover, rollback or retirement qualification."}
	return c, nil
}

func WriteCutoverJSON(path string, v any) error {
	b, e := json.MarshalIndent(v, "", "  ")
	if e != nil {
		return e
	}
	b = append(b, '\n')
	f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	_, e = f.Write(b)
	if e == nil {
		e = f.Sync()
	}
	return errors.Join(e, f.Close())
}
func ReadCutoverCheckpoint(path, wantHash string) (CutoverCheckpoint, error) {
	var c CutoverCheckpoint
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 4*1024*1024 {
		return c, errors.New("bounded private regular checkpoint required")
	}
	b, e := os.ReadFile(path)
	if e != nil {
		return c, e
	}
	h := sha256.Sum256(b)
	if len(wantHash) != 64 || hex.EncodeToString(h[:]) != wantHash {
		return c, errors.New("private checkpoint hash differs")
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if e = d.Decode(&c); e != nil {
		return c, e
	}
	if d.Decode(new(any)) != io.EOF || c.SchemaVersion != 1 || c.Kind != "local-pg16-frozen-cutover" || len(c.Actors) != len(roleCaps) || c.Source.SystemID == c.Target.SystemID || c.CapturedAt.IsZero() || c.Source.DatabaseOID == 0 || c.Target.DatabaseOID == 0 || len(c.SourceSnapshot.Tables) == 0 || len(c.DiagnosticBindingSHA256) != 64 {
		return c, errors.New("invalid frozen cutover checkpoint")
	}
	seen := map[string]bool{}
	for _, a := range c.Actors {
		if _, ok := roleCaps[a.Role]; !ok || seen[a.Role] || a.PID == 0 {
			return c, errors.New("exact eight actor identities required")
		}
		seen[a.Role] = true
	}
	if len(c.EmptyTargetControls) != 2 {
		return c, errors.New("both real empty-target namespace controls required")
	}
	kinds := map[string]bool{}
	for _, control := range c.EmptyTargetControls {
		if (control.ObjectKind != "enum" && control.ObjectKind != "domain") || kinds[control.ObjectKind] || control.ObjectOID == 0 || control.NamespaceDependencies == 0 || !control.LegacyTableFunctionGuardPassed || !control.GuardRefused || !control.RemovedBeforeTransfer {
			return c, errors.New("incomplete empty-target namespace control")
		}
		kinds[control.ObjectKind] = true
	}
	inv, e := Inventory()
	if e != nil {
		return c, e
	}
	if !slices.Equal(inv, c.Migrations) {
		return c, errors.New("immutable migration inventory differs")
	}
	return c, nil
}

// CheckCutover performs a fresh native identity check before any transfer or
// admission. A partial/uncertain target always selects preserve-both-and-reconcile.
func CheckCutover(ctx context.Context, source, target string, c CutoverCheckpoint, hash, scenario string, binding []byte, objectsDir string) (CutoverResult, error) {
	if len(hash) != 64 {
		return CutoverResult{}, errors.New("exact checkpoint hash required")
	}
	if _, e := hex.DecodeString(hash); e != nil {
		return CutoverResult{}, errors.New("exact checkpoint hash required")
	}
	r := CutoverResult{Kind: "local-cutover-check", Scenario: scenario, CheckpointSHA256: hash, At: time.Now().UTC(), RollbackDisposition: "preserve-both-and-reconcile", TargetWriteState: "unknown"}
	if scenario != "before-transfer" && scenario != "interrupted-transfer" && scenario != "verified-transfer" {
		return r, errors.New("unsupported cutover scenario")
	}
	s, t, e := boundPair(ctx, source, target, c)
	if e != nil {
		return r, e
	}
	defer s.Close()
	defer t.Close()
	if e = paused(ctx, s); e != nil {
		return r, e
	}
	if e = paused(ctx, t); e != nil {
		return r, e
	}
	if e = noClients(ctx, s); e != nil {
		return r, e
	}
	if e = noClients(ctx, t); e != nil {
		return r, e
	}
	current, e := Capture(ctx, s)
	if e != nil {
		return r, e
	}
	if e = Equal(c.SourceSnapshot, current); e != nil {
		return r, e
	}
	if e = deniedRestarts(ctx, source); e != nil {
		return r, e
	}
	r.Checks = append(r.Checks, "exact pair/checkpoint identity; source unchanged/frozen; every source restart denied")
	if scenario != "verified-transfer" {
		if e = emptyDestination(ctx, t); e != nil {
			return r, e
		}
		r.Checks = append(r.Checks, "target still empty and all target identities paused")
		if scenario == "interrupted-transfer" {
			r.Checks = append(r.Checks, "failed single-transaction transfer reconciled to empty; source resume remains refused despite empty target")
		}
		return r, nil
	}
	h := sha256.Sum256(binding)
	if hex.EncodeToString(h[:]) != c.DiagnosticBindingSHA256 {
		return r, errors.New("diagnostic binding differs before local ownership rebind")
	}
	// First target mutation was already journalled by the launcher before restore.
	if e = BindDiagnostics(ctx, target, binding); e != nil {
		return r, e
	}
	restored, e := Capture(ctx, t)
	if e != nil {
		return r, e
	}
	if e = Equal(c.SourceSnapshot, restored); e != nil {
		return r, e
	}
	if e = checkSemantics(ctx, t); e != nil {
		return r, e
	}
	if e = checkProviderRecovery(ctx, t); e != nil {
		return r, e
	}
	if e = recoveryRoleChecks(ctx, t); e != nil {
		return r, e
	}
	if controls, err := recoveryMutationControls(ctx, t); err != nil {
		return r, err
	} else if len(controls) != len(c.RecoveryMutationControls) {
		return r, errors.New("cutover restored recovery mutation controls differ")
	}
	r.VerifiedArchiveRecords, e = verifyCutoverArchive(ctx, t, objectsDir)
	if e != nil {
		return r, e
	}
	r.Checks = append(r.Checks, "supported fixture tables, captured catalog/ACLs/sequences/invariants/schema041 recovery state equal while all target roles remain paused", "all four original archive CBOR payloads verified from restored locators; missing/corrupt/wrong-generation reads refused")
	// One explicitly admitted target backend performs the narrowly checked
	// recovery continuation, then the dedicated uncertain-COMMIT job control.
	if _, e = t.Exec(ctx, `ALTER ROLE aggro_indexer LOGIN`); e != nil {
		return r, e
	}
	defer func() {
		cc, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		t.Exec(cc, `ALTER ROLE aggro_indexer NOLOGIN`)
	}()
	lineage := "nft294-target-" + hash[:16]
	runtime, e := connect(ctx, target, "aggro_indexer", Database)
	if e != nil {
		return r, e
	}
	defer runtime.Close()
	if _, e = runtime.Exec(ctx, `SELECT set_config('application_name',$1,false)`, lineage); e != nil {
		return r, e
	}
	r.RecoveryContinuation, e = continueProviderRecovery(ctx, t, runtime)
	if e != nil {
		return r, e
	}
	// NOLOGIN blocks additional clients while this already-admitted backend is
	// deliberately retained for the original uncertain transaction control.
	if _, e = t.Exec(ctx, `ALTER ROLE aggro_indexer NOLOGIN`); e != nil {
		return r, e
	}
	postRecovery, e := Capture(ctx, t)
	if e != nil {
		return r, e
	}
	r.BeforeUncertainCommit = &postRecovery
	pooled, e := runtime.Acquire(ctx)
	if e != nil {
		return r, e
	}
	defer pooled.Release()
	writer := pooled.Conn()
	defer writer.Close(ctx)
	if writer.PgConn().PID() != r.RecoveryContinuation.SQLBackendPID {
		return r, errors.New("cutover recovery and uncertain transaction did not use one native backend")
	}
	tag, e := writer.Exec(ctx, `UPDATE indexer_jobs SET claim_token=18 WHERE id=$1 AND claim_token=17 AND attempts=1`, cutoverJob)
	if e != nil {
		return r, e
	}
	if tag.RowsAffected() != 1 {
		return r, errors.New("single target claim lineage did not advance exactly once")
	}
	tx, e := writer.Begin(ctx)
	if e != nil {
		return r, e
	}
	if _, e = tx.Exec(ctx, `UPDATE indexer_jobs SET attempts=2 WHERE id=$1 AND claim_token=18 AND attempts=1`, cutoverJob); e != nil {
		return r, e
	}
	// Deliberately dispatch COMMIT but never consume its CommandComplete/ReadyForQuery.
	// Closing the transport yields an unknown client acknowledgement, not an invented
	// native commit outcome. A separate bounded read records the eventual data state.
	writer.PgConn().Exec(ctx, "COMMIT")
	writer.PgConn().Conn().Close()
	if _, e = t.Exec(ctx, `ALTER ROLE aggro_indexer NOLOGIN`); e != nil {
		return r, e
	}
	// Wait only for this exact backend to disappear, never infer resolution from a timer.
	for {
		var live bool
		e = t.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_stat_activity WHERE pid=$1)`, writer.PgConn().PID()).Scan(&live)
		if e != nil {
			return r, e
		}
		if !live {
			break
		}
		select {
		case <-ctx.Done():
			return r, ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	var token int
	var attempts int
	if e = t.QueryRow(ctx, `SELECT claim_token,attempts FROM indexer_jobs WHERE id=$1`, cutoverJob).Scan(&token, &attempts); e != nil {
		return r, e
	}
	if token != 18 || (attempts != 1 && attempts != 2) {
		return r, errors.New("target outcome outside deliberately uncertain transaction")
	}
	// Compare all tables to the separately captured post-recovery baseline after
	// normalizing only the dedicated uncertain job's two changed columns. Original
	// recovery history/deadlines and the continued job are included without masking.
	actual, e := Capture(ctx, t)
	if e != nil {
		return r, e
	}
	normalized := actual
	normalized.Tables = make(map[string]Digest, len(actual.Tables))
	for k, v := range actual.Tables {
		normalized.Tables[k] = v
	}
	normalized.Invariants = make(map[string]Digest, len(actual.Invariants))
	for k, v := range actual.Invariants {
		normalized.Invariants[k] = v
	}
	normalized.Tables["public.indexer_jobs"], e = fingerprint(ctx, t, `SELECT (to_jsonb(j)||CASE WHEN id='`+cutoverJob+`' THEN '{"claim_token":17,"attempts":1}'::jsonb ELSE '{}'::jsonb END)::text FROM indexer_jobs j ORDER BY (to_jsonb(j)||CASE WHEN id='`+cutoverJob+`' THEN '{"claim_token":17,"attempts":1}'::jsonb ELSE '{}'::jsonb END)::text`)
	if e != nil {
		return r, e
	}
	// claimsAndWindows contains these same two columns; reconstruct its canonical query.
	normalized.Invariants["claimsAndWindows"], e = fingerprint(ctx, t, `SELECT jsonb_build_array(id,queue,payload,idempotency_key,CASE WHEN id='`+cutoverJob+`' THEN 17 ELSE claim_token END,locked_until,CASE WHEN id='`+cutoverJob+`' THEN 1 ELSE attempts END,finished_at,waiting_datum_hash,waiting_datum_outref)::text FROM indexer_jobs UNION ALL SELECT jsonb_build_array(id,pipeline,pending,body,completed_at)::text FROM work_windows UNION ALL SELECT to_jsonb(w)::text FROM window_completions w ORDER BY 1`)
	if e != nil {
		return r, e
	}
	if e = Equal(postRecovery, normalized); e != nil {
		return r, e
	}
	finalSource, e := Capture(ctx, s)
	if e != nil {
		return r, e
	}
	if e = Equal(c.SourceSnapshot, finalSource); e != nil {
		return r, e
	}
	if e = checkSemantics(ctx, t); e != nil {
		return r, e
	}
	if e = deniedRestarts(ctx, source); e != nil {
		return r, e
	}
	if e = deniedRestarts(ctx, target); e != nil {
		return r, e
	}
	if e = noClients(ctx, t); e != nil {
		return r, e
	}
	ack := false
	r.CommitAcknowledged = &ack
	r.ObservedTargetAttempts = attempts
	r.TargetLineage = lineage
	r.TargetWriteState = "writes-since-handoff"
	r.TargetSnapshot = &actual
	r.Checks = append(r.Checks, "exactly one native target indexer backend continued the transferred recovery/deferred job, then advanced the dedicated uncertain-COMMIT fixture claim", "recovery continuation has separate full before/after snapshots and narrow measured row/column/sequence delta validation; no predecessor/backoff/deadline reset", "commit acknowledgement intentionally unobserved; native post-close attempt count recorded", "all original bytes/claims/credits/NULL/economics and source checkpoint preserved", "both databases preserved while rollback/source restart refused after restore/data writes and uncertainty")
	return r, nil
}

// Read-only original-byte verification. Unlike the separate recovery rehearsal,
// this does not register a backup, evict bytes or write any restore proof row.
func verifyCutoverArchive(ctx context.Context, p *pgxpool.Pool, dir string) (int, error) {
	objects, e := OpenObjects(dir)
	if e != nil {
		return 0, e
	}
	repository := &store.EvidenceArchive{DB: &store.DB{Pool: p}, Objects: objects, Policy: archivePolicy}
	var count int
	for _, original := range archiveOriginals() {
		key := evidence.Key{Network: "preview", Kind: original.kind, Hash: original.hash}
		stored, e := repository.Lookup(ctx, key)
		if e != nil {
			return count, e
		}
		got, e := (archive.Reader{Repository: repository, Objects: objects, Policy: archivePolicy}).ReadArchived(ctx, key, stored)
		if e != nil {
			return count, e
		}
		if e = got.Verify(); e != nil {
			return count, e
		}
		if !bytes.Equal(got.CBOR, original.raw) {
			return count, errors.New("restored archive original CBOR differs")
		}
		for _, mode := range []string{"generation", "corruption", "missing"} {
			if _, e = (archive.Reader{Repository: repository, Objects: brokenObjects{objects, mode}, Policy: archivePolicy}).ReadArchived(ctx, key, stored); e == nil {
				return count, fmt.Errorf("restored archive %s accepted", mode)
			}
		}
		count++
	}
	return count, nil
}
