package store

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/benelferink/nft-market/backend/internal/archive"
	"github.com/benelferink/nft-market/backend/internal/evidence"
	"github.com/jackc/pgx/v5"
)

func archiveGuard(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT id FROM evidence_archive_guard WHERE id=1 FOR SHARE`)
	return err
}
func pinKind(kind string) bool {
	switch kind {
	case "live-order", "configuration", "pending-quote", "pending-submission", "replay", "repair", "reader":
		return true
	}
	return false
}

// Pin and Depend share the eviction guard. A new dependency on an already cold
// record must be restored before the caller can commit new pending intent.
func (a *EvidenceArchive) Pin(ctx context.Context, tx pgx.Tx, kind, owner string, ids []int64) error {
	if !pinKind(kind) || !archiveOwnerPattern.MatchString(owner) || len(ids) == 0 || len(ids) > 8192 {
		return errors.New("invalid archive pin")
	}
	if err := archiveGuard(ctx, tx); err != nil {
		return err
	}
	for _, id := range ids {
		if err := archiveID(id); err != nil {
			return err
		}
		var cold bool
		err := tx.QueryRow(ctx, `WITH RECURSIVE dependencies(id) AS(SELECT $1::bigint UNION SELECT d.child_id FROM evidence_archive_dependencies d JOIN dependencies p ON p.id=d.parent_id) SELECT bool_or(r.hot_payload IS NULL) FROM evidence_archive_records r JOIN dependencies d ON d.id=r.id`, id).Scan(&cold)
		if err != nil {
			return err
		}
		if cold {
			return archive.ErrNeedsHydration
		}
		if _, err = tx.Exec(ctx, `INSERT INTO evidence_archive_pins(owner_kind,owner_id,record_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, kind, owner, id); err != nil {
			return err
		}
	}
	return nil
}
func (a *EvidenceArchive) Unpin(ctx context.Context, kind, owner string) error {
	if !pinKind(kind) || !archiveOwnerPattern.MatchString(owner) {
		return errors.New("invalid archive pin")
	}
	_, err := a.DB.Pool.Exec(ctx, `DELETE FROM evidence_archive_pins WHERE owner_kind=$1 AND owner_id=$2`, kind, owner)
	return err
}
func (a *EvidenceArchive) Depend(ctx context.Context, tx pgx.Tx, parent, child int64) error {
	if archiveID(parent) != nil || archiveID(child) != nil || parent == child {
		return errors.New("invalid archive dependency")
	}
	if err := archiveGuard(ctx, tx); err != nil {
		return err
	}
	var cold bool
	if err := tx.QueryRow(ctx, `WITH RECURSIVE dependencies(id) AS(SELECT $1::bigint UNION SELECT d.child_id FROM evidence_archive_dependencies d JOIN dependencies p ON p.id=d.parent_id) SELECT bool_or(r.hot_payload IS NULL) FROM evidence_archive_records r JOIN dependencies d ON d.id=r.id`, child).Scan(&cold); err != nil {
		return err
	}
	if cold {
		return archive.ErrNeedsHydration
	}
	_, err := tx.Exec(ctx, `INSERT INTO evidence_archive_dependencies(parent_id,child_id) VALUES($1,$2) ON CONFLICT DO NOTHING`, parent, child)
	return err
}

// RecordBackup records an externally verified successful backup receipt and the
// exact manifests contained in that backup. It does not trigger a cloud backup.
func (a *EvidenceArchive) RecordBackup(ctx context.Context, id, receipt string, manifests []string, succeeded, retainedUntil time.Time) error {
	if !archiveOwnerPattern.MatchString(id) || len(receipt) != 64 || len(manifests) == 0 || len(manifests) > 64 || succeeded.IsZero() || succeeded.After(time.Now()) || !retainedUntil.After(time.Now()) {
		return errors.New("invalid archive backup receipt")
	}
	if raw, err := hex.DecodeString(receipt); err != nil || len(raw) != 32 {
		return errors.New("invalid archive backup digest")
	}
	return a.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if err := archiveGuard(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO evidence_archive_backups(id,receipt_sha256,succeeded_at,retained_until) VALUES($1,$2,$3,$4)`, id, receipt, succeeded, retainedUntil); err != nil {
			return err
		}
		for _, hash := range manifests {
			var created time.Time
			if err := tx.QueryRow(ctx, `SELECT created_at FROM evidence_archive_manifests WHERE sha256=$1`, hash).Scan(&created); err != nil {
				return err
			}
			if created.After(succeeded) {
				return errors.New("backup predates archive manifest")
			}
			if _, err := tx.Exec(ctx, `INSERT INTO evidence_archive_backup_manifests(backup_id,manifest_sha256) VALUES($1,$2) ON CONFLICT DO NOTHING`, id, hash); err != nil {
				return err
			}
		}
		return nil
	})
}

// ProveRestore reads every record from each version ID covered by this backup,
// deliberately bypassing all hot SQL bytes. Only actual verified reads produce
// a proof; a caller cannot set a restore-success boolean.
func (a *EvidenceArchive) ProveRestore(ctx context.Context, backupID string) error {
	ctx, cancel := context.WithTimeout(ctx, archive.OperationTimeout)
	defer cancel()
	rows, err := a.DB.Pool.Query(ctx, `SELECT m.sha256,m.body FROM evidence_archive_backup_manifests b JOIN evidence_archive_manifests m ON m.sha256=b.manifest_sha256 JOIN evidence_archive_backups k ON k.id=b.backup_id WHERE b.backup_id=$1 AND k.retained_until>now() ORDER BY m.sha256 LIMIT 65`, backupID)
	if err != nil {
		return err
	}
	type item struct {
		hash string
		body []byte
	}
	items := []item{}
	for rows.Next() {
		var i item
		if err = rows.Scan(&i.hash, &i.body); err != nil {
			rows.Close()
			return err
		}
		items = append(items, i)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if len(items) == 0 || len(items) > 64 {
		return errors.New("restore proof needs one to 64 manifests per backup receipt")
	}
	for _, i := range items {
		m, e := archive.ParseManifest(a.Policy, i.body, i.hash)
		if e != nil {
			return e
		}
		for _, entry := range m.Entries {
			loc, e := m.Locator(entry.Key, i.hash)
			if e != nil {
				return e
			}
			s := archive.Stored{Payload: evidence.Payload{Key: entry.Key, SHA256: entry.SHA256, Provenance: entry.Provenance}, Context: entry.Context, Locator: &loc, Manifest: i.body}
			if _, e = a.reader().ReadArchived(ctx, entry.Key, s); e != nil {
				return e
			}
		}
	}
	return a.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if err := archiveGuard(ctx, tx); err != nil {
			return err
		}
		for _, i := range items {
			proof := archive.Digest(append([]byte(backupID+":"+i.hash+":"), i.body...))
			tag, e := tx.Exec(ctx, `INSERT INTO evidence_archive_restore_proofs(backup_id,manifest_sha256,proof_sha256) SELECT $1,$2,$3 WHERE EXISTS(SELECT FROM evidence_archive_backups WHERE id=$1 AND retained_until>clock_timestamp()) ON CONFLICT DO NOTHING`, backupID, i.hash, proof)
			if e != nil {
				return e
			}
			if tag.RowsAffected() != 1 {
				var exists bool
				if e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM evidence_archive_restore_proofs WHERE backup_id=$1 AND manifest_sha256=$2)`, backupID, i.hash).Scan(&exists); e != nil || !exists {
					return errors.Join(e, errors.New("restore coverage expired"))
				}
			}
		}
		return nil
	})
}

type RetentionCandidate struct {
	ID           int64
	Key          evidence.Key
	LogicalBytes int64
	Hold         string
}
type RetentionPlan struct {
	After                    int64
	Candidates               []RetentionCandidate
	EligibleBytes            int64
	ProvisionedDiskReclaimed int64
}

const archiveRecoveryCovered = `EXISTS(SELECT FROM evidence_archive_restore_proofs p JOIN evidence_archive_backups b ON b.id=p.backup_id WHERE p.manifest_sha256=r.manifest_sha256 AND b.retained_until>clock_timestamp())`

func (a *EvidenceArchive) PlanRetention(ctx context.Context, after int64, limit int) (RetentionPlan, error) {
	plan := RetentionPlan{After: after}
	if after < 0 || limit < 1 || limit > archive.MaxRecords {
		return plan, errors.New("invalid archive retention cursor")
	}
	rows, err := a.DB.Pool.Query(ctx, `SELECT r.id,r.network,r.kind,r.hash,r.payload_bytes,r.captured_at<=clock_timestamp()-interval '30 days',r.manifest_sha256 IS NOT NULL,CASE WHEN r.manifest_sha256 IS NOT NULL THEN `+archiveRecoveryCovered+` ELSE false END,evidence_archive_pinned(r.id),r.legacy_datum_hash IS NOT NULL FROM evidence_archive_records r WHERE r.id>$1 AND r.network=$2 AND r.hot_payload IS NOT NULL ORDER BY r.id LIMIT $3`, after, a.Policy.Network, limit)
	if err != nil {
		return plan, err
	}
	defer rows.Close()
	for rows.Next() {
		var c RetentionCandidate
		var old, verified, recoverable, pinned, legacy bool
		if err = rows.Scan(&c.ID, &c.Key.Network, &c.Key.Kind, &c.Key.Hash, &c.LogicalBytes, &old, &verified, &recoverable, &pinned, &legacy); err != nil {
			return plan, err
		}
		switch {
		case !old:
			c.Hold = "younger-than-30-days"
		case !verified:
			c.Hold = "unverified-archive"
		case !recoverable:
			c.Hold = "backup-or-restore-unproven"
		case pinned:
			c.Hold = "dependency-pin"
		case legacy && !a.LegacyReadsReady:
			c.Hold = "legacy-readers-not-enabled"
		}
		if c.Hold == "" {
			plan.EligibleBytes += c.LogicalBytes
		}
		plan.Candidates = append(plan.Candidates, c)
		plan.After = c.ID
	}
	return plan, rows.Err()
}

// Evict re-verifies object availability outside SQL, then under the same guard
// as dependency producers rechecks maturity, pins, backup proof and locator CAS.
// Each commit is bounded; an interrupted caller resumes from SQL progress.
func (a *EvidenceArchive) Evict(ctx context.Context, ids []int64) (int64, error) {
	if !a.EvictionEnabled {
		return 0, archive.ErrDisabled
	}
	if len(ids) == 0 || len(ids) > archive.MaxRecords {
		return 0, errors.New("invalid archive eviction batch")
	}
	ids = append([]int64(nil), ids...)
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	type candidate struct {
		id  int64
		key evidence.Key
		s   archive.Stored
	}
	items := []candidate{}
	for i, id := range ids {
		if archiveID(id) != nil || i > 0 && ids[i-1] == id {
			return 0, errors.New("invalid archive eviction identities")
		}
		var c candidate
		c.id = id
		err := a.DB.Pool.QueryRow(ctx, `SELECT network,kind,hash FROM evidence_archive_records WHERE id=$1`, id).Scan(&c.key.Network, &c.key.Kind, &c.key.Hash)
		if err != nil {
			return 0, err
		}
		c.s, err = a.Lookup(ctx, c.key)
		if err != nil {
			return 0, err
		}
		if _, err = a.reader().ReadArchived(ctx, c.key, c.s); err != nil {
			return 0, err
		}
		items = append(items, c)
	}
	var reclaimed int64
	err := a.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SET LOCAL statement_timeout='5s'`); err != nil {
			return err
		}
		if err := archiveGuard(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `SELECT id FROM evidence_archive_guard WHERE id=1 FOR UPDATE`); err != nil {
			return err
		}
		for _, c := range items {
			var hold bool
			var legacy *string
			var bytes int64
			var locator []byte
			err := tx.QueryRow(ctx, `SELECT r.hot_payload IS NOT NULL AND r.captured_at<=clock_timestamp()-interval '30 days' AND r.manifest_sha256 IS NOT NULL AND `+archiveRecoveryCovered+` AND NOT evidence_archive_pinned(r.id),r.legacy_datum_hash,r.payload_bytes,r.locator FROM evidence_archive_records r WHERE r.id=$1 FOR UPDATE`, c.id).Scan(&hold, &legacy, &bytes, &locator)
			if err != nil {
				return err
			}
			if !hold {
				continue
			}
			if legacy != nil && !a.LegacyReadsReady {
				continue
			}
			var current evidence.Locator
			if json.Unmarshal(locator, &current) != nil || c.s.Locator == nil || string(JSON(current)) != string(JSON(*c.s.Locator)) {
				return archive.ErrConflict
			}
			if legacy != nil {
				tag, err := tx.Exec(ctx, `UPDATE chain_history_datums SET cbor=NULL WHERE hash=$1 AND archive_record_id=$2 AND decode(cbor,'hex')=$3`, *legacy, c.id, c.s.Payload.CBOR)
				if err != nil {
					return err
				}
				if tag.RowsAffected() != 1 {
					return archive.ErrConflict
				}
			}
			tag, err := tx.Exec(ctx, `UPDATE evidence_archive_records SET hot_payload=NULL WHERE id=$1 AND manifest_sha256=$2 AND payload_sha256=$3 AND hot_payload IS NOT NULL`, c.id, current.ManifestSHA256, current.SHA256)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return archive.ErrConflict
			}
			reclaimed += bytes
		}
		_, err := tx.Exec(ctx, `INSERT INTO evidence_archive_progress(name,cursor) VALUES('eviction:'||$2,$1) ON CONFLICT(name) DO UPDATE SET cursor=GREATEST(evidence_archive_progress.cursor,EXCLUDED.cursor),updated_at=clock_timestamp()`, ids[len(ids)-1], a.Policy.Network)
		return err
	})
	if err != nil {
		return 0, err
	}
	return reclaimed, nil
}
