package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/maintenance"
	"github.com/benelferink/nft-market/backend/internal/store"
)

func TestMaintenanceCommandProcessHelper(t *testing.T) {
	if os.Getenv("NFT217_MAINTENANCE_HELPER") != "1" {
		t.Skip("subprocess fixture only")
	}
	var args []string
	if err := json.Unmarshal([]byte(os.Getenv("NFT217_COMMAND_JSON")), &args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Args = append([]string{"backend"}, args...)
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}
func maintenanceCommand(t *testing.T, raw string, wantError bool, args ...string) []byte {
	t.Helper()
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, binary, "-test.run=^TestMaintenanceCommandProcessHelper$")
	command.Env = []string{"NFT217_MAINTENANCE_HELPER=1", "NFT217_COMMAND_JSON=" + string(store.JSON(args)), "DATABASE_URL=" + raw, "DATABASE_MAX_CONNECTIONS=1", "NETWORK=mainnet", "RUNTIME_PLATFORM=legacy", "RUNTIME_STARTUP_TIMEOUT_SECONDS=2"}
	for _, name := range []string{"PATH", "TMPDIR", "HOME"} {
		if value := os.Getenv(name); value != "" {
			command.Env = append(command.Env, name+"="+value)
		}
	}
	output, err := command.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("operator pool1 command blocked: %v: %s", args, output)
	}
	if (err != nil) != wantError {
		t.Fatalf("command %v error=%v: %s", args, err, output)
	}
	return output
}
func TestActualMaintenanceCommandsPoolOneMigrateInspectAndRecover(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL absent")
	}
	u, err := url.Parse(raw)
	if err != nil || !config.Loopback(u.Hostname()) || u.Path != "/aggro_go_ci" || u.RawQuery != "" {
		t.Fatal("requires unmodified disposable loopback aggro_go_ci URL")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	db, err := store.Open(ctx, config.Config{DatabaseURL: raw})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	serial, err := db.Pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer serial.Release()
	for {
		var locked bool
		if err = serial.QueryRow(ctx, `SELECT pg_try_advisory_lock(714903518)`).Scan(&locked); err != nil {
			t.Fatal(err)
		}
		if locked {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(25 * time.Millisecond):
		}
	}
	defer serial.Exec(context.Background(), `SELECT pg_advisory_unlock(714903518)`)
	// Reuse the serialized disposable fixture without erasing its schema or data.
	// The actual migrate command must also work as an idempotent pool1 replay.
	result := maintenanceCommand(t, raw, false, "migrate")
	var applied struct {
		Applied []string `json:"applied"`
	}
	if err = json.Unmarshal(result, &applied); err != nil || applied.Applied == nil {
		t.Fatalf("actual migration command: %s %v", result, err)
	}
	if result = maintenanceCommand(t, raw, false, "console-grants"); len(bytes.TrimSpace(result)) != 0 {
		t.Fatalf("console grants output: %s", result)
	}
	owner, err := maintenance.NewOwner("qa-main")
	if err != nil {
		t.Fatal(err)
	}
	operation, err := maintenance.BeginOperation(ctx, db.Pool, "repair", owner)
	if err != nil {
		t.Fatal(err)
	}
	result = maintenanceCommand(t, raw, false, "maintenance-status")
	var status maintenance.Fence
	if err = json.Unmarshal(result, &status); err != nil || status.Owner != operation.Fence.Owner || status.Token != operation.Fence.Token {
		t.Fatal("actual status omitted exact owner", string(result), err)
	}
	result = maintenanceCommand(t, raw, true, "migrate")
	if !bytes.Contains(result, []byte("maintenance or capacity change is active")) {
		t.Fatalf("migrate bypassed abandoned operation: %s", result)
	}
	maintenanceCommand(t, raw, true, "maintenance-recover", "repair", status.Owner, strconv.FormatInt(status.Token+1, 10), strings.Repeat("a", 64))
	maintenanceCommand(t, raw, false, "maintenance-recover", "repair", status.Owner, strconv.FormatInt(status.Token, 10), strings.Repeat("a", 64))
	result = maintenanceCommand(t, raw, false, "maintenance-status")
	if err = json.Unmarshal(result, &status); err != nil || status.Kind != "" {
		t.Fatal("actual recovery left owner", string(result), err)
	}
	// Argument mistakes are rejected before owning a durable repair operation.
	maintenanceCommand(t, raw, true, "loyalty-activate", "invalid")
	manifest := t.TempDir() + "/invalid.json"
	if err = os.WriteFile(manifest, []byte(`{"invalid":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	maintenanceCommand(t, raw, true, "datum-accept-unavailable", manifest, "--apply")
	result = maintenanceCommand(t, raw, false, "maintenance-status")
	if err = json.Unmarshal(result, &status); err != nil || status.Kind != "" {
		t.Fatal("argument typo acquired durable owner", string(result), err)
	}
	// A valid --apply request reaches the actual repair boundary even if its
	// retained evidence is missing. Failure keeps its exact owner for review.
	valid := store.Document{"network": "mainnet", "cohort": "qa-missing-evidence", "evidence": "https://linear.app/yulegent/issue/NFT-217", "evidenceSha256": strings.Repeat("c", 64), "entries": []any{store.Document{"outref": strings.Repeat("a", 64) + "#0", "hash": strings.Repeat("b", 64), "address": "addr1fixture"}}}
	if err = os.WriteFile(manifest, store.JSON(valid), 0600); err != nil {
		t.Fatal(err)
	}
	result = maintenanceCommand(t, raw, true, "datum-accept-unavailable", manifest, "--apply")
	if !bytes.Contains(result, []byte("retains maintenance owner")) {
		t.Fatalf("actual repair failure concealed ownership: %s", result)
	}
	result = maintenanceCommand(t, raw, false, "maintenance-status")
	if err = json.Unmarshal(result, &status); err != nil || status.Kind != "repair" || !strings.HasPrefix(status.Owner, "datum-accept-unavailable:") {
		t.Fatal("actual --apply did not retain repair owner", string(result), err)
	}
	maintenanceCommand(t, raw, false, "maintenance-recover", status.Kind, status.Owner, strconv.FormatInt(status.Token, 10), strings.Repeat("b", 64))
}
