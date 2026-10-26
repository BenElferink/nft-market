// cutover-rehearsal is a separate, loopback-only local fixture command.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/benelferink/nft-market/backend/internal/rehearsal"
)

func main() {
	if e := run(); e != nil {
		fmt.Fprintln(os.Stderr, "local cutover rehearsal:", e)
		os.Exit(1)
	}
}
func run() error {
	mode := flag.String("mode", "", "prepare, guard-transfer, before-transfer, interrupted-transfer or verified-transfer")
	out := flag.String("out", "", "existing private evidence directory")
	hash := flag.String("checkpoint-sha256", "", "exact immutable checkpoint hash for subsequent phases")
	binding := flag.String("diagnostic-binding", "deploy/gke/console-diagnostics.sql", "reviewed local diagnostic ownership binding")
	flag.Parse()
	if flag.NArg() != 0 {
		return errors.New("unexpected arguments")
	}
	if *mode != "prepare" && *mode != "guard-transfer" && *mode != "before-transfer" && *mode != "interrupted-transfer" && *mode != "verified-transfer" {
		return errors.New("explicit local scenario required")
	}
	source, target := os.Getenv("REHEARSAL_SOURCE_URL"), os.Getenv("REHEARSAL_TARGET_URL")
	if e := rehearsal.Pair(source, target); e != nil {
		return e
	}
	cp, e := rehearsal.ArtifactPath(*out, "cutover-checkpoint.json")
	if e != nil {
		return e
	}
	body, e := os.ReadFile(*binding)
	if e != nil {
		return e
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if *mode == "guard-transfer" {
		c, e := rehearsal.ReadCutoverCheckpoint(cp, *hash)
		if e != nil {
			return e
		}
		r, e := rehearsal.CheckCutover(ctx, source, target, c, *hash, "before-transfer", body, filepath.Join(*out, "objects"))
		if e != nil {
			return e
		}
		return json.NewEncoder(os.Stdout).Encode(r)
	}
	output := cp
	if *mode != "prepare" {
		output, e = rehearsal.ArtifactPath(*out, *mode+".json")
		if e != nil {
			return e
		}
	}
	if _, e = os.Lstat(output); !os.IsNotExist(e) {
		return errors.New("existing or ambiguous phase output refused before SQL mutation")
	}
	var artifact string
	if *mode == "prepare" {
		if *hash != "" {
			return errors.New("prepare does not accept a prior checkpoint")
		}
		c, e := rehearsal.PrepareCutover(ctx, source, target, filepath.Join(*out, "objects"), body)
		if e != nil {
			return e
		}
		e = rehearsal.WriteCutoverJSON(cp, c)
		if e != nil {
			return e
		}
		artifact = cp
	} else {
		c, e := rehearsal.ReadCutoverCheckpoint(cp, *hash)
		if e != nil {
			return e
		}
		r, e := rehearsal.CheckCutover(ctx, source, target, c, *hash, *mode, body, filepath.Join(*out, "objects"))
		if e != nil {
			return e
		}
		artifact, e = rehearsal.ArtifactPath(*out, *mode+".json")
		if e != nil {
			return e
		}
		if e = rehearsal.WriteCutoverJSON(artifact, r); e != nil {
			return e
		}
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]any{"artifact": artifact, "productionCutoverQualified": false})
}
