package store

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/baseline"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func stepOf(t *testing.T, err error) string {
	t.Helper()
	var admission *AdmissionError
	if !errors.As(err, &admission) {
		t.Fatalf("not an admission error: %v", err)
	}
	return admission.Step
}

type failingQuerier struct{ err error }

func (q failingQuerier) QueryRow(context.Context, string, ...any) pgx.Row { return failingRow(q) }

type failingRow struct{ err error }

func (r failingRow) Scan(...any) error { return r.err }

func TestAdmissionFailureMapsStepSQLStateAndDeadlineOnly(t *testing.T) {
	baselineStep := baseline.VerifyIdentity(context.Background(), failingQuerier{errors.New("driver text")})
	baselineTimeout := baseline.VerifyIdentity(context.Background(), failingQuerier{context.DeadlineExceeded})
	leaky := func(code string) error {
		return &pgconn.PgError{Severity: "FATAL", Code: code, Message: `password authentication failed for user "backup_login" host db.internal`}
	}
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"baseline step", baselineStep, baseline.StepIdentity},
		{"baseline step wrapped", fmt.Errorf("pool: %w", baselineStep), baseline.StepIdentity},
		{"baseline deadline", baselineTimeout, StepTimeout},
		{"bad password", leaky("28P01"), StepAuth},
		{"invalid authorization", fmt.Errorf("failed to connect: %w", leaky("28000")), StepAuth},
		{"role connection limit", leaky("53300"), StepRoleConnLimit},
		{"other server error", leaky("57P01"), StepConnect},
		{"deadline", fmt.Errorf("dial: %w", context.DeadlineExceeded), StepTimeout},
		{"net timeout", &net.OpError{Op: "dial", Err: timeoutError{}}, StepTimeout},
		{"anything else", errors.New("connection refused"), StepConnect},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := admissionFailure(tc.err)
			if got.Step != tc.want {
				t.Fatalf("step %q, want %q", got.Step, tc.want)
			}
			if got.Error() != "database admission failed: step="+tc.want {
				t.Fatalf("unexpected text %q", got.Error())
			}
		})
	}
}

type timeoutError struct{}

func (timeoutError) Error() string   { return "i/o timeout" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return true }

// fakePostgres is a server that speaks only the startup handshake. serve gets the
// connection after the startup packet has been read.
func fakePostgres(t *testing.T, serve func(net.Conn)) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				var size [4]byte
				if _, err := io.ReadFull(c, size[:]); err != nil {
					return
				}
				if _, err := io.CopyN(io.Discard, c, int64(binary.BigEndian.Uint32(size[:]))-4); err != nil {
					return
				}
				serve(c)
			}()
		}
	}()
	return l.Addr().String()
}

func pgMessage(kind byte, body []byte) []byte {
	out := []byte{kind, 0, 0, 0, 0}
	binary.BigEndian.PutUint32(out[1:], uint32(4+len(body)))
	return append(out, body...)
}
func refuse(code, message string) func(net.Conn) {
	return func(c net.Conn) {
		body := []byte{}
		for _, field := range [][2]string{{"S", "FATAL"}, {"V", "FATAL"}, {"C", code}, {"M", message}} {
			body = append(append(body, field[0][0]), append([]byte(field[1]), 0)...)
		}
		c.Write(pgMessage('E', append(body, 0)))
	}
}

// admit completes the handshake: AuthenticationOk, then ReadyForQuery.
func admit(c net.Conn) {
	c.Write(append(pgMessage('R', []byte{0, 0, 0, 0}), pgMessage('Z', []byte{'I'})...))
	for { // answer the pool's ping (an empty query) until the client closes
		var header [5]byte
		if _, err := io.ReadFull(c, header[:]); err != nil {
			return
		}
		if _, err := io.CopyN(io.Discard, c, int64(binary.BigEndian.Uint32(header[1:]))-4); err != nil || header[0] == 'X' {
			return
		}
		if header[0] == 'Q' {
			c.Write(append(pgMessage('I', nil), pgMessage('Z', []byte{'I'})...))
		}
	}
}

func startFakePool(t *testing.T, addr, workload string, startup time.Duration, verify func(context.Context, *pgx.Conn) error) (*DB, error) {
	t.Helper()
	pc, err := pgxpool.ParseConfig("postgres://leakuser:leakpassword@" + addr + "/leakdb?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	pc.MaxConns = 1
	c := config.Config{Runtime: config.DatabaseRuntime{Workload: workload, StartupTimeout: startup}}
	db, err := startPool(context.Background(), c, pc, verify)
	if err == nil {
		t.Cleanup(db.Close)
	}
	return db, err
}

func noVerify(context.Context, *pgx.Conn) error { return nil }

// The driver error of a refused login carries the host and user; the admission
// error carries neither.
func requireNoLeak(t *testing.T, err error) {
	t.Helper()
	for _, secret := range []string{"leakuser", "leakpassword", "leakdb", "127.0.0.1", "SQLSTATE", "28P01", "53300", "authentication failed", "too many"} {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("admission error leaks %q: %v", secret, err)
		}
	}
}

func TestStartPoolNamesTheStepOfAFailedConnection(t *testing.T) {
	for _, tc := range []struct {
		name string
		step string
		addr func(*testing.T) string
		wait time.Duration
	}{
		{"wrong password", StepAuth, func(t *testing.T) string {
			return fakePostgres(t, refuse("28P01", `password authentication failed for user "leakuser"`))
		}, 5 * time.Second},
		{"role login cap", StepRoleConnLimit, func(t *testing.T) string {
			return fakePostgres(t, refuse("53300", `too many connections for role "leakuser"`))
		}, 5 * time.Second},
		{"unrelated server error", StepConnect, func(t *testing.T) string {
			return fakePostgres(t, refuse("3D000", `database "leakdb" does not exist`))
		}, 5 * time.Second},
		{"server never answers", StepTimeout, func(t *testing.T) string {
			return fakePostgres(t, func(c net.Conn) { io.Copy(io.Discard, c) })
		}, time.Second},
		{"nothing listening", StepConnect, func(t *testing.T) string {
			l, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			addr := l.Addr().String()
			l.Close()
			return addr
		}, 5 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, err := startFakePool(t, tc.addr(t), "backup", tc.wait, noVerify)
			if db != nil || err == nil {
				t.Fatal("failed connection admitted")
			}
			if got := stepOf(t, err); got != tc.step {
				t.Fatalf("step %q, want %q (%v)", got, tc.step, err)
			}
			requireNoLeak(t, err)
		})
	}
}

// pgxpool's Ping must hand back what AfterConnect returned, still reachable with
// errors.As. This is the assumption the whole feature stands on.
func TestStartPoolKeepsTheAfterConnectStepThroughPing(t *testing.T) {
	addr := fakePostgres(t, admit)
	for _, tc := range []struct {
		name   string
		verify func(context.Context, *pgx.Conn) error
		want   string
	}{
		{"baseline refusal", func(ctx context.Context, _ *pgx.Conn) error {
			return baseline.VerifyIdentity(ctx, failingQuerier{errors.New(`relation "operations.database_identity" does not exist`)})
		}, baseline.StepIdentity},
		{"owner check", func(ctx context.Context, _ *pgx.Conn) error { return &AdmissionError{Step: StepOwner} }, StepOwner},
		{"deadline in the check", func(ctx context.Context, _ *pgx.Conn) error {
			return baseline.VerifyIdentity(ctx, failingQuerier{context.DeadlineExceeded})
		}, StepTimeout},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, err := startFakePool(t, addr, "backup", 5*time.Second, tc.verify)
			if db != nil || err == nil {
				t.Fatal("refused admission admitted")
			}
			if got := stepOf(t, err); got != tc.want {
				t.Fatalf("step %q, want %q", got, tc.want)
			}
			requireNoLeak(t, err)
		})
	}
	if db, err := startFakePool(t, addr, "backup", 5*time.Second, noVerify); err != nil || db == nil {
		t.Fatal("admitted connection refused", err)
	}
}

func TestStartPoolNamesTheStepOfARefusedLeaseConnection(t *testing.T) {
	addr := fakePostgres(t, admit)
	var calls atomic.Int32
	verify := func(ctx context.Context, _ *pgx.Conn) error {
		if calls.Add(1) == 1 {
			return nil // the shared pool's first connection
		}
		return baseline.VerifyIdentity(ctx, failingQuerier{errors.New("driver text")})
	}
	_, err := startFakePool(t, addr, "worker", 5*time.Second, verify)
	if err == nil || stepOf(t, err) != baseline.StepIdentity || !strings.Contains(err.Error(), "lease") {
		t.Fatal(err)
	}
	requireNoLeak(t, err)
}

// An unknown forward_upgrades row is the refusal the backup hit on 26 Nov; the
// log must say which check refused, and the identity check before it must pass.
func TestStartPoolNamesForwardReceiptsForUnknownReceiptRow(t *testing.T) {
	db, raw := integrationDB(t)
	ctx := context.Background()
	open := func() (*DB, error) {
		pc, err := pgxpool.ParseConfig(raw)
		if err != nil {
			t.Fatal(err)
		}
		pc.MaxConns = 1
		pc.ConnConfig.TLSConfig = nil
		pc.ConnConfig.Fallbacks = nil
		pc.ConnConfig.RuntimeParams = map[string]string{"application_name": "aggro:backup", "search_path": baseline.SearchPath}
		c := config.Config{Runtime: config.DatabaseRuntime{Workload: "backup", StartupTimeout: 20 * time.Second}}
		return startPool(ctx, c, pc, func(ctx context.Context, conn *pgx.Conn) error {
			return baseline.Verify(ctx, conn, "aggro_render_backup")
		})
	}
	// With every receipt known, the disposable owner login passes identity and the
	// receipt checks and is refused only by the login capability check.
	pool, err := open()
	if pool != nil || err == nil || stepOf(t, err) != baseline.StepLoginCapability {
		t.Fatal("baseline fixture should reach the login check:", err)
	}
	if _, err = db.Pool.Exec(ctx, "INSERT INTO operations.forward_upgrades SELECT 'unknown',artifact_sha256,base_sha256,installed_at FROM operations.forward_upgrades WHERE id='utxorpc-expiry-reclaim-v1'"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = db.Pool.Exec(context.Background(), "DELETE FROM operations.forward_upgrades WHERE id='unknown'")
	})
	pool, err = open()
	if pool != nil || err == nil {
		t.Fatal("unknown forward receipt admitted")
	}
	if err.Error() != "database admission failed: step=forward-receipts" {
		t.Fatal(err)
	}
}

func TestOwnerAdmissionNamesOwnerStepAndDeadline(t *testing.T) {
	db, _ := integrationDB(t)
	ctx := context.Background()
	conn, err := db.Pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	if err = verifyOwnerBootstrap(ctx, conn.Conn()); err != nil {
		t.Fatal("actual owner refused:", err)
	}
	if _, err = conn.Exec(ctx, "SET ROLE aggro_render_broker"); err != nil {
		t.Fatal(err)
	}
	if got := stepOf(t, verifyOwnerBootstrap(ctx, conn.Conn())); got != StepOwner {
		t.Fatal("impersonated runtime role:", got)
	}
	if _, err = conn.Exec(ctx, "RESET ROLE"); err != nil {
		t.Fatal(err)
	}
	expired, cancel := context.WithTimeout(ctx, -time.Second)
	defer cancel()
	if got := stepOf(t, verifyOwnerBootstrap(expired, conn.Conn())); got != StepTimeout {
		t.Fatal("expired owner check:", got)
	}
}
