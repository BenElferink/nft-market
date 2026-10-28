package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/benelferink/nft-market/backend/internal/loadqualification"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	os.Exit(run(ctx, os.Args[1:], os.Getenv("LOAD_SMOKE_DATABASE_URL"), os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, database string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("load-smoke", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	mode := flags.String("mode", "plan", "plan (offline) or bounded local execution")
	out := flags.String("out", "", "existing private output directory")
	fixtureName := flags.String("fixture", "smoke", "fixed fixture: smoke, volume, skewed or mixed")
	invalid := func() int {
		fmt.Fprintln(stderr, "load-smoke requires -mode plan|smoke -fixture smoke|volume|skewed|mixed -out PRIVATE_DIR")
		return 2
	}
	if flags.Parse(args) != nil || flags.NArg() != 0 || *out == "" || (*mode != "plan" && *mode != "smoke") {
		return invalid()
	}
	fixture, err := loadqualification.ParseFixture(*fixtureName)
	if err != nil {
		return invalid()
	}
	if *mode == "plan" {
		var evidence loadqualification.EvidenceMap
		evidence, err = loadqualification.ProfileMapForFixture(nil, false, fixture)
		if err == nil {
			_, err = loadqualification.WriteJSON(*out, "profile-evidence.json", evidence)
		}
	} else {
		report := loadqualification.RunFixture(ctx, database, fixture)
		var b []byte
		b, err = loadqualification.WriteJSON(*out, "smoke.json", report)
		if err == nil {
			sum := sha256.Sum256(b)
			digest := hex.EncodeToString(sum[:])
			var evidence loadqualification.EvidenceMap
			evidence, err = loadqualification.ProfileMapForFixture(&digest, len(report.Phases) > 0, fixture)
			if err == nil {
				_, err = loadqualification.WriteJSON(*out, "profile-evidence.json", evidence)
			}
		}
		if err == nil && !report.LocalExecutionPassed {
			err = fmt.Errorf("local smoke failed")
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, "load qualification failed; inspect private bounded receipts")
		return 1
	}
	if json.NewEncoder(stdout).Encode(map[string]any{"kind": "local-load-qualification", "mode": *mode, "fixtureName": fixture, "targetProfilesQualified": false}) != nil {
		return 1
	}
	return 0
}
