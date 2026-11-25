package store

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"time"

	"github.com/benelferink/nft-market/backend/internal/archive"
	"github.com/benelferink/nft-market/backend/internal/evidence"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/blake2b"
)

// EvidenceArchive joins the transactional SQL outbox to private immutable objects.
// Construct only after configuration validation; zero-value eviction stays off.
type EvidenceArchive struct {
	DB               *DB
	Objects          archive.Objects
	Policy           archive.Policy
	EvictionEnabled  bool
	LegacyReadsReady bool
}

func (a *EvidenceArchive) reader() archive.Reader {
	return archive.Reader{Repository: a, Objects: a.Objects, Policy: a.Policy}
}
func (a *EvidenceArchive) ReadEvidence(ctx context.Context, k evidence.Key) (evidence.Payload, error) {
	if a == nil {
		return evidence.Payload{}, evidence.ErrUnavailable
	}
	return a.reader().ReadEvidence(ctx, k)
}

// captureDependenciesSQL links a captured record to the records of the same
// transaction: those whose own context names it, plus datums observed with it.
// Discovery runs it for every captured component inside the history fence, so
// its cost must follow that transaction, not the archive. An OR of the two
// conditions reads every datum record. Both MATERIALIZED and the bare id lookup
// in observed are load-bearing: network or kind beside that lookup lets stale
// or missing statistics pick (network,kind,hash) and scan every datum again.
const captureDependenciesSQL = `WITH direct AS(
 SELECT r.id,r.kind FROM evidence_archive_records r WHERE r.network=$2 AND r.context->>'transactionId'=$3
), observed AS MATERIALIZED(
 SELECT r.id,r.network,r.kind FROM evidence_archive_records r
 WHERE r.id=ANY(ARRAY(SELECT o.record_id FROM evidence_archive_observations o WHERE o.context->>'transactionId'=$3))
), related AS(
 SELECT id,kind FROM direct WHERE id<>$1
 UNION SELECT id,kind FROM observed WHERE network=$2 AND kind='datum' AND id<>$1
) INSERT INTO evidence_archive_dependencies(parent_id,child_id) SELECT id,$1 FROM related WHERE kind<>'datum' UNION SELECT $1,id FROM related WHERE $4<>'datum' ON CONFLICT DO NOTHING`

// CaptureEvidence must share the caller's source/checkpoint transaction. The
// caller authenticates original ledger identity before capture. No object I/O.
func CaptureEvidence(ctx context.Context, tx pgx.Tx, p evidence.Payload, c archive.Context) (int64, error) {
	if err := p.Verify(); err != nil {
		return 0, err
	}
	if err := c.Validate(); err != nil {
		return 0, err
	}
	switch p.Key.Kind {
	case evidence.Transaction, evidence.TransactionBody, evidence.WitnessSet, evidence.AuxiliaryData:
		if c.TransactionID != p.Key.Hash {
			return 0, errors.New("archive transaction provenance mismatch")
		}
	}
	c.ObservedAt = c.ObservedAt.UTC()
	metadata := p
	metadata.CBOR = nil
	var id int64
	var digest string
	var existingMeta, existingOrigin []byte
	err := tx.QueryRow(ctx, `INSERT INTO evidence_archive_records(network,kind,hash,metadata,context,payload_sha256,payload_bytes,hot_payload) VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT(network,kind,hash) DO UPDATE SET hash=EXCLUDED.hash RETURNING id,payload_sha256,metadata,context`, p.Key.Network, p.Key.Kind, p.Key.Hash, JSON(metadata), JSON(c), p.SHA256, len(p.CBOR), p.CBOR).Scan(&id, &digest, &existingMeta, &existingOrigin)
	if err != nil {
		return 0, err
	}
	if digest != p.SHA256 {
		return 0, archive.ErrConflict
	}
	var previous evidence.Payload
	var prior archive.Context
	if json.Unmarshal(existingMeta, &previous) != nil || json.Unmarshal(existingOrigin, &prior) != nil {
		return 0, errors.New("invalid existing evidence identity")
	}
	if p.Key.Kind != evidence.Datum {
		if previous.Provenance.BlockHash != p.Provenance.BlockHash || !reflect.DeepEqual(previous.Provenance.TransactionIndex, p.Provenance.TransactionIndex) || prior.BlockSlot != c.BlockSlot || prior.TransactionID != c.TransactionID {
			return 0, archive.ErrConflict
		}
	} else {
		h := blake2b.Sum256(p.CBOR)
		if hex.EncodeToString(h[:]) != p.Key.Hash {
			return 0, archive.ErrConflict
		}
	}
	identity := c
	identity.ObservedAt = time.Time{}
	observation := archive.Digest(JSON(struct {
		Metadata evidence.Payload
		Context  archive.Context
	}{metadata, identity}))
	if _, err = tx.Exec(ctx, `INSERT INTO evidence_archive_observations(record_id,observation_sha256,metadata,context) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, id, observation, JSON(metadata), JSON(c)); err != nil {
		return 0, err
	}
	if c.TransactionID != "" {
		// Original components are the roots of their selected transaction evidence.
		// A shared datum does not pin unrelated creator transactions in reverse.
		if _, err = tx.Exec(ctx, captureDependenciesSQL, id, p.Key.Network, c.TransactionID, string(p.Key.Kind)); err != nil {
			return 0, err
		}
	}
	_, err = tx.Exec(ctx, `INSERT INTO evidence_archive_outbox(record_id) VALUES($1) ON CONFLICT DO NOTHING`, id)
	return id, err
}
func (a *EvidenceArchive) Capture(ctx context.Context, tx pgx.Tx, p evidence.Payload, c archive.Context) (int64, error) {
	if err := a.Policy.Validate(); err != nil {
		return 0, err
	}
	if p.Key.Network != a.Policy.Network {
		return 0, errors.New("archive capture network mismatch")
	}
	return CaptureEvidence(ctx, tx, p, c)
}

// ErrDatumSelectionBusy reports that the next datum in hash order is locked by
// another writer, usually a discovery commit. Nothing was selected and the
// keyset must stay where it is.
var ErrDatumSelectionBusy = errors.New("archive datum selection busy")

// EnqueueHistoricalDatums selects only datum preimages already retained for
// application outputs. Unreferenced chain data is never selected. Hash-keyset
// progress is returned to the caller for durable scheduling; malformed rows stop.
func (a *EvidenceArchive) EnqueueHistoricalDatums(ctx context.Context, after string, limit int) (string, int, error) {
	if err := a.Policy.Validate(); err != nil {
		return after, 0, err
	}
	if limit < 1 || limit > archive.MaxRecords {
		return after, 0, errors.New("invalid archive selection limit")
	}
	type row struct {
		hash, cbor, outref, transaction string
		slot                            int64
		index                           *uint32
	}
	rows, err := a.DB.Pool.Query(ctx, `SELECT d.hash,d.cbor,o.outref,o.transaction_id,o.created_slot FROM chain_history_datums d JOIN LATERAL(SELECT outref,transaction_id,created_slot FROM chain_history_outputs WHERE body->>'datum_hash'=d.hash ORDER BY created_slot,outref LIMIT 1) o ON true WHERE d.hash>$1 AND d.cbor IS NOT NULL AND NOT EXISTS(SELECT FROM evidence_archive_records a WHERE a.network=$3 AND a.kind='datum' AND a.hash=d.hash AND a.legacy_datum_hash=d.hash) ORDER BY d.hash LIMIT $2`, after, limit, a.Policy.Network)
	if err != nil {
		return after, 0, err
	}
	selected := []row{}
	total := 0
	for rows.Next() {
		var r row
		if err = rows.Scan(&r.hash, &r.cbor, &r.outref, &r.transaction, &r.slot); err != nil {
			rows.Close()
			return after, 0, err
		}
		if len(r.cbor) > 2*evidence.MaxPayloadBytes {
			rows.Close()
			return after, 0, errors.New("retained datum exceeds source limit")
		}
		total += len(r.cbor)
		if total > 2*evidence.MaxPackBytes {
			break
		}
		selected = append(selected, r)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return after, 0, err
	}
	err = a.DB.WithTx(ctx, func(tx pgx.Tx) error {
		// Take the selected datum rows first, before any archive row, and never
		// wait for one: discovery holds the rows it reveals for its whole commit
		// and may meet a row this pass holds (NFT-461). Bind only the prefix
		// below the first busy row, so the hash keyset skips nothing; a pass
		// whose first row is busy leaves the keyset for the next pass. The
		// timeout bounds every other wait below the operation budget.
		if _, e := tx.Exec(ctx, `SET LOCAL lock_timeout='5s'`); e != nil {
			return e
		}
		hashes := make([]string, len(selected))
		for i, r := range selected {
			hashes[i] = r.hash
		}
		locked, e := lockFreeDatumRows(ctx, tx, hashes)
		if e != nil {
			return e
		}
		for i, r := range selected {
			if !locked[r.hash] {
				selected = selected[:i]
				break
			}
		}
		if len(selected) == 0 && len(hashes) > 0 {
			return ErrDatumSelectionBusy
		}
		for _, r := range selected {
			raw, e := hex.DecodeString(r.cbor)
			if e != nil || len(raw) == 0 {
				return errors.New("invalid retained datum encoding")
			}
			h := blake2b.Sum256(raw)
			if hex.EncodeToString(h[:]) != r.hash {
				return errors.New("retained datum hash mismatch")
			}
			// The legacy cache authenticates a preimage, but does not retain which
			// witness carried it. An output's creation point is dependency context,
			// never invented original-wire provenance for a later witness reveal.
			provenance := evidence.Provenance{Source: "retained-history-datum"}
			p, e := evidence.Capture(evidence.Key{Network: a.Policy.Network, Kind: evidence.Datum, Hash: r.hash}, raw, provenance)
			if e != nil {
				return e
			}
			id, e := a.Capture(ctx, tx, p, archive.Context{Reason: "history", BlockSlot: r.slot, TransactionID: r.transaction, Outref: r.outref, ObservedAt: time.Now().UTC()})
			if e != nil {
				return e
			}
			// Bind the original table without replacing or re-encoding its bytes.
			tag, e := tx.Exec(ctx, `UPDATE evidence_archive_records SET legacy_datum_hash=$2 WHERE id=$1 AND payload_sha256=$3`, id, r.hash, p.SHA256)
			if e != nil || tag.RowsAffected() != 1 {
				return errors.Join(e, archive.ErrConflict)
			}
			if _, e = tx.Exec(ctx, `UPDATE chain_history_datums SET archive_record_id=$2 WHERE hash=$1 AND cbor=$3`, r.hash, id, r.cbor); e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil {
		return after, 0, err
	}
	if len(selected) > 0 {
		after = selected[len(selected)-1].hash
	}
	return after, len(selected), nil
}

func (a *EvidenceArchive) Claim(ctx context.Context) (*archive.Batch, error) {
	var result *archive.Batch
	err := a.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if _, e := tx.Exec(ctx, `SET LOCAL statement_timeout='5s'`); e != nil {
			return e
		}
		b := &archive.Batch{}
		e := tx.QueryRow(ctx, `SELECT id::text FROM evidence_archive_batches WHERE network=$1 AND state<>'verified' AND (lease_until IS NULL OR lease_until<clock_timestamp()) ORDER BY created_at,id FOR UPDATE SKIP LOCKED LIMIT 1`, a.Policy.Network).Scan(&b.ID)
		if errors.Is(e, pgx.ErrNoRows) {
			rows, e := tx.Query(ctx, `SELECT o.record_id,r.payload_bytes FROM evidence_archive_outbox o JOIN evidence_archive_records r ON r.id=o.record_id WHERE o.state='pending' AND o.batch_id IS NULL AND r.network=$1 ORDER BY o.record_id FOR UPDATE OF o SKIP LOCKED LIMIT $2`, a.Policy.Network, archive.MaxRecords)
			if e != nil {
				return e
			}
			ids := []int64{}
			size := 0
			for rows.Next() {
				var id int64
				var n int
				if e = rows.Scan(&id, &n); e != nil {
					rows.Close()
					return e
				}
				if size+n > evidence.MaxPackBytes {
					break
				}
				size += n
				ids = append(ids, id)
			}
			e = rows.Err()
			rows.Close()
			if e != nil {
				return e
			}
			if len(ids) == 0 {
				return nil
			}
			if e = tx.QueryRow(ctx, `INSERT INTO evidence_archive_batches(network) VALUES($1) RETURNING id::text`, a.Policy.Network).Scan(&b.ID); e != nil {
				return e
			}
			if _, e = tx.Exec(ctx, `UPDATE evidence_archive_outbox SET batch_id=$1::uuid WHERE record_id=ANY($2::bigint[])`, b.ID, ids); e != nil {
				return e
			}
		} else if e != nil {
			return e
		}
		if e = tx.QueryRow(ctx, `UPDATE evidence_archive_batches SET token=token+1,lease_until=clock_timestamp()+interval '1 minute',attempts=attempts+1 WHERE id=$1::uuid RETURNING token`, b.ID).Scan(&b.Token); e != nil {
			return e
		}
		rows, e := tx.Query(ctx, `SELECT r.id,r.metadata,r.context,r.hot_payload FROM evidence_archive_records r JOIN evidence_archive_outbox o ON o.record_id=r.id WHERE o.batch_id=$1::uuid AND o.state='pending' ORDER BY r.id`, b.ID)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			var r archive.Record
			var meta, origin []byte
			if e = rows.Scan(&r.ID, &meta, &origin, &r.Payload.CBOR); e != nil {
				return e
			}
			raw := r.Payload.CBOR
			if json.Unmarshal(meta, &r.Payload) != nil || json.Unmarshal(origin, &r.Context) != nil {
				return errors.New("invalid archive SQL metadata")
			}
			r.Payload.CBOR = raw
			b.Records = append(b.Records, r)
		}
		if e = rows.Err(); e != nil {
			return e
		}
		if len(b.Records) == 0 || len(b.Records) > archive.MaxRecords {
			return errors.New("invalid archive SQL batch")
		}
		result = b
		return nil
	})
	return result, err
}
func (a *EvidenceArchive) Complete(ctx context.Context, b archive.Batch, m archive.Manifest, body []byte, manifestObject string, obj archive.Object) error {
	digest := archive.Digest(body)
	parsed, err := archive.ParseManifest(a.Policy, body, digest)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(parsed, m) {
		return archive.ErrConflict
	}
	if a.Policy.Object(m.Bucket, manifestObject) != nil || obj.Size != int64(len(body)) || len(m.Entries) != len(b.Records) {
		return archive.ErrConflict
	}
	return a.DB.WithTx(ctx, func(tx pgx.Tx) error {
		var live bool
		if err := tx.QueryRow(ctx, `SELECT token=$2 AND lease_until>clock_timestamp() AND state<>'verified' FROM evidence_archive_batches WHERE id=$1::uuid FOR UPDATE`, b.ID, b.Token).Scan(&live); err != nil {
			return err
		}
		if !live {
			return archive.ErrLostClaim
		}
		if _, err := tx.Exec(ctx, `INSERT INTO evidence_archive_manifests(sha256,body,bucket,pack_object,pack_version_id,manifest_object,manifest_version_id,compressed_bytes,raw_bytes) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT DO NOTHING`, digest, body, m.Bucket, m.Object, m.VersionID, manifestObject, obj.VersionID, int64(m.CompressedLength), int64(m.UncompressedLength)); err != nil {
			return err
		}
		for i, r := range b.Records {
			if m.Entries[i].Key != r.Payload.Key || m.Entries[i].SHA256 != r.Payload.SHA256 || !reflect.DeepEqual(m.Entries[i].Provenance, r.Payload.Provenance) || !reflect.DeepEqual(m.Entries[i].Context, r.Context) {
				return archive.ErrConflict
			}
			loc, err := m.Locator(r.Payload.Key, digest)
			if err != nil {
				return err
			}
			tag, err := tx.Exec(ctx, `UPDATE evidence_archive_records r SET manifest_sha256=$2,locator=$3 WHERE r.id=$1 AND r.payload_sha256=$4 AND EXISTS(SELECT FROM evidence_archive_outbox o WHERE o.record_id=r.id AND o.batch_id=$5::uuid AND o.state='pending')`, r.ID, digest, JSON(loc), r.Payload.SHA256, b.ID)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return archive.ErrConflict
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE evidence_archive_outbox SET state='verified' WHERE batch_id=$1::uuid`, b.ID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE evidence_archive_batches SET state='verified',lease_until=NULL,verified_at=clock_timestamp(),failure_code=NULL WHERE id=$1::uuid AND token=$2`, b.ID, b.Token)
		return err
	})
}
func (a *EvidenceArchive) Fail(ctx context.Context, b archive.Batch, code string) error {
	if code != "verification-or-delivery-failed" {
		return errors.New("invalid archive failure code")
	}
	tag, err := a.DB.Pool.Exec(ctx, `UPDATE evidence_archive_batches SET state='failed',failure_code=$3,lease_until=clock_timestamp()+interval '1 minute' WHERE id=$1::uuid AND token=$2 AND state<>'verified'`, b.ID, b.Token, code)
	if err == nil && tag.RowsAffected() != 1 {
		return archive.ErrLostClaim
	}
	return err
}
func (a *EvidenceArchive) Lookup(ctx context.Context, k evidence.Key) (archive.Stored, error) {
	var s archive.Stored
	var metadata, origin, loc []byte
	if k.Validate() != nil || k.Network != a.Policy.Network {
		return s, errors.New("archive lookup network or identity mismatch")
	}
	err := a.DB.Pool.QueryRow(ctx, `SELECT r.metadata,r.context,r.hot_payload,r.locator,m.body FROM evidence_archive_records r LEFT JOIN evidence_archive_manifests m ON m.sha256=r.manifest_sha256 WHERE r.network=$1 AND r.kind=$2 AND r.hash=$3`, k.Network, k.Kind, k.Hash).Scan(&metadata, &origin, &s.Payload.CBOR, &loc, &s.Manifest)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, evidence.ErrUnavailable
	}
	if err != nil {
		return s, err
	}
	raw := s.Payload.CBOR
	if json.Unmarshal(metadata, &s.Payload) != nil || json.Unmarshal(origin, &s.Context) != nil {
		return s, errors.New("invalid archive SQL metadata")
	}
	s.Payload.CBOR = raw
	if s.Payload.Key != k {
		return s, errors.New("archive SQL identity mismatch")
	}
	if len(loc) > 0 {
		var l evidence.Locator
		if json.Unmarshal(loc, &l) != nil {
			return s, errors.New("invalid archive SQL locator")
		}
		s.Locator = &l
	}
	return s, nil
}

type ArchiveMetrics struct{ Pending, Verified, Failed, HotBytes, ArchivedBytes int64 }

func (a *EvidenceArchive) Metrics(ctx context.Context) (ArchiveMetrics, error) {
	var m ArchiveMetrics
	err := a.DB.Pool.QueryRow(ctx, `SELECT count(*) FILTER(WHERE o.state='pending'),count(*) FILTER(WHERE o.state='verified'),(SELECT count(*) FROM evidence_archive_batches WHERE state='failed' AND network=$1),COALESCE(sum(octet_length(r.hot_payload)),0),COALESCE(sum(r.payload_bytes) FILTER(WHERE r.manifest_sha256 IS NOT NULL),0) FROM evidence_archive_records r JOIN evidence_archive_outbox o ON o.record_id=r.id WHERE r.network=$1`, a.Policy.Network).Scan(&m.Pending, &m.Verified, &m.Failed, &m.HotBytes, &m.ArchivedBytes)
	return m, err
}

var archiveOwnerPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9:._-]{0,199}$`)

func archiveID(id int64) error {
	if id <= 0 {
		return fmt.Errorf("invalid archive record ID")
	}
	return nil
}
