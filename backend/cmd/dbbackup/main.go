// dbbackup is the independent daily Render cron entrypoint. It never signs or
// restores a database. Secrets are loaded through the ordinary workload boundary.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/benelferink/nft-market/backend/internal/backup"
	"github.com/benelferink/nft-market/backend/internal/catalogueguard"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/objectstore"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	if err := run(); err != nil {
		var alert *catalogueAlert
		if errors.As(err, &alert) {
			fmt.Fprintln(os.Stderr, "backup complete; catalogue alert:", err)
			os.Exit(catalogueguard.ExitCode)
		}
		fmt.Fprintln(os.Stderr, "backup command failed:", err)
		os.Exit(1)
	}
}
func run() error {
	qualificationID, err := qualificationArgument(os.Args[1:])
	if err != nil {
		return err
	}
	if os.Getenv("BACKUP_RESTORE_LOCATOR_FILE") != "" {
		if qualificationID != "" {
			return errors.New("qualification cannot reconstruct a backup")
		}
		return reconstruct()
	}
	cfg, err := config.LoadForWorkload("backup")
	if err != nil {
		return errors.New("backup workload configuration invalid")
	}
	if cfg.Runtime.Platform != config.RuntimeRender {
		return errors.New("dbbackup requires Render workload isolation")
	}
	maxBytes := int64(5 << 30)
	if value := os.Getenv("BACKUP_MAX_BYTES"); value != "" {
		maxBytes, err = strconv.ParseInt(value, 10, 64)
		if err != nil || maxBytes < 1 || maxBytes > backup.MaxDumpBytes {
			return errors.New("BACKUP_MAX_BYTES must be between 1 and 21474836480")
		}
	}
	bucket, prefix := os.Getenv("BACKUP_BUCKET"), os.Getenv("BACKUP_PREFIX")
	if prefix == "" {
		prefix = "database/"
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 45*time.Minute)
	defer cancel()
	db, err := store.Open(ctx, cfg)
	if err != nil {
		return admissionFailure(err)
	}
	defer db.Close()
	objects, closeObjects, err := objectstore.Open(ctx, bucket, prefix)
	if err != nil {
		return errors.New("backup object identity unavailable")
	}
	defer closeObjects()
	sourceClosers := []func(){}
	sources := map[string]*objectstore.Store{}
	var sourcesMu sync.Mutex // reference verification runs concurrently
	defer func() {
		for _, close := range sourceClosers {
			close()
		}
	}()
	verify := func(ctx context.Context, l objectstore.Locator) error {
		scope := ""
		for _, candidate := range []struct{ bucket, prefix string }{{cfg.MediaBucket, "cardano/"}, {os.Getenv("EVIDENCE_ARCHIVE_BUCKET"), os.Getenv("EVIDENCE_ARCHIVE_PREFIX")}} {
			if candidate.bucket == l.Bucket && candidate.prefix != "" && strings.HasPrefix(l.Key, candidate.prefix) {
				scope = candidate.prefix
				break
			}
		}
		if scope == "" {
			return errors.New("unconfigured backup source bucket or prefix")
		}
		scopeID := l.Bucket + "/" + scope
		sourcesMu.Lock()
		source := sources[scopeID]
		if source == nil {
			var close func()
			var err error
			// One connection per concurrent HEAD (#306); the backup's own
			// store keeps the default 4.
			source, close, err = objectstore.OpenConns(ctx, l.Bucket, scope, backup.ReferenceConcurrency)
			if err != nil {
				sourcesMu.Unlock()
				return err
			}
			sources[scopeID] = source
			sourceClosers = append(sourceClosers, close)
		}
		sourcesMu.Unlock()
		return source.VerifyMetadata(ctx, l)
	}

	result, err := backup.Run(ctx, db.Pool, objects, backup.Options{QualificationID: qualificationID, Bucket: bucket, Prefix: prefix, MaxBytes: maxBytes, Dump: backup.PGDump("/usr/lib/postgresql/18/bin/pg_dump"), VerifyReference: verify,
		Warn: func(warning string) { fmt.Fprintln(os.Stderr, "backup warning:", warning) }})
	if err != nil {
		return err
	}
	if err = json.NewEncoder(os.Stdout).Encode(result); err != nil {
		return err
	}
	if qualificationID != "" {
		return nil
	}
	return checkCatalogue(db.Pool, objects, bucket, prefix, result)
}

// catalogueAlert is a catalogue shrink found after the backup was written.
type catalogueAlert struct{ reasons []string }

func (a *catalogueAlert) Error() string { return strings.Join(a.reasons, "; ") }

// checkCatalogue runs after the backup receipt is committed and the result is
// printed, with its own bounded context, so it can never stop a backup.
func checkCatalogue(pool *pgxpool.Pool, objects catalogueguard.Objects, bucket, prefix string, result backup.Result) error {
	ctx, cancel := context.WithTimeout(context.Background(), catalogueguard.GuardTimeout)
	defer cancel()
	key := result.Manifest.Key
	in := catalogueguard.Input{RunID: result.ID, Day: path.Base(path.Dir(path.Dir(key))), Bucket: bucket, Prefix: prefix, ManifestKey: key, Now: time.Now()}
	counts := catalogueguard.Run(ctx, objects, in, catalogueguard.Recent(pool, in),
		func(ctx context.Context) (catalogueguard.Counts, error) { return catalogueguard.Measure(ctx, pool) })
	line, _ := json.Marshal(counts)
	fmt.Fprintln(os.Stderr, "catalogue counts:", string(line))
	if len(counts.Alerts) > 0 {
		return &catalogueAlert{reasons: counts.Alerts}
	}
	return nil
}

// admissionFailure names the failed admission step and nothing else: the driver
// error can carry the database host or login, so it is never printed.
func admissionFailure(err error) error {
	var admission *store.AdmissionError
	if errors.As(err, &admission) {
		return fmt.Errorf("backup database admission failed: step=%s", admission.Step)
	}
	return errors.New("backup database admission failed")
}

// Reconstruction authenticates immutable bytes only. Applying them to any SQL
// target is a distinct operator action; no database credential is needed here.
func reconstruct() error {
	locatorFile := os.Getenv("BACKUP_RESTORE_LOCATOR_FILE")
	output := os.Getenv("BACKUP_RESTORE_OUTPUT_FILE")
	if !filepath.IsAbs(locatorFile) || !filepath.IsAbs(output) {
		return errors.New("restore locator/output paths must be absolute")
	}
	f, err := os.Open(locatorFile)
	if err != nil {
		return errors.New("restore locator unavailable")
	}
	defer f.Close()
	var l objectstore.Locator
	d := json.NewDecoder(io.LimitReader(f, 4097))
	d.DisallowUnknownFields()
	if d.Decode(&l) != nil || d.Decode(new(any)) != io.EOF || l.Validate() != nil {
		return errors.New("invalid restore locator")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Minute)
	defer cancel()
	prefix := os.Getenv("BACKUP_PREFIX")
	if prefix == "" {
		prefix = "database/"
	}
	objects, close, err := objectstore.Open(ctx, os.Getenv("BACKUP_BUCKET"), prefix)
	if err != nil {
		return errors.New("restore object identity unavailable")
	}
	defer close()
	reconstructed, err := backup.Reconstruct(ctx, objects, l)
	if err != nil {
		return err
	}
	defer reconstructed.Close()
	defer os.Remove(reconstructed.Name())
	out, err := os.OpenFile(output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return errors.New("restore output must be a new file")
	}
	_, copyErr := io.Copy(out, reconstructed)
	syncErr := out.Sync()
	closeErr := out.Close()
	if copyErr != nil || syncErr != nil || closeErr != nil {
		os.Remove(output)
		return errors.New("restore output write failed")
	}
	fmt.Fprintln(os.Stdout, "verified SQL archive reconstructed; no database was modified")
	return nil
}

// The default daily invocation remains argument-free. No arbitrary flags, UUID
// aliases, positional IDs, or generic force mode are accepted.
func qualificationArgument(args []string) (string, error) {
	if len(args) == 0 {
		return "", nil
	}
	if len(args) != 2 || args[0] != "--qualification" {
		return "", errors.New("expected --qualification UUID or no arguments")
	}
	if err := backup.ValidateQualificationID(args[1]); err != nil {
		return "", err
	}
	return args[1], nil
}
