package main

import (
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/baseline"
	"github.com/jackc/pgx/v5"
)

// The fixed owner-command wrappers are exercised against a real PG18 owner
// connection; only the Render owner-URL admission gate is bypassed.
func TestRetirementCommandsReportFieldsAndStableReasons(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL absent; PostgreSQL18 integration not run")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	admin, err := pgx.Connect(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	cleanup := func(c context.Context) {
		admin.Exec(c, "DROP DATABASE IF EXISTS aggro_cmd_retire WITH (FORCE)")
		for _, role := range []string{"aggro_render_console_login", "aggro_render_console"} {
			admin.Exec(c, "DROP OWNED BY "+role)
			admin.Exec(c, "DROP ROLE IF EXISTS "+role)
		}
	}
	cleanup(ctx)
	t.Cleanup(func() { cleanup(context.Background()) })
	if _, err = admin.Exec(ctx, "CREATE DATABASE aggro_cmd_retire"); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(raw)
	u.Path = "/aggro_cmd_retire"
	owner, err := pgx.Connect(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close(ctx)
	if err = baseline.ProvisionGroups(ctx, owner); err != nil {
		t.Fatal(err)
	}
	if installed, err := baseline.Apply(ctx, owner); err != nil || !installed {
		t.Fatal(installed, err)
	}
	if _, err = baseline.ApplyProviderRecoveryUpgrade(ctx, owner); err != nil {
		t.Fatal(err)
	}
	// A real verifier for a known test password: CI clusters require password auth.
	const consolePassword = "console-login-test-only"
	verifier := scramSHA256Verifier(t, consolePassword)
	if _, err = owner.Exec(ctx, "SELECT operations.provision_runtime_login('aggro_render_console_login','aggro_render_console',4,$1)", verifier); err != nil {
		t.Fatal(err)
	}
	code := func(err error) string {
		var refusal *baseline.Refusal
		if !errors.As(err, &refusal) {
			t.Fatal("no stable refusal code", err)
		}
		return refusal.Code
	}
	// Inventory mismatch.
	if _, err = owner.Exec(ctx, "CREATE TABLE console_observe.extra(id int)"); err != nil {
		t.Fatal(err)
	}
	if _, err = runFixedUpgrade(ctx, "check-retire-console-v1", owner); err == nil || code(err) != "inventory-mismatch" {
		t.Fatal("inventory mismatch code", err)
	}
	if _, err = owner.Exec(ctx, "DROP TABLE console_observe.extra"); err != nil {
		t.Fatal(err)
	}
	// Live console session.
	lu, _ := url.Parse(u.String())
	lu.User = url.UserPassword("aggro_render_console_login", consolePassword)
	session, err := pgx.Connect(ctx, lu.String())
	if err != nil {
		t.Fatal("console login connection failed", err)
	}
	if _, err = runFixedUpgrade(ctx, "check-retire-console-v1", owner); err == nil || code(err) != "console-sessions-present" {
		t.Fatal("live session code", err)
	}
	session.Close(ctx)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		var live bool
		if err = owner.QueryRow(ctx, "SELECT EXISTS(SELECT FROM pg_stat_activity WHERE usename='aggro_render_console_login')").Scan(&live); err != nil {
			t.Fatal(err)
		}
		if !live {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("console session did not close")
		}
	}
	decode := func(doc any) map[string]any {
		raw, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		var out map[string]any
		if err = json.Unmarshal(raw, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	expect := func(got map[string]any, want map[string]any) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("unexpected fields: %v", got)
		}
		for key, value := range want {
			if got[key] != value {
				t.Fatalf("%s = %v, want %v in %v", key, got[key], value, got)
			}
		}
	}
	sha := baseline.ConsoleRetirementSHA256()
	check, err := runFixedUpgrade(ctx, "check-retire-console-v1", owner)
	if err != nil {
		t.Fatal(err)
	}
	expect(decode(check), map[string]any{"upgrade": baseline.ConsoleRetirementUpgrade, "artifactSHA256": sha, "wouldApply": true, "committed": false, "baseIdentity": baseline.Identity, "tradingEnabled": false})
	var still bool
	if err = owner.QueryRow(ctx, "SELECT to_regnamespace('console_auth') IS NOT NULL AND (SELECT count(*) FROM operations.forward_upgrades)=1").Scan(&still); err != nil || !still {
		t.Fatal("check changed the database", err)
	}
	applied, err := runFixedUpgrade(ctx, "upgrade-retire-console-v1", owner)
	if err != nil {
		t.Fatal(err)
	}
	expect(decode(applied), map[string]any{"upgrade": baseline.ConsoleRetirementUpgrade, "artifactSHA256": sha, "applied": true, "committed": true, "baseIdentity": baseline.Identity, "tradingEnabled": false})
	again, err := runFixedUpgrade(ctx, "upgrade-retire-console-v1", owner)
	if err != nil {
		t.Fatal(err)
	}
	expect(decode(again), map[string]any{"upgrade": baseline.ConsoleRetirementUpgrade, "artifactSHA256": sha, "applied": false, "committed": false, "baseIdentity": baseline.Identity, "tradingEnabled": false})
	// A retired database never regains the temporary restore group.
	if _, err = runFixedUpgrade(ctx, "provision-retired-console-group-v1", owner); err == nil || code(err) != "already-retired" {
		t.Fatal("retired database accepted the restore group", err)
	}
	if _, err = runFixedUpgrade(ctx, "unknown-v1", owner); err == nil {
		t.Fatal("unknown fixed command accepted")
	}
}

func TestUpgradeRefusalShowsOnlyStableCode(t *testing.T) {
	leaky := errors.New(`pq: relation "console_observe.secret_table" does not exist`)
	if got := sanitizeUpgradeError(leaky).Error(); got != "fixed owner upgrade refused" {
		t.Fatal(got)
	}
	if got := sanitizeUpgradeError(fmt.Errorf("wrapped: %w", &baseline.Refusal{Code: "external-dependency"})).Error(); got != "fixed owner upgrade refused: external-dependency" {
		t.Fatal(got)
	}
}

// scramSHA256Verifier returns a PostgreSQL SCRAM-SHA-256 verifier for password.
func scramSHA256Verifier(t *testing.T, password string) string {
	t.Helper()
	salt := []byte("aggro-test-salt!")
	const iterations = 32768 // the provisioning function accepts only this cost
	salted, err := pbkdf2.Key(sha256.New, password, salt, iterations, sha256.Size)
	if err != nil {
		t.Fatal(err)
	}
	mac := func(key []byte, message string) []byte {
		h := hmac.New(sha256.New, key)
		h.Write([]byte(message))
		return h.Sum(nil)
	}
	stored := sha256.Sum256(mac(salted, "Client Key"))
	b64 := base64.StdEncoding.EncodeToString
	return fmt.Sprintf("SCRAM-SHA-256$%d:%s$%s:%s", iterations, b64(salt), b64(stored[:]), b64(mac(salted, "Server Key")))
}
