package backup

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/netip"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"syscall"

	"github.com/jackc/pgx/v5"
)

var snapshotPattern = regexp.MustCompile(`^[0-9A-Fa-f]+-[0-9A-Fa-f]+-[0-9]+$`)
var version18 = regexp.MustCompile(`^pg_dump \(PostgreSQL\) 18(?:\.[0-9]+)?(?:\s|$)`)

// PGDump requires an absolute, image-owned PostgreSQL 18 executable. Its second
// connection pins the already-admitted SQL session's peer IP and exact identity.
// Credentials are only child environment values; arguments/errors omit them.
func PGDump(binary string) DumpFunc {
	return func(ctx context.Context, conn *pgx.Conn, snapshot string, out io.Writer) error {
		return pgDump(ctx, binary, conn, snapshot, out, false)
	}
}
func pgDump(ctx context.Context, binary string, conn *pgx.Conn, snapshot string, out io.Writer, localTest bool) error {
	if !strings.HasPrefix(binary, "/") || conn == nil || !snapshotPattern.MatchString(snapshot) {
		return dumpFail("invalid pg_dump boundary")
	}
	version, e := exec.CommandContext(ctx, binary, "--version").Output()
	if e != nil || !version18.Match(version) {
		return dumpFail("PostgreSQL 18 pg_dump is required")
	}
	cfg := conn.Config()
	peer, ok := conn.PgConn().Conn().RemoteAddr().(*net.TCPAddr)
	if !ok {
		return dumpFail("pg_dump requires admitted TCP peer")
	}
	ip, ok := netip.AddrFromSlice(peer.IP)
	if !ok {
		return dumpFail("invalid database peer")
	}
	ip = ip.Unmap()
	sslmode := "require"
	if localTest && ip.IsLoopback() {
		sslmode = "disable"
	} else {
		tlsconn, ok := conn.PgConn().Conn().(interface{ ConnectionState() tls.ConnectionState })
		if !ok || !tlsconn.ConnectionState().HandshakeComplete || tlsconn.ConnectionState().Version < tls.VersionTLS12 || !ip.IsPrivate() || cfg.Host == "" || cfg.Port != 5432 {
			return dumpFail("pg_dump requires the admitted private TLS boundary")
		}
	}
	cmd := exec.CommandContext(ctx, binary, "--format=custom", "--compress=zstd:3", "--no-owner", "--snapshot="+snapshot, "--lock-wait-timeout=30s")
	// No ambient PG*, HOME or service file can redirect the authenticated target.
	cmd.Env = []string{"PGHOST=" + cfg.Host, "PGHOSTADDR=" + ip.String(), "PGPORT=" + strconv.Itoa(int(cfg.Port)), "PGDATABASE=" + cfg.Database, "PGUSER=" + cfg.User, "PGPASSWORD=" + cfg.Password, "PGSSLMODE=" + sslmode, "PGSSLMINPROTOCOLVERSION=TLSv1.2", "PGCONNECT_TIMEOUT=10", "PGAPPNAME=aggro:backup-dump", "PGPASSFILE=/dev/null", "PGSSLROOTCERT=/nonexistent/aggro-root.crt", "PGSSLCERT=/nonexistent/aggro-client.crt", "PGSSLKEY=/nonexistent/aggro-client.key", "PGGSSENCMODE=disable"}
	cmd.Stdout = out
	stderr := &errorLine{secrets: []string{cfg.Password}}
	cmd.Stderr = stderr
	if e = cmd.Run(); e != nil {
		return dumpFail(exitReason(e, stderr.String()))
	}
	return nil
}

// DumpError carries a sanitized pg_dump failure: never a DSN, credential,
// environment value or row data, and at most one bounded stderr error line.
type DumpError struct{ Reason string }

func (e *DumpError) Error() string { return e.Reason }
func dumpFail(reason string) error { return &DumpError{Reason: reason} }

func exitReason(e error, line string) string {
	reason := "pg_dump process failed"
	var exit *exec.ExitError
	if errors.As(e, &exit) {
		if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			reason = "pg_dump killed by signal " + status.Signal().String()
		} else {
			reason = "pg_dump exited with code " + strconv.Itoa(exit.ExitCode())
		}
	}
	if line != "" {
		reason += ": " + line
	}
	return reason
}

const maxErrorLine = 300

// errorLine keeps only the first "pg_dump: error:" line, truncated and stripped of
// non-printable bytes, and always drains stderr without unbounded buffering.
type errorLine struct {
	secrets []string
	cur     []byte
	line    string
	found   bool
}

func (w *errorLine) Write(p []byte) (int, error) {
	for _, b := range p {
		if b == '\n' {
			w.finish()
		} else if len(w.cur) < 4*maxErrorLine {
			w.cur = append(w.cur, b)
		}
	}
	return len(p), nil
}

func (w *errorLine) finish() {
	if !w.found && strings.HasPrefix(string(w.cur), "pg_dump: error:") {
		w.found = true
		w.line = sanitizeLine(string(w.cur), w.secrets)
	}
	w.cur = w.cur[:0]
}

func (w *errorLine) String() string {
	w.finish()
	return w.line
}

func sanitizeLine(s string, secrets []string) string {
	for _, secret := range secrets {
		if secret != "" {
			s = strings.ReplaceAll(s, secret, "[redacted]")
		}
	}
	var b strings.Builder
	for _, r := range s {
		if r < 0x20 || r > 0x7e {
			r = ' '
		}
		if b.Len() >= maxErrorLine {
			break
		}
		b.WriteRune(r)
	}
	return b.String()
}
