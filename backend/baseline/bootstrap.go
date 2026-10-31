package baseline

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/jackc/pgx/v5"
)

var passwordFiles = []struct{ Variable, Group string }{
	{"BASELINE_API_PASSWORD_FILE", "aggro_render_api"},
	{"BASELINE_BROKER_PASSWORD_FILE", "aggro_render_broker"},
	{"BASELINE_AUTHORIZER_PASSWORD_FILE", "aggro_render_authorizer"},
	{"BASELINE_CONSOLE_PASSWORD_FILE", "aggro_render_console"},
	{"BASELINE_BACKUP_PASSWORD_FILE", "aggro_render_backup"},
}

// BootstrapFromFiles is the zero-argument command's owner-only operation. It
// reads only the five fixed file variables, validates every secret before any
// mutation, provisions groups, applies the baseline, then provisions logins.
// A failed later native role grant may leave a safe partial bootstrap; retry is
// idempotent for this same baseline and exact safe roles. Nothing is activated.
// Callers must not log connection configuration, file contents or SQL bind data.
func BootstrapFromFiles(ctx context.Context, conn *pgx.Conn) error {
	known := map[string]bool{}
	for _, spec := range passwordFiles {
		known[spec.Variable] = true
	}
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "BASELINE_") && strings.HasSuffix(key, "_PASSWORD_FILE") && !known[key] {
			return errors.New("unsupported baseline password-file variable")
		}
	}
	passwords := make([]string, len(passwordFiles))
	for i, spec := range passwordFiles {
		password, err := readPasswordFile(os.Getenv(spec.Variable))
		if err != nil {
			return errors.New(spec.Variable + " is missing or unsafe")
		}
		passwords[i] = password
	}
	if err := verifyOwner(ctx, conn); err != nil {
		return err
	}
	if err := ProvisionGroups(ctx, conn); err != nil {
		return errors.New("baseline capability provisioning failed")
	}
	if _, err := Apply(ctx, conn); err != nil {
		return errors.New("fresh baseline installation refused; inspect native database identity and permissions")
	}
	for i, spec := range passwordFiles {
		if err := ProvisionLogin(ctx, conn, spec.Group, passwords[i]); err != nil {
			return errors.New(spec.Variable + " login provisioning refused")
		}
	}
	return nil
}

func readPasswordFile(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("password file must be absolute")
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return "", errors.New("password file unavailable")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 130 || info.Mode().Perm()&0022 != 0 {
		return "", errors.New("unsafe password file")
	}
	raw, err := io.ReadAll(io.LimitReader(f, 131))
	if err != nil {
		return "", errors.New("password file unavailable")
	}
	password := strings.TrimSuffix(strings.TrimSuffix(string(raw), "\n"), "\r")
	if !generatedPassword.MatchString(password) {
		return "", errors.New("invalid generated password")
	}
	return password, nil
}

func verifyOwner(ctx context.Context, q Querier) error {
	var owner bool
	var name string
	if err := q.QueryRow(ctx, `SELECT pg_catalog.pg_get_userbyid(datdba)=current_user,current_user FROM pg_catalog.pg_database WHERE datname=current_database()`).Scan(&owner, &name); err != nil || !owner {
		return errors.New("baseline operation requires the actual database owner")
	}
	for _, group := range Groups {
		if name == group || name == group+"_login" {
			return errors.New("runtime identity cannot own the baseline")
		}
	}
	return nil
}
