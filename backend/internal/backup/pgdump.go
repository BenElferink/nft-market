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
		return errors.New("invalid pg_dump boundary")
	}
	version, e := exec.CommandContext(ctx, binary, "--version").Output()
	if e != nil || !version18.Match(version) {
		return errors.New("PostgreSQL 18 pg_dump is required")
	}
	cfg := conn.Config()
	peer, ok := conn.PgConn().Conn().RemoteAddr().(*net.TCPAddr)
	if !ok {
		return errors.New("pg_dump requires admitted TCP peer")
	}
	ip, ok := netip.AddrFromSlice(peer.IP)
	if !ok {
		return errors.New("invalid database peer")
	}
	ip = ip.Unmap()
	sslmode := "require"
	if localTest && ip.IsLoopback() {
		sslmode = "disable"
	} else {
		tlsconn, ok := conn.PgConn().Conn().(interface{ ConnectionState() tls.ConnectionState })
		if !ok || !tlsconn.ConnectionState().HandshakeComplete || tlsconn.ConnectionState().Version < tls.VersionTLS12 || !ip.IsPrivate() || cfg.Host == "" || cfg.Port != 5432 {
			return errors.New("pg_dump requires the admitted private TLS boundary")
		}
	}
	cmd := exec.CommandContext(ctx, binary, "--format=custom", "--compress=none", "--no-owner", "--snapshot="+snapshot, "--lock-wait-timeout=30s")
	// No ambient PG*, HOME or service file can redirect the authenticated target.
	cmd.Env = []string{"PGHOST=" + cfg.Host, "PGHOSTADDR=" + ip.String(), "PGPORT=" + strconv.Itoa(int(cfg.Port)), "PGDATABASE=" + cfg.Database, "PGUSER=" + cfg.User, "PGPASSWORD=" + cfg.Password, "PGSSLMODE=" + sslmode, "PGSSLMINPROTOCOLVERSION=TLSv1.2", "PGCONNECT_TIMEOUT=10", "PGAPPNAME=aggro:backup-dump", "PGPASSFILE=/dev/null", "PGSSLROOTCERT=/nonexistent/aggro-root.crt", "PGSSLCERT=/nonexistent/aggro-client.crt", "PGSSLKEY=/nonexistent/aggro-client.key", "PGGSSENCMODE=disable"}
	cmd.Stdout = out
	cmd.Stderr = io.Discard
	if e = cmd.Run(); e != nil {
		return errors.New("pg_dump execution failed")
	}
	return nil
}
