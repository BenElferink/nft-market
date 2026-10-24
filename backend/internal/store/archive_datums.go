package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"sort"
	"time"

	"github.com/benelferink/nft-market/backend/internal/archive"
	"github.com/benelferink/nft-market/backend/internal/evidence"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/blake2b"
)

// PinHistoricalDatums restores only original archived bytes before a consumer's
// SQL snapshot. Persistent reader pins bridge restore -> snapshot -> close; an
// interrupted reader conservatively leaves its pin until explicitly reconciled.
func (a *EvidenceArchive) PinHistoricalDatums(ctx context.Context, hashes []string) (func(), error) {
	if len(hashes) > 8192 {
		return nil, errors.New("archive datum dependency bound")
	}
	hashes = append([]string(nil), hashes...)
	sort.Strings(hashes)
	type item struct {
		id      int64
		key     evidence.Key
		payload evidence.Payload
	}
	items := []item{}
	size := 0
	ctx, cancel := context.WithTimeout(ctx, archive.OperationTimeout)
	defer cancel()
	for i, hash := range hashes {
		if i > 0 && hash == hashes[i-1] {
			continue
		}
		key := evidence.Key{Network: a.Policy.Network, Kind: evidence.Datum, Hash: hash}
		if key.Validate() != nil {
			return nil, errors.New("invalid archive datum dependency")
		}
		var id int64
		err := a.DB.Pool.QueryRow(ctx, `SELECT id FROM evidence_archive_records WHERE network=$1 AND kind='datum' AND hash=$2 AND legacy_datum_hash=$2`, key.Network, key.Hash).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		p, err := a.ReadEvidence(ctx, key)
		if err != nil {
			return nil, err
		}
		h := blake2b.Sum256(p.CBOR)
		if hex.EncodeToString(h[:]) != hash {
			return nil, errors.New("archive datum ledger hash mismatch")
		}
		size += len(p.CBOR)
		if size > evidence.MaxPackBytes {
			return nil, errors.New("archive datum aggregate bound")
		}
		items = append(items, item{id: id, key: key, payload: p})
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
		if err := archiveGuard(ctx, tx); err != nil {
			return err
		}
		ids := []int64{}
		for _, i := range items {
			// Normal witness revival locks the source row before its hot-mirror
			// trigger updates the archive row. Establish the same order, including
			// absent rows: the preliminary INSERT omits archive_record_id so its
			// BEFORE INSERT trigger cannot take the archive lock first.
			if _, err := tx.Exec(ctx, `INSERT INTO chain_history_datums(hash,cbor) VALUES($1,$2) ON CONFLICT DO NOTHING`, i.key.Hash, hex.EncodeToString(i.payload.CBOR)); err != nil {
				return err
			}
			tag, err := tx.Exec(ctx, `UPDATE chain_history_datums SET cbor=$2,archive_record_id=$3 WHERE hash=$1 AND (cbor IS NULL OR decode(cbor,'hex')=$4)`, i.key.Hash, hex.EncodeToString(i.payload.CBOR), i.id, i.payload.CBOR)
			if err != nil {
				return err
			}
			if tag.RowsAffected() != 1 {
				return archive.ErrConflict
			}
			ids = append(ids, i.id)
		}
		return a.Pin(ctx, tx, "reader", owner, ids)
	})
	if err != nil {
		return nil, err
	}
	release := func() {
		releaseCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if err := a.Unpin(releaseCtx, "reader", owner); err != nil {
			slog.Warn("archive reader pin release failed; evidence remains protected")
		}
	}
	return release, nil
}
