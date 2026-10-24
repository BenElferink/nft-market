package capacity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/benelferink/nft-market/backend/internal/maintenance"
	"github.com/jackc/pgx/v5"
)

type SignalProvenance struct {
	SQLReceiptSHA256        string `json:"sqlReceiptSha256"`
	ProviderReceiptSHA256   string `json:"providerReceiptSha256"`
	SaturationReceiptSHA256 string `json:"saturationReceiptSha256"`
	HeadroomReceiptSHA256   string `json:"headroomReceiptSha256"`
}

func (p SignalProvenance) Valid(m Metrics) bool {
	return ((m.SQLAttributedDelay == nil && m.SQLBottleneck == nil) || sha256RE.MatchString(p.SQLReceiptSHA256)) && (m.ProviderBottleneck == nil || sha256RE.MatchString(p.ProviderReceiptSHA256)) && (m.Saturated == nil || sha256RE.MatchString(p.SaturationReceiptSHA256)) && (m.LowerTierHeadroom == nil || sha256RE.MatchString(p.HeadroomReceiptSHA256))
}

// Publication is an operator-reviewed artifact, not a controller request. A
// known false needs the same provenance as a known true. Nil remains unknown.
// Native CPU and queue data are always acquired separately by GooglePlatform.
type Publication struct {
	Target          Target           `json:"target"`
	ExpectedVersion int64            `json:"expectedVersion"`
	ReceiptSHA256   string           `json:"receiptSha256"`
	Cost            CostEvidence     `json:"cost"`
	Qualifications  []Qualification  `json:"qualifications"`
	Signals         Metrics          `json:"signals"`
	Provenance      SignalProvenance `json:"provenance"`
}

func ParsePublication(data []byte, target Target, now time.Time) (Publication, error) {
	var p Publication
	if err := decode(data, &p); err != nil {
		return p, errors.New("invalid capacity publication JSON or schema")
	}
	if target.Validate() != nil || p.Target != target || p.ExpectedVersion < 0 || !sha256RE.MatchString(p.ReceiptSHA256) || !p.Cost.Profile.Valid() || p.Signals.At.IsZero() || p.Signals.At.After(now.Add(30*time.Second)) || !p.Provenance.Valid(p.Signals) || len(p.Qualifications) > 6 {
		return p, errors.New("publication target, version, review or signal provenance is invalid")
	}
	seen := map[Profile]bool{}
	for _, q := range p.Qualifications {
		if !q.Profile.Valid() || seen[q.Profile] || q.TargetFingerprint != target.Fingerprint() || q.SourceRevision != target.SourceRevision || !sha256RE.MatchString(q.ReceiptSHA256) {
			return p, errors.New("qualification identity or unique profile differs")
		}
		seen[q.Profile] = true
	}
	return p, nil
}

// Publish requires the actual schema owner. It uses the maintenance advisory
// boundary and an expected-version CAS, preserves activation flags, and cannot
// send any platform request. The runtime controller role is denied.
func (j Journal) Publish(ctx context.Context, p Publication) (int64, error) {
	b, err := json.Marshal(p)
	if err != nil {
		return 0, errors.New("invalid publication values")
	}
	if _, err = ParsePublication(b, p.Target, time.Now().UTC()); err != nil {
		return 0, err
	}
	g, err := maintenance.Lock(ctx, j.Pool)
	if err != nil {
		return 0, err
	}
	defer g.Close()
	var owner bool
	if err = g.Conn.QueryRow(ctx, `SELECT current_user=pg_get_userbyid(relowner) FROM pg_class WHERE oid='public.capacity_controls'::regclass`).Scan(&owner); err != nil || !owner {
		return 0, errors.New("capacity evidence publication requires the schema owner")
	}
	tx, err := g.Conn.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	evidence := struct {
		Cost           CostEvidence    `json:"cost"`
		Qualifications []Qualification `json:"qualifications"`
	}{p.Cost, p.Qualifications}
	var version int64
	if p.ExpectedVersion == 0 {
		err = tx.QueryRow(ctx, `INSERT INTO capacity_controls(target_hash,evidence) VALUES($1,$2) ON CONFLICT DO NOTHING RETURNING version`, p.Target.Fingerprint(), marshal(evidence)).Scan(&version)
	} else {
		err = tx.QueryRow(ctx, `UPDATE capacity_controls SET version=version+1,evidence=$3 WHERE target_hash=$1 AND version=$2 RETURNING version`, p.Target.Fingerprint(), p.ExpectedVersion, marshal(evidence)).Scan(&version)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		// A retry after output/connection loss may recover exactly the previous
		// publication. A different payload never reuses its expected version.
		err = tx.QueryRow(ctx, `SELECT c.version FROM capacity_controls c JOIN capacity_signal_evidence s ON s.target_hash=c.target_hash WHERE c.target_hash=$1 AND c.version=$2 AND c.evidence=$3::jsonb AND s.receipt_sha256=$4 AND s.signals=$5::jsonb AND s.provenance=$6::jsonb`, p.Target.Fingerprint(), p.ExpectedVersion+1, marshal(evidence), p.ReceiptSHA256, marshal(p.Signals), marshal(p.Provenance)).Scan(&version)
		if err == nil {
			return version, tx.Commit(ctx)
		}
	}
	if err != nil {
		return 0, fmt.Errorf("%w: evidence version differs", ErrConflict)
	}
	_, err = tx.Exec(ctx, `INSERT INTO capacity_signal_evidence(target_hash,observed_at,receipt_sha256,signals,provenance) VALUES($1,$2,$3,$4,$5) ON CONFLICT(target_hash) DO UPDATE SET observed_at=EXCLUDED.observed_at,receipt_sha256=EXCLUDED.receipt_sha256,signals=EXCLUDED.signals,provenance=EXCLUDED.provenance`, p.Target.Fingerprint(), p.Signals.At, p.ReceiptSHA256, marshal(p.Signals), marshal(p.Provenance))
	if err != nil {
		return 0, err
	}
	return version, tx.Commit(ctx)
}
