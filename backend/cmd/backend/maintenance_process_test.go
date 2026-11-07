package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/maintenance"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/benelferink/nft-market/backend/internal/testdb"
	"github.com/jackc/pgx/v5/pgxpool"
)

// This explicit test composition exercises durable SQL maintenance across process
// boundaries. Production owner admission and private TLS are tested separately.
func TestMaintenanceCommandProcessHelper(t *testing.T) {
	if os.Getenv("AGGRO_MAINTENANCE_TEST_CHILD") != "1" {
		t.Skip("subprocess fixture only")
	}
	var args []string
	if err := json.Unmarshal([]byte(os.Getenv("AGGRO_MAINTENANCE_TEST_ARGS")), &args); err != nil {
		t.Fatal(err)
	}
	err := func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if len(args) == 0 {
			return errors.New("missing fixture operation")
		}
		if args[0] == "migrate" || args[0] == "console-grants" {
			return runOperator(ctx, config.Config{}, args)
		}
		existing := testdb.OpenExisting(t)
		pc := existing.Config()
		pc.MaxConns = 1
		existing.Close()
		pool, err := pgxpool.NewWithConfig(ctx, pc)
		if err != nil {
			return err
		}
		defer pool.Close()
		switch args[0] {
		case "maintenance-status":
			fence, err := maintenance.ReadFence(ctx, pool)
			if err != nil {
				return err
			}
			return json.NewEncoder(os.Stdout).Encode(fence)
		case "maintenance-recover":
			if len(args) != 5 {
				return errors.New("invalid recovery arguments")
			}
			token, err := strconv.ParseInt(args[3], 10, 64)
			if err != nil {
				return err
			}
			guard, err := maintenance.Lock(ctx, pool)
			if err != nil {
				return err
			}
			defer guard.Close()
			return guard.Recover(ctx, maintenance.Fence{Kind: args[1], Owner: args[2], Token: token}, args[4])
		case "failed-repair":
			return maintenance.Run(ctx, pool, "repair", "fixture-repair", func(context.Context) error { return errors.New("synthetic repair failure") })
		default:
			return errors.New("unsupported fixture operation")
		}
	}()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}
func maintenanceCommand(t *testing.T, wantError bool, args ...string) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMaintenanceCommandProcessHelper$")
	command.Env = append(os.Environ(), "AGGRO_MAINTENANCE_TEST_CHILD=1", "AGGRO_MAINTENANCE_TEST_ARGS="+string(store.JSON(args)))
	output, err := command.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("fixture pool1 command blocked: %v: %s", args, output)
	}
	if (err != nil) != wantError {
		t.Fatalf("fixture command %v error=%v: %s", args, err, output)
	}
	return output
}
func TestMaintenanceFixtureProcessesPoolOneInspectAndExactRecovery(t *testing.T) {
	db := &store.DB{Pool: testdb.Open(t)}
	ctx := context.Background()
	for _, retired := range []string{"migrate", "console-grants"} {
		if output := maintenanceCommand(t, true, retired); !bytes.Contains(output, []byte("unsupported operator operation")) {
			t.Fatalf("retired command admitted: %s", output)
		}
	}
	operation, err := maintenance.BeginOperation(ctx, db.Pool, "repair", "fixture-parent")
	if err != nil {
		t.Fatal(err)
	}
	read := func() maintenance.Fence {
		t.Helper()
		var f maintenance.Fence
		output := maintenanceCommand(t, false, "maintenance-status")
		if err := json.Unmarshal(output, &f); err != nil {
			t.Fatalf("status %s: %v", output, err)
		}
		return f
	}
	status := read()
	if status.Kind != operation.Fence.Kind || status.Owner != operation.Fence.Owner || status.Token != operation.Fence.Token || status.StartedAt == nil || operation.Fence.StartedAt == nil || !status.StartedAt.Equal(*operation.Fence.StartedAt) {
		t.Fatalf("process lost exact owner: %+v %+v", status, operation.Fence)
	}
	maintenanceCommand(t, true, "maintenance-recover", "repair", status.Owner, strconv.FormatInt(status.Token+1, 10), strings.Repeat("a", 64))
	if after := read(); after.Kind != status.Kind || after.Owner != status.Owner || after.Token != status.Token {
		t.Fatal("stale recovery changed owner", after, status)
	}
	maintenanceCommand(t, false, "maintenance-recover", "repair", status.Owner, strconv.FormatInt(status.Token, 10), strings.Repeat("a", 64))
	if status = read(); status.Kind != "" {
		t.Fatal("recovery retained owner", status)
	}
	output := maintenanceCommand(t, true, "failed-repair")
	if !bytes.Contains(output, []byte("retains maintenance owner")) {
		t.Fatalf("failed repair concealed owner: %s", output)
	}
	status = read()
	if status.Kind != "repair" || !strings.HasPrefix(status.Owner, "fixture-repair:") {
		t.Fatal("failure lost exact owner", status)
	}
	maintenanceCommand(t, false, "maintenance-recover", status.Kind, status.Owner, strconv.FormatInt(status.Token, 10), strings.Repeat("b", 64))
	var receipts int
	if err := db.Pool.QueryRow(ctx, "SELECT count(*) FROM operations.platform_change_recoveries").Scan(&receipts); err != nil || receipts != 2 {
		t.Fatal("recovery receipts", receipts, err)
	}
}
