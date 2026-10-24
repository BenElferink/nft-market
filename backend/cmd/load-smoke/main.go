package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/benelferink/nft-market/backend/internal/loadqualification"
)

func main() {
	mode := flag.String("mode", "plan", "plan (offline) or bounded local smoke")
	out := flag.String("out", "", "existing private output directory")
	flag.Parse()
	if flag.NArg() != 0 || *out == "" || (*mode != "plan" && *mode != "smoke") {
		fmt.Fprintln(os.Stderr, "load-smoke requires -mode plan|smoke -out PRIVATE_DIR")
		os.Exit(2)
	}
	var err error
	if *mode == "plan" {
		_, err = loadqualification.WriteJSON(*out, "profile-evidence.json", loadqualification.ProfileMap(nil, false))
	} else {
		ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
		defer cancel()
		report := loadqualification.Run(ctx, os.Getenv("LOAD_SMOKE_DATABASE_URL"))
		var b []byte
		b, err = loadqualification.WriteJSON(*out, "smoke.json", report)
		if err == nil {
			sum := sha256.Sum256(b)
			digest := hex.EncodeToString(sum[:])
			_, err = loadqualification.WriteJSON(*out, "profile-evidence.json", loadqualification.ProfileMap(&digest, len(report.Phases) > 0))
		}
		if err == nil && !report.LocalExecutionPassed {
			err = fmt.Errorf("local smoke failed")
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "load qualification failed; inspect private bounded receipts")
		os.Exit(1)
	}
	json.NewEncoder(os.Stdout).Encode(map[string]any{"kind": "local-load-qualification", "mode": *mode, "targetProfilesQualified": false})
}
