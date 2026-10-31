package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/benelferink/nft-market/backend/internal/archive"
	"github.com/benelferink/nft-market/backend/internal/evidence"
	"github.com/benelferink/nft-market/backend/internal/objectstore"
	"github.com/jackc/pgx/v5"
)

// Recovery pages are private bounded backup artifacts, containing locators and
// original provenance rather than hot payload copies or credential-bearing URLs.
type ArchiveRecoveryRecord struct {
	ID              int64            `json:"id"`
	Metadata        evidence.Payload `json:"metadata"`
	Context         archive.Context  `json:"context"`
	Locator         evidence.Locator `json:"locator"`
	LegacyDatumHash *string          `json:"legacyDatumHash"`
	CapturedAt      time.Time        `json:"capturedAt"`
}
type ArchiveRecoveryManifest struct {
	Body      []byte    `json:"body"`
	Object    string    `json:"object"`
	VersionID string    `json:"versionId"`
	CreatedAt time.Time `json:"createdAt"`
}
type ArchiveRecoveryPage struct {
	SchemaVersion uint32                             `json:"schemaVersion"`
	After         int64                              `json:"after"`
	Records       []ArchiveRecoveryRecord            `json:"records"`
	Manifests     map[string]ArchiveRecoveryManifest `json:"manifests"`
}

const maxRecoveryPageBytes = 20 * 1024 * 1024

func (a *EvidenceArchive) ExportRecoveryPage(ctx context.Context, after int64, limit int) ([]byte, string, error) {
	if after < 0 || limit < 1 || limit > archive.MaxRecords {
		return nil, "", errors.New("invalid archive recovery cursor")
	}
	p := ArchiveRecoveryPage{SchemaVersion: evidence.SchemaVersion, After: after, Manifests: map[string]ArchiveRecoveryManifest{}}
	rows, err := a.DB.Pool.Query(ctx, `SELECT r.id,r.metadata,r.context,r.locator,r.legacy_datum_hash,r.captured_at,m.sha256,m.body,m.manifest_object,m.manifest_version_id,m.created_at FROM evidence_archive_records r JOIN evidence_archive_manifests m ON m.sha256=r.manifest_sha256 WHERE r.id>$1 AND r.network=$2 ORDER BY r.id LIMIT $3`, after, a.Policy.Network, limit)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	for rows.Next() {
		var r ArchiveRecoveryRecord
		var m ArchiveRecoveryManifest
		var metadata, origin, loc []byte
		var hash string
		if err = rows.Scan(&r.ID, &metadata, &origin, &loc, &r.LegacyDatumHash, &r.CapturedAt, &hash, &m.Body, &m.Object, &m.VersionID, &m.CreatedAt); err != nil {
			return nil, "", err
		}
		if json.Unmarshal(metadata, &r.Metadata) != nil || json.Unmarshal(origin, &r.Context) != nil || json.Unmarshal(loc, &r.Locator) != nil {
			return nil, "", errors.New("invalid recovery metadata")
		}
		if _, err = archive.ParseManifest(a.Policy, m.Body, hash); err != nil {
			return nil, "", err
		}
		p.Records = append(p.Records, r)
		p.Manifests[hash] = m
		p.After = r.ID
	}
	if err = rows.Err(); err != nil {
		return nil, "", err
	}
	body, err := json.Marshal(p)
	if err != nil {
		return nil, "", err
	}
	if len(body) > maxRecoveryPageBytes {
		return nil, "", errors.New("archive recovery page exceeds bound")
	}
	return body, archive.Digest(body), nil
}

// RestoreRecoveryPage reconstructs archive references into an isolated/restored
// database, after proving each object range. It never changes normalized history
// or claims that an application/database restore has completed.
func (a *EvidenceArchive) RestoreRecoveryPage(ctx context.Context, body []byte, digest string) error {
	if len(body) == 0 || len(body) > maxRecoveryPageBytes || archive.Digest(body) != digest {
		return errors.New("archive recovery checksum or bounds")
	}
	ctx, cancel := context.WithTimeout(ctx, archive.OperationTimeout)
	defer cancel()
	var page ArchiveRecoveryPage
	if json.Unmarshal(body, &page) != nil || page.SchemaVersion != evidence.SchemaVersion || len(page.Records) == 0 || len(page.Records) > archive.MaxRecords || len(page.Manifests) > archive.MaxRecords {
		return errors.New("invalid archive recovery page")
	}
	manifests := map[string]archive.Manifest{}
	for hash, m := range page.Manifests {
		parsed, err := archive.ParseManifest(a.Policy, m.Body, hash)
		if err != nil {
			return err
		}
		if a.Policy.Object(parsed.Bucket, m.Object) != nil || !objectstore.ValidVersionID(m.VersionID) || m.CreatedAt.IsZero() {
			return errors.New("invalid recovery object provenance")
		}
		if a.Objects == nil {
			return errors.New("archive storage unavailable")
		}
		obj, original, err := a.Objects.Range(ctx, parsed.Bucket, m.Object, m.VersionID, 0, uint64(len(m.Body)))
		if err != nil || obj.VersionID != m.VersionID || obj.Size != int64(len(m.Body)) || !bytes.Equal(original, m.Body) {
			return errors.New("recovery manifest version unavailable or conflicting")
		}
		manifests[hash] = parsed
	}
	last := int64(0)
	for _, r := range page.Records {
		if r.ID <= last || r.Metadata.Key != r.Locator.Key || len(r.Metadata.CBOR) != 0 || r.Metadata.SchemaVersion != evidence.SchemaVersion || r.CapturedAt.IsZero() {
			return errors.New("invalid recovery record identity")
		}
		last = r.ID
		m, ok := page.Manifests[r.Locator.ManifestSHA256]
		if !ok {
			return errors.New("recovery manifest missing")
		}
		if _, err := a.reader().ReadArchived(ctx, r.Metadata.Key, archive.Stored{Payload: r.Metadata, Context: r.Context, Locator: &r.Locator, Manifest: m.Body}); err != nil {
			return err
		}
	}
	return a.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if err := archiveGuard(ctx, tx); err != nil {
			return err
		}
		for hash, m := range page.Manifests {
			parsed := manifests[hash]
			if _, err := tx.Exec(ctx, `INSERT INTO evidence_archive_manifests(sha256,body,bucket,pack_object,pack_version_id,manifest_object,manifest_version_id,compressed_bytes,raw_bytes,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT DO NOTHING`, hash, m.Body, parsed.Bucket, parsed.Object, parsed.VersionID, m.Object, m.VersionID, int64(parsed.CompressedLength), int64(parsed.UncompressedLength), m.CreatedAt); err != nil {
				return err
			}
		}
		for _, r := range page.Records {
			if r.LegacyDatumHash != nil && (*r.LegacyDatumHash != r.Metadata.Key.Hash || r.Metadata.Key.Kind != evidence.Datum) {
				return errors.New("invalid restored datum binding")
			}
			var id int64
			err := tx.QueryRow(ctx, `INSERT INTO evidence_archive_records(id,network,kind,hash,metadata,context,payload_sha256,payload_bytes,hot_payload,manifest_sha256,locator,legacy_datum_hash,captured_at) OVERRIDING SYSTEM VALUE VALUES($1,$2,$3,$4,$5,$6,$7,$8,NULL,$9,$10,$11,$12) ON CONFLICT(network,kind,hash) DO UPDATE SET hash=EXCLUDED.hash RETURNING id`, r.ID, r.Metadata.Key.Network, r.Metadata.Key.Kind, r.Metadata.Key.Hash, JSON(r.Metadata), JSON(r.Context), r.Metadata.SHA256, int(r.Locator.UncompressedLength), r.Locator.ManifestSHA256, JSON(r.Locator), r.LegacyDatumHash, r.CapturedAt).Scan(&id)
			if err != nil {
				return err
			}
			if id != r.ID {
				return archive.ErrConflict
			}
			if _, err = tx.Exec(ctx, `INSERT INTO evidence_archive_outbox(record_id,state) VALUES($1,'verified') ON CONFLICT DO NOTHING`, id); err != nil {
				return err
			}
			if r.LegacyDatumHash != nil {
				if _, err = tx.Exec(ctx, `INSERT INTO chain_history_datums(hash,cbor,archive_record_id) VALUES($1,NULL,$2) ON CONFLICT DO NOTHING`, *r.LegacyDatumHash, id); err != nil {
					return err
				}
			}
		}
		_, err := tx.Exec(ctx, `SELECT setval('evidence_archive_records_id_seq',GREATEST((SELECT COALESCE(max(id),1) FROM evidence_archive_records),(SELECT last_value FROM evidence_archive_records_id_seq)))`)
		return err
	})
}
