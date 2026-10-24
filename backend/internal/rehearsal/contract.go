// Package rehearsal verifies disposable local logical migration and recovery.
// It has no cloud clients and cannot authorize a target restore or PITR claim.
package rehearsal

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/benelferink/nft-market/backend/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const Database = "aggro_rehearsal"
const Admin = "aggro_rehearsal_admin"

// These are the reviewed milestone03 login-role caps, including revision overlap.
// They are a local fixture, not observed Cloud SQL capacity.
var roleCaps = map[string]int{
	"aggro_api": 32, "aggro_authorizer": 8, "aggro_indexer": 16,
	"aggro_console_web": 8, "aggro_console_collector": 4,
	"aggro_capacity_controller": 4, "aggro_migrator": 2, "aggro_operator": 2,
}

type Migration struct {
	ID     string `json:"id"`
	SHA256 string `json:"sha256"`
	Phase  string `json:"phase"`
	Index  string `json:"index,omitempty"`
}

func Inventory() ([]Migration, error) {
	var result []Migration
	for _, dir := range []string{".", "concurrent"} {
		entries, err := migrations.Files.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		for _, f := range entries {
			if f.IsDir() || !strings.HasSuffix(f.Name(), ".sql") {
				continue
			}
			name := f.Name()
			path := name
			if dir != "." {
				path = dir + "/" + name
			}
			body, err := migrations.Files.ReadFile(path)
			if err != nil {
				return nil, err
			}
			sum := sha256.Sum256(body)
			phase := "transactional"
			index := ""
			if dir == "concurrent" {
				phase = "concurrent-after-transactional"
				m := regexp.MustCompile(`(?is)^\s*CREATE\s+INDEX\s+CONCURRENTLY\s+IF\s+NOT\s+EXISTS\s+([a-z][a-z0-9_]*)\b`).FindSubmatch(body)
				if m == nil {
					return nil, fmt.Errorf("unsupported concurrent migration %s", name)
				}
				index = string(m[1])
			}
			result = append(result, Migration{path, hex.EncodeToString(sum[:]), phase, index})
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result, nil
}

// LocalURL deliberately supports only the two fresh Docker fixtures. Rejecting
// alternate hosts/options prevents an environment variable selecting production.
func LocalURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "postgresql" || u.Hostname() != "127.0.0.1" || u.Path != "/postgres" || u.User == nil || u.User.Username() != Admin || u.Fragment != "" {
		return nil, errors.New("only the loopback rehearsal bootstrap URL is allowed")
	}
	if _, ok := u.User.Password(); ok {
		return nil, errors.New("rehearsal fixture must not accept credentials")
	}
	n, err := strconv.Atoi(u.Port())
	if err != nil || n < 1024 || n > 65535 || n == 55690 {
		return nil, errors.New("invalid or reserved rehearsal port")
	}
	q := u.Query()
	if len(q) != 1 || len(q["sslmode"]) != 1 || q.Get("sslmode") != "disable" {
		return nil, errors.New("unexpected local connection options")
	}
	cfg, err := pgx.ParseConfig(raw)
	if err != nil || cfg.Host != "127.0.0.1" || cfg.TLSConfig != nil || len(cfg.Fallbacks) > 0 {
		return nil, errors.New("unexpected connection routing")
	}
	return u, nil
}
func Pair(source, target string) error {
	s, e := LocalURL(source)
	if e != nil {
		return e
	}
	t, e := LocalURL(target)
	if e != nil {
		return e
	}
	if s.Host == t.Host {
		return errors.New("source and target must be separate disposable servers")
	}
	return nil
}
func connect(ctx context.Context, raw, role, database string) (*pgxpool.Pool, error) {
	u, err := LocalURL(raw)
	if err != nil {
		return nil, err
	}
	u.User = url.User(role)
	u.Path = "/" + database
	c, err := pgxpool.ParseConfig(u.String())
	if err != nil {
		return nil, errors.New("invalid local pool")
	}
	c.MaxConns = 1
	c.MinConns = 0
	p, err := pgxpool.NewWithConfig(ctx, c)
	if err != nil {
		return nil, err
	}
	if err = p.Ping(ctx); err != nil {
		p.Close()
		return nil, err
	}
	return p, nil
}
func Bootstrap(ctx context.Context, raw string) error {
	p, err := connect(ctx, raw, Admin, "postgres")
	if err != nil {
		return err
	}
	defer p.Close()
	var version int
	if err = p.QueryRow(ctx, `SELECT current_setting('server_version_num')::integer`).Scan(&version); err != nil {
		return err
	}
	if version < 160000 || version >= 170000 {
		return errors.New("PostgreSQL 16 is required")
	}
	// Refuse any pre-existing application database, custom role or schema,
	// including unrelated data that happens to use the expected admin name.
	var fresh bool
	err = p.QueryRow(ctx, `SELECT NOT EXISTS(SELECT FROM pg_database WHERE datname NOT IN('postgres','template0','template1','aggro_rehearsal_admin')) AND NOT EXISTS(SELECT FROM pg_roles WHERE rolname<>'aggro_rehearsal_admin' AND (oid>=16384 OR rolname !~ '^pg_'))`).Scan(&fresh)
	if err != nil {
		return err
	}
	if !fresh {
		return errors.New("fixture cluster contains unrelated databases or roles")
	}
	for _, name := range []string{"postgres", Admin} {
		var exists bool
		if err = p.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_database WHERE datname=$1)`, name).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			continue
		}
		d, e := connect(ctx, raw, Admin, name)
		if e != nil {
			return e
		}
		e = d.QueryRow(ctx, `SELECT NOT EXISTS(SELECT FROM pg_namespace WHERE nspname NOT IN('pg_catalog','information_schema','pg_toast','public') AND nspname !~ '^pg_(temp|toast_temp)_') AND NOT EXISTS(SELECT FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname='public') AND NOT EXISTS(SELECT FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace WHERE n.nspname='public')`).Scan(&fresh)
		d.Close()
		if e != nil {
			return e
		}
		if !fresh {
			return errors.New("fixture database contains existing user objects")
		}
	}
	var exists bool
	if err = p.QueryRow(ctx, `SELECT EXISTS(SELECT FROM pg_database WHERE datname=$1) OR EXISTS(SELECT FROM pg_roles WHERE rolname='aggro_migrator')`, Database).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return errors.New("fixture server is not fresh; refusing existing roles/database")
	}
	names := make([]string, 0, len(roleCaps))
	for n := range roleCaps {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		_, err = p.Exec(ctx, `CREATE ROLE `+pgx.Identifier{n}.Sanitize()+` LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS CONNECTION LIMIT `+strconv.Itoa(roleCaps[n]))
		if err != nil {
			return err
		}
	}
	if _, err = p.Exec(ctx, `CREATE ROLE aggro_console_diagnostics NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS INHERIT`); err != nil {
		return err
	}
	if _, err = p.Exec(ctx, `CREATE DATABASE aggro_rehearsal OWNER aggro_migrator TEMPLATE template0 ENCODING 'UTF8'`); err != nil {
		return err
	}
	if _, err = p.Exec(ctx, `REVOKE ALL ON DATABASE aggro_rehearsal FROM PUBLIC`); err != nil {
		return err
	}
	for _, n := range names {
		if _, err = p.Exec(ctx, `GRANT CONNECT ON DATABASE aggro_rehearsal TO `+pgx.Identifier{n}.Sanitize()); err != nil {
			return err
		}
		search := "pg_catalog, public"
		if n == "aggro_migrator" {
			search = "public, pg_catalog"
		}
		if _, err = p.Exec(ctx, `ALTER ROLE `+pgx.Identifier{n}.Sanitize()+` IN DATABASE aggro_rehearsal SET search_path TO `+search); err != nil {
			return err
		}
		if _, err = p.Exec(ctx, `ALTER ROLE `+pgx.Identifier{n}.Sanitize()+` IN DATABASE aggro_rehearsal SET statement_timeout TO '60s'`); err != nil {
			return err
		}
	}
	if _, err = p.Exec(ctx, `ALTER DATABASE aggro_rehearsal SET timezone TO 'UTC'`); err != nil {
		return err
	}
	if _, err = p.Exec(ctx, `ALTER DATABASE aggro_rehearsal SET default_transaction_isolation TO 'read committed'`); err != nil {
		return err
	}
	d, err := connect(ctx, raw, "aggro_migrator", Database)
	if err != nil {
		return err
	}
	defer d.Close()
	_, err = d.Exec(ctx, `REVOKE CREATE ON SCHEMA public FROM PUBLIC`)
	return err
}
