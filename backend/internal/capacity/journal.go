package capacity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/benelferink/nft-market/backend/internal/maintenance"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Journal struct{ Pool *pgxpool.Pool }
type record struct {
	Controls Controls
	State    Stability
	Pending  *Intent
	Signals  Metrics
}

func decode(data []byte, v any) error {
	if len(data) > 1024*1024 {
		return errors.New("capacity evidence exceeds bound")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("capacity evidence must contain one JSON value")
	}
	return nil
}

func (j Journal) load(ctx context.Context, g *maintenance.Guard, target Target) (record, error) {
	var r record
	r.Controls = Controls{TargetHash: target.Fingerprint(), DryRun: true}
	var b []byte
	err := g.Conn.QueryRow(ctx, `SELECT version,armed,dry_run,evidence FROM capacity_controls WHERE target_hash=$1`, target.Fingerprint()).Scan(&r.Controls.Version, &r.Controls.Armed, &r.Controls.DryRun, &b)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return r, err
	}
	if err == nil {
		var e struct {
			Cost           CostEvidence    `json:"cost"`
			Qualifications []Qualification `json:"qualifications"`
		}
		if err = decode(b, &e); err != nil {
			return r, fmt.Errorf("invalid capacity control evidence: %w", err)
		}
		r.Controls.Cost = e.Cost
		r.Controls.Qualifications = e.Qualifications
	}
	err = g.Conn.QueryRow(ctx, `SELECT state FROM capacity_policy_state WHERE target_hash=$1`, target.Fingerprint()).Scan(&b)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return r, err
	}
	if err == nil {
		if err = decode(b, &r.State); err != nil {
			return r, err
		}
	}
	err = g.Conn.QueryRow(ctx, `SELECT intent FROM capacity_intents WHERE target_hash=$1 AND status IN('prepared','submitted','ambiguous')`, target.Fingerprint()).Scan(&b)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return r, err
	}
	if err == nil {
		var i Intent
		if err = decode(b, &i); err != nil {
			return r, err
		}
		r.Pending = &i
	}
	var at Metrics
	var receipt string
	var provenance []byte
	err = g.Conn.QueryRow(ctx, `SELECT observed_at,receipt_sha256,signals,provenance FROM capacity_signal_evidence WHERE target_hash=$1`, target.Fingerprint()).Scan(&at.At, &receipt, &b, &provenance)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return r, err
	}
	if err == nil {
		if err = decode(b, &r.Signals); err != nil {
			return r, err
		}
		if !sha256RE.MatchString(receipt) {
			return r, errors.New("invalid capacity signal receipt")
		}
		var proof SignalProvenance
		if decode(provenance, &proof) != nil || !proof.Valid(r.Signals) {
			r.Signals = Metrics{}
		}
		r.Signals.At = at.At
	}
	return r, nil
}

func marshal(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func (j Journal) existing(ctx context.Context, g *maintenance.Guard, id string) (*Decision, error) {
	var b []byte
	err := g.Conn.QueryRow(ctx, `SELECT decision FROM capacity_decisions WHERE decision_id=$1`, id).Scan(&b)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var d Decision
	if err = decode(b, &d); err != nil {
		return nil, err
	}
	return &d, nil
}

func (j Journal) save(ctx context.Context, g *maintenance.Guard, target Target, c Controls, d Decision, s Stability, i *Intent) error {
	tx, err := g.Conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if c.Version > 0 {
		var version int64
		if err = tx.QueryRow(ctx, `SELECT version FROM capacity_controls WHERE target_hash=$1 FOR UPDATE`, target.Fingerprint()).Scan(&version); err != nil {
			return err
		}
		if version != c.Version {
			return ErrConflict
		}
		_, err = tx.Exec(ctx, `INSERT INTO capacity_policy_state(target_hash,state) VALUES($1,$2) ON CONFLICT(target_hash) DO UPDATE SET state=EXCLUDED.state`, target.Fingerprint(), marshal(s))
		if err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `INSERT INTO capacity_decisions(decision_id,target_hash,network,observed_at,decision) VALUES($1,$2,$3,$4,$5)`, d.ID, target.Fingerprint(), target.Network, d.At, marshal(d))
	if err != nil {
		return err
	}
	if i != nil {
		// Fence and intent commit together, before the first external mutation.
		if i.Action == "sql" {
			var token int64
			if err = tx.QueryRow(ctx, `SELECT capacity_begin_resize($1)`, i.ID).Scan(&token); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `INSERT INTO capacity_intents(intent_id,decision_id,target_hash,status,intent) VALUES($1,$2,$3,$4,$5)`, i.ID, i.DecisionID, target.Fingerprint(), i.Status, marshal(i))
		if err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (j Journal) finish(ctx context.Context, g *maintenance.Guard, target Target, i Intent, d Decision, s Stability, terminal bool) error {
	tx, err := g.Conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	r, err := tx.Exec(ctx, `UPDATE capacity_intents SET status=$2,intent=$3,updated_at=clock_timestamp() WHERE intent_id=$1 AND status IN('prepared','submitted','ambiguous')`, i.ID, i.Status, marshal(i))
	if err != nil {
		return err
	}
	if r.RowsAffected() != 1 {
		return ErrConflict
	}
	if terminal && i.Action == "sql" {
		if _, err = tx.Exec(ctx, `SELECT capacity_finish_resize($1)`, i.ID); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE capacity_decisions SET decision=$2,observed_at=$3 WHERE decision_id=$1`, i.DecisionID, marshal(d), d.At); err != nil {
		return err
	}
	if terminal {
		_, err = tx.Exec(ctx, `UPDATE capacity_policy_state SET state=$2 WHERE target_hash=$1`, target.Fingerprint(), marshal(s))
		if err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (j Journal) controlUnchanged(ctx context.Context, g *maintenance.Guard, target Target, c Controls) error {
	var version int64
	var armed, dry bool
	if err := g.Conn.QueryRow(ctx, `SELECT version,armed,dry_run FROM capacity_controls WHERE target_hash=$1`, target.Fingerprint()).Scan(&version, &armed, &dry); err != nil {
		return err
	}
	if version != c.Version || !armed || dry {
		return ErrConflict
	}
	return nil
}
