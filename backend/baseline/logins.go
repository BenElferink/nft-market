package baseline

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/pbkdf2"
)

type LoginSpec struct {
	Name, Group     string
	ConnectionLimit int
}

// LoginForGroup is the fixed native role allocation. Limits admit two revisions:
// two connections per request service, broker four plus one reserved source-lease renewal connection,
// and one backup connection. The combined limit is 20, not a capacity claim.
// APILoginRaisedLimit is the API login's raised connection cap (#373): eight
// pool connections per instance, two instances, two overlapping revisions.
// Provisioning still creates the API login with 4; the fixed owner command
// raise-api-login-capacity-v1 raises it, and Verify accepts either.
const APILoginRaisedLimit = 32

// AcceptedConnectionLimits are the connection caps Verify admits for a login.
func (s LoginSpec) AcceptedConnectionLimits() []int {
	if s.Group == "aggro_render_api" {
		return []int{s.ConnectionLimit, APILoginRaisedLimit}
	}
	return []int{s.ConnectionLimit}
}

func LoginForGroup(group string) (LoginSpec, error) {
	limits := map[string]int{"aggro_render_api": 4, "aggro_render_broker": 10, "aggro_render_authorizer": 4, "aggro_render_backup": 2}
	limit, ok := limits[group]
	if !ok {
		return LoginSpec{}, errors.New("unknown database workload capability")
	}
	return LoginSpec{Name: group + "_login", Group: group, ConnectionLimit: limit}, nil
}

var generatedPassword = regexp.MustCompile(`^[A-Za-z0-9_-]{32,128}$`)

// ProvisionLogin accepts a caller-generated high-entropy password as data; it
// never logs or returns it. Only its salted SCRAM verifier crosses the SQL bind
// boundary. The server helper is SECURITY INVOKER, owner-only, and cannot elevate
// an unprivileged caller. Unsafe preexisting roles/memberships are refused.
func ProvisionLogin(ctx context.Context, conn *pgx.Conn, group, password string) error {
	spec, err := LoginForGroup(group)
	if err != nil {
		return err
	}
	if !generatedPassword.MatchString(password) {
		return errors.New("database password must be 32-128 generated ASCII URL-safe characters")
	}
	verifier, err := scramVerifier(password)
	if err != nil {
		return errors.New("database credential preparation failed")
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		return errors.New("database login provisioning unavailable")
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", lockKey); err != nil {
		return errors.New("database login provisioning unavailable")
	}
	if err = verifyOwner(ctx, tx); err != nil {
		return err
	}
	if err = verifyGroups(ctx, tx); err != nil {
		return err
	}
	var max, reserved, superReserved int
	if err = tx.QueryRow(ctx, `SELECT current_setting('max_connections')::integer,current_setting('reserved_connections')::integer,current_setting('superuser_reserved_connections')::integer`).Scan(&max, &reserved, &superReserved); err != nil || max-reserved-superReserved < 26 {
		return errors.New("database lacks the 20 runtime plus 6 operator connection allowance")
	}
	// Do not expose PostgreSQL error details: bind verifiers are sensitive too.
	if _, err = tx.Exec(ctx, "SELECT operations.provision_runtime_login($1,$2,$3,$4)", spec.Name, spec.Group, spec.ConnectionLimit, verifier); err != nil {
		return errors.New("runtime login provisioning refused; verify native role ownership, memberships and privileges")
	}
	if err = tx.Commit(ctx); err != nil {
		return errors.New("runtime login provisioning commit unavailable")
	}
	return nil
}

func scramVerifier(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	const rounds = 32768
	salted := pbkdf2.Key([]byte(password), salt, rounds, 32, sha256.New)
	mac := hmac.New(sha256.New, salted)
	mac.Write([]byte("Client Key"))
	stored := sha256.Sum256(mac.Sum(nil))
	mac = hmac.New(sha256.New, salted)
	mac.Write([]byte("Server Key"))
	server := mac.Sum(nil)
	b64 := base64.StdEncoding.EncodeToString
	return fmt.Sprintf("SCRAM-SHA-256$%d:%s$%s:%s", rounds, b64(salt), b64(stored[:]), b64(server)), nil
}
