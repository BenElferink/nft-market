// migration-rehearsal operates only on separate fresh loopback PG16 fixtures.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/benelferink/nft-market/backend/internal/rehearsal"
	"os"
	"path/filepath"
	"time"
)

func main() {
	if e := run(); e != nil {
		fmt.Fprintln(os.Stderr, "local migration rehearsal:", e)
		os.Exit(1)
	}
}
func run() error {
	mode := flag.String("mode", "inventory", "inventory, prepare, record-backup or verify (local only)")
	out := flag.String("out", "", "existing private output directory")
	binding := flag.String("diagnostic-binding", "deploy/gke/console-diagnostics.sql", "reviewed operator binding SQL")
	flag.Parse()
	if flag.NArg() != 0 {
		return errors.New("unexpected arguments")
	}
	if *mode == "inventory" {
		inv, e := rehearsal.Inventory()
		if e != nil {
			return e
		}
		return json.NewEncoder(os.Stdout).Encode(inv)
	}
	if *mode != "prepare" && *mode != "verify" && *mode != "record-backup" {
		return errors.New("unsupported mode")
	}
	source, target := os.Getenv("REHEARSAL_SOURCE_URL"), os.Getenv("REHEARSAL_TARGET_URL")
	if e := rehearsal.Pair(source, target); e != nil {
		return e
	}
	path, e := rehearsal.ArtifactPath(*out, "prepare.json")
	if e != nil {
		return e
	}
	body, e := os.ReadFile(*binding)
	if e != nil {
		return errors.New("reviewed diagnostic binding file unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	var r rehearsal.Report
	if *mode == "prepare" {
		r, e = rehearsal.Prepare(ctx, source, target, filepath.Join(*out, "objects"), body)
	} else {
		var expected rehearsal.Report
		if *mode == "verify" {
			path, _ = rehearsal.ArtifactPath(*out, "prepare-with-backup.json")
		}
		expected, e = rehearsal.ReadReport(path)
		if e == nil {
			if *mode == "record-backup" {
				r, e = rehearsal.RecordLocalBackup(ctx, source, filepath.Join(*out, "objects"), filepath.Join(*out, "baseline.dump"), expected)
			} else {
				r, e = rehearsal.Verify(ctx, source, target, filepath.Join(*out, "objects"), body, expected)
			}
		}
		name := "verify.json"
		if *mode == "record-backup" {
			name = "prepare-with-backup.json"
		}
		path, _ = rehearsal.ArtifactPath(*out, name)
	}
	if e != nil {
		return e
	}
	if e = rehearsal.WriteReport(path, r); e != nil {
		return e
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"kind": r.Kind, "artifact": path, "coldArchiveRecords": r.ColdRecords, "targetPITRQualified": false})
}
