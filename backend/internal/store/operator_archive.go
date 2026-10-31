package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"sort"
	"time"

	"github.com/benelferink/nft-market/backend/internal/archive"
	"github.com/benelferink/nft-market/backend/internal/evidence"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/blake2b"
)

// The operator's lookup must not follow temporary tables in a caller-owned
// search path. Other repository methods stay embedded and unused by Reader.
type operatorArchiveRepository struct{ *EvidenceArchive }

func (a operatorArchiveRepository) Lookup(ctx context.Context, key evidence.Key) (archive.Stored, error) {
	var stored archive.Stored
	if key.Validate() != nil || key.Network != a.Policy.Network {
		return stored, errors.New("operator archive lookup identity differs")
	}
	var metadata, origin, locator []byte
	err := a.DB.Pool.QueryRow(ctx, `SELECT r.metadata,r.context,r.hot_payload,r.locator,m.body FROM operations.evidence_archive_records r LEFT JOIN operations.evidence_archive_manifests m ON m.sha256=r.manifest_sha256 WHERE r.network=$1 AND r.kind=$2 AND r.hash=$3`, key.Network, key.Kind, key.Hash).Scan(&metadata, &origin, &stored.Payload.CBOR, &locator, &stored.Manifest)
	if errors.Is(err, pgx.ErrNoRows) {
		return stored, evidence.ErrUnavailable
	}
	if err != nil {
		return stored, err
	}
	raw := stored.Payload.CBOR
	if json.Unmarshal(metadata, &stored.Payload) != nil || json.Unmarshal(origin, &stored.Context) != nil {
		return stored, errors.New("invalid operator archive SQL metadata")
	}
	stored.Payload.CBOR = raw
	if stored.Payload.Key != key {
		return stored, errors.New("operator archive SQL identity differs")
	}
	if len(locator) > 0 {
		var loc evidence.Locator
		if json.Unmarshal(locator, &loc) != nil {
			return stored, errors.New("invalid operator archive SQL locator")
		}
		stored.Locator = &loc
	}
	return stored, nil
}

// PinOperatorHistoricalDatums uses the same original-byte reader as the worker,
// with fixed SQL capabilities instead of direct hot-copy/pin table writes.
// Object reads finish before opening a SQL transaction. A dry run can restore
// its exact cache dependencies, but cannot change dispositions or queue state.
func (a *EvidenceArchive) PinOperatorHistoricalDatums(ctx context.Context, hashes []string) (func(), error) {
	if a == nil || a.DB == nil || len(hashes) > 8192 {
		return nil, errors.New("operator archive datum dependency bound")
	}
	hashes = append([]string(nil), hashes...)
	sort.Strings(hashes)
	type item struct {
		id  int64
		raw string
	}
	items := []item{}
	total := 0
	reader := archive.Reader{Repository: operatorArchiveRepository{a}, Objects: a.Objects, Policy: a.Policy}
	ctx, cancel := context.WithTimeout(ctx, archive.OperationTimeout)
	defer cancel()
	for n, hash := range hashes {
		if n > 0 && hash == hashes[n-1] {
			continue
		}
		key := evidence.Key{Network: a.Policy.Network, Kind: evidence.Datum, Hash: hash}
		if key.Validate() != nil {
			return nil, errors.New("invalid operator archive datum dependency")
		}
		var id int64
		err := a.DB.Pool.QueryRow(ctx, `SELECT id FROM operations.evidence_archive_records WHERE network=$1 AND kind='datum' AND hash=$2 AND legacy_datum_hash=$2`, key.Network, key.Hash).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		payload, err := reader.ReadEvidence(ctx, key)
		if err != nil {
			return nil, err
		}
		h := blake2b.Sum256(payload.CBOR)
		if hex.EncodeToString(h[:]) != hash {
			return nil, errors.New("operator archive datum ledger hash mismatch")
		}
		total += len(payload.CBOR)
		if total > evidence.MaxPackBytes {
			return nil, errors.New("operator archive datum aggregate bound")
		}
		items = append(items, item{id, hex.EncodeToString(payload.CBOR)})
	}
	if len(items) == 0 {
		return func() {}, nil
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	owner := "reader:" + hex.EncodeToString(nonce[:])
	err := a.DB.WithTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout='5s'; SET LOCAL statement_timeout='15s'`); err != nil {
			return err
		}
		ids := make([]int64, 0, len(items))
		for _, i := range items {
			if _, err := tx.Exec(ctx, `SELECT operations.operator_restore_datum($1,$2,$3)`, a.Policy.Network, i.id, i.raw); err != nil {
				return err
			}
			ids = append(ids, i.id)
		}
		_, err := tx.Exec(ctx, `SELECT operations.operator_pin_reader($1,$2,$3::bigint[])`, a.Policy.Network, owner, ids)
		return err
	})
	if err != nil {
		return nil, err
	}
	return func() {
		release, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if _, err := a.DB.Pool.Exec(release, `SELECT operations.operator_release_reader($1)`, owner); err != nil {
			slog.Warn("operator archive reader pin release failed; evidence remains protected")
		}
	}, nil
}
