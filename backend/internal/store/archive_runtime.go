package store

import (
	"context"
	"errors"

	"github.com/benelferink/nft-market/backend/internal/archive"
	"github.com/benelferink/nft-market/backend/internal/config"
	"github.com/benelferink/nft-market/backend/internal/objectstore"
)

// OpenEvidenceArchive makes no client or object request when disabled. The
// caller owns its lifecycle and injects the same reader into every cold-capable
// consumer before allowing eviction. It does not provision any cloud resource.
func OpenEvidenceArchive(ctx context.Context, db *DB, c config.Archive) (*EvidenceArchive, func() error, error) {
	if !c.Enabled {
		return nil, func() error { return nil }, nil
	}
	policy := archive.Policy{Bucket: c.Bucket, Prefix: c.Prefix, Network: c.Network}
	if err := policy.Validate(); err != nil {
		return nil, nil, err
	}
	client, close, err := objectstore.Open(ctx, c.Bucket, c.Prefix)
	if err != nil {
		return nil, nil, err
	}
	objects := archive.S3{Store: client, Policy: policy}
	return &EvidenceArchive{DB: db, Objects: objects, Policy: policy, EvictionEnabled: c.EvictionEnabled, LegacyReadsReady: false}, func() error { close(); return nil }, nil
}

// RunArchiveOnce performs bounded selection, one outbox delivery and optional
// retention. It belongs to supervised worker maintenance, never HTTP requests.
func (a *EvidenceArchive) RunArchiveOnce(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, archive.OperationTimeout)
	defer cancel()
	var after string
	name := "datum-selection:" + a.Policy.Network
	if err := a.DB.Pool.QueryRow(ctx, `INSERT INTO evidence_archive_selection(name,after_hash) VALUES($1,'') ON CONFLICT(name) DO UPDATE SET name=EXCLUDED.name RETURNING after_hash`, name).Scan(&after); err != nil {
		return err
	}
	// A busy selection only defers datum binding; delivery and retention still run.
	next, count, err := a.EnqueueHistoricalDatums(ctx, after, archive.MaxRecords)
	if errors.Is(err, ErrDatumSelectionBusy) {
		next = after
	} else if err != nil {
		return err
	} else if count == 0 {
		next = ""
	}
	if _, err = a.DB.Pool.Exec(ctx, `UPDATE evidence_archive_selection SET after_hash=$2,updated_at=clock_timestamp() WHERE name=$1 AND after_hash=$3`, name, next, after); err != nil {
		return err
	}
	if _, err = (archive.Worker{Repository: a, Objects: a.Objects, Policy: a.Policy}).RunOnce(ctx); err != nil {
		return err
	}
	if a.EvictionEnabled {
		var cursor int64
		progress := "eviction:" + a.Policy.Network
		if err = a.DB.Pool.QueryRow(ctx, `INSERT INTO evidence_archive_progress(name,cursor) VALUES($1,0) ON CONFLICT(name) DO UPDATE SET name=EXCLUDED.name RETURNING cursor`, progress).Scan(&cursor); err != nil {
			return err
		}
		plan, err := a.PlanRetention(ctx, cursor, archive.MaxRecords)
		if err != nil {
			return err
		}
		ids := []int64{}
		for _, c := range plan.Candidates {
			if c.Hold == "" {
				ids = append(ids, c.ID)
			}
		}
		if len(ids) > 0 {
			if _, err = a.Evict(ctx, ids); err != nil {
				return err
			}
		}
		if len(plan.Candidates) == 0 {
			plan.After = 0
		}
		if _, err = a.DB.Pool.Exec(ctx, `UPDATE evidence_archive_progress SET cursor=$2,updated_at=clock_timestamp() WHERE name=$1 AND cursor=$3`, progress, plan.After, cursor); err != nil {
			return err
		}
	}
	return nil
}

func (a *EvidenceArchive) ResetSelection(ctx context.Context) error {
	_, err := a.DB.Pool.Exec(ctx, `UPDATE evidence_archive_selection SET after_hash='',updated_at=clock_timestamp() WHERE name=$1`, "datum-selection:"+a.Policy.Network)
	return err
}
