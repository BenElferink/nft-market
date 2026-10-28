package loadqualification

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"reflect"
	"strings"
	"time"

	"github.com/benelferink/nft-market/backend/internal/archive"
	"github.com/benelferink/nft-market/backend/internal/archive/archivetest"
	"github.com/benelferink/nft-market/backend/internal/evidence"
	"github.com/benelferink/nft-market/backend/internal/store"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/blake2b"
)

type mixedArchive struct {
	reader   *store.EvidenceArchive
	objects  *archivetest.Memory
	payloads []evidence.Payload
	ids      []int64
}

func digestBytes(raw []byte) string { sum := sha256.Sum256(raw); return hex.EncodeToString(sum[:]) }

// These bytes are explicit local original fixtures. Their integrity is tested;
// no ledger/source authenticity or native archive deployment is asserted.
func mixedArchivePayloads() ([]evidence.Payload, error) {
	var out []evidence.Payload
	for i := 0; i < 8; i++ {
		kind := evidence.Datum
		raw := []byte{0x18, byte(16 + i)} // Deliberately retain this exact encoding.
		if i >= 4 {
			kind = evidence.TransactionBody
			raw = []byte{0xa3, 0x00, 0x80, 0x01, 0x80, 0x02, byte(i)}
		}
		hash := blake2b.Sum256(raw)
		position := uint32(i)
		p, err := evidence.Capture(evidence.Key{Network: "mainnet", Kind: kind, Hash: hex.EncodeToString(hash[:])}, raw,
			evidence.Provenance{Source: "local-mixed-original", BlockHash: strings.Repeat("8", 64), TransactionIndex: &position})
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

func seedMixedArchive(ctx context.Context, pool *pgxpool.Pool) (*mixedArchive, error) {
	m := &mixedArchive{objects: &archivetest.Memory{}}
	var err error
	if m.payloads, err = mixedArchivePayloads(); err != nil {
		return nil, err
	}
	m.reader = &store.EvidenceArchive{DB: &store.DB{Pool: pool}, Objects: m.objects, Policy: archive.Policy{Bucket: "private-local-mixed-fixture", Prefix: "evidence/", Network: "mainnet"}}
	for _, p := range m.payloads {
		transaction := p.Key.Hash
		origin := archive.Context{Reason: "history", BlockSlot: 100, TransactionID: transaction, Outref: transaction + "#0", ObservedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
		var id int64
		if err = m.reader.DB.WithTx(ctx, func(tx pgx.Tx) error { var e error; id, e = m.reader.Capture(ctx, tx, p, origin); return e }); err != nil {
			return nil, err
		}
		m.ids = append(m.ids, id)
	}
	if worked, err := (archive.Worker{Repository: m.reader, Objects: m.objects, Policy: m.reader.Policy}).RunOnce(ctx); err != nil || !worked {
		return nil, errors.New("mixed archive delivery incomplete")
	}
	// Establish exact owned cold fixture rows, rather than exercising operational
	// eviction or modifying age/backup/restore proof. Eviction remains disabled.
	for i, id := range m.ids {
		tag, err := pool.Exec(ctx, `UPDATE evidence_archive_records SET hot_payload=NULL WHERE id=$1 AND payload_sha256=$2 AND hot_payload=$3 AND manifest_sha256 IS NOT NULL AND locator IS NOT NULL`, id, m.payloads[i].SHA256, m.payloads[i].CBOR)
		if err != nil || tag.RowsAffected() != 1 {
			return nil, errors.New("mixed cold archive setup differs")
		}
	}
	return m, nil
}

func exactPayload(want, got evidence.Payload) bool {
	return want.Key == got.Key && want.SchemaVersion == got.SchemaVersion && want.SHA256 == got.SHA256 && bytes.Equal(want.CBOR, got.CBOR) && reflect.DeepEqual(want.Provenance, got.Provenance) && got.Verify() == nil
}

func (m *mixedArchive) probe(ctx context.Context, out *MixedArchiveEvidence) error {
	var cold int
	if m.reader.DB.Pool.QueryRow(ctx, `SELECT count(*) FROM evidence_archive_records WHERE id=ANY($1::bigint[]) AND hot_payload IS NULL AND manifest_sha256 IS NOT NULL`, m.ids).Scan(&cold) != nil || cold != 8 {
		return errors.New("mixed cold archive identity differs")
	}
	before := m.objects.Ranges
	read := func(i int) bool {
		out.Probes++
		p, err := m.reader.ReadEvidence(ctx, m.payloads[i].Key)
		if err != nil || !exactPayload(m.payloads[i], p) {
			return false
		}
		out.ColdReads++
		return true
	}
	for i := 0; i < 8; i++ {
		if !read(i) {
			return errors.New("mixed archive original mismatch")
		}
	}
	for _, i := range []int{0, 1, 4, 5} {
		if !read(i) {
			return errors.New("mixed repeated cold read differs")
		}
	}
	out.Probes++
	if _, err := m.reader.ReadEvidence(ctx, evidence.Key{Network: "mainnet", Kind: evidence.Datum, Hash: strings.Repeat("f", 64)}); !errors.Is(err, evidence.ErrUnavailable) {
		return errors.New("mixed missing archive evidence became known")
	}
	out.UnavailableRejected++
	stored, err := m.reader.Lookup(ctx, m.payloads[0].Key)
	if err != nil || stored.Locator == nil {
		return errors.New("mixed archive locator unavailable")
	}
	m.objects.Corrupt(stored.Locator.Bucket, stored.Locator.Object)
	out.Probes++
	_, err = m.reader.ReadEvidence(ctx, m.payloads[0].Key)
	out.CorruptionRejected = err != nil
	m.objects.Corrupt(stored.Locator.Bucket, stored.Locator.Object) // Exact local object repair.
	if !out.CorruptionRejected {
		return errors.New("mixed archive corruption accepted")
	}
	out.RepairedReadPassed = read(0)
	if !out.RepairedReadPassed {
		return errors.New("mixed exact object repair differs")
	}
	wrong := m.payloads[0].Key
	wrong.Network = "preview"
	out.Probes++
	_, err = m.reader.ReadEvidence(ctx, wrong)
	out.NetworkMismatchRejected = err != nil
	out.ObjectRanges = m.objects.Ranges - before
	out.OriginalBytesPreserved = out.ColdReads == 13
	if !out.NetworkMismatchRejected || out.Probes != 16 || out.ColdReads != 13 || out.ObjectRanges != 14 {
		return errors.New("mixed archive probe bounds differ")
	}
	return nil
}
