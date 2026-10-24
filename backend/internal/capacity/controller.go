package capacity

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/benelferink/nft-market/backend/internal/maintenance"
)

// BudgetCheck must validate authenticated current SQL/role limits and the
// requested profile's qualified connection capacity. Nil refuses all mutations.
type BudgetCheck func(context.Context, Profile, Qualification) error

type Controller struct {
	Target         Target
	Journal        Journal
	Platform       Platform
	Now            func() time.Time
	AllowMutations bool
	BudgetCheck    BudgetCheck
}

func (c *Controller) currentTime() time.Time {
	if c.Now != nil {
		return c.Now().UTC()
	}
	return time.Now().UTC()
}

func (c *Controller) RunOnce(ctx context.Context) (Decision, error) {
	if err := c.Target.Validate(); err != nil {
		return Decision{}, err
	}
	if c.Journal.Pool == nil || c.Platform == nil {
		return Decision{}, errors.New("capacity dependencies are required")
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	now := c.currentTime()
	g, err := maintenance.Lock(ctx, c.Journal.Pool)
	if err != nil {
		return Decision{}, err
	}
	defer g.Close()
	r, err := c.Journal.load(ctx, g, c.Target)
	if err != nil {
		return Decision{}, err
	}
	if r.Pending != nil {
		return c.reconcile(ctx, g, now, r)
	}
	f, err := g.Fence(ctx)
	if err != nil {
		return Decision{}, err
	}
	var otherIntent bool
	if err = g.Conn.QueryRow(ctx, `SELECT EXISTS(SELECT FROM capacity_intents WHERE target_hash<>$1 AND status IN('prepared','submitted','ambiguous'))`, c.Target.Fingerprint()).Scan(&otherIntent); err != nil {
		return Decision{}, err
	}
	idBytes := sha256.Sum256(fmt.Appendf(nil, "%s:%d:%d", c.Target.Fingerprint(), r.Controls.Version, now.Unix()/300))
	id := hex.EncodeToString(idBytes[:])
	if d, err := c.Journal.existing(ctx, g, id); err != nil {
		return Decision{}, err
	} else if d != nil {
		return *d, nil
	}
	var o Observation
	if f.Kind == "" && !otherIntent {
		o, err = c.Platform.Observe(ctx, c.Target)
	}
	now = c.currentTime()
	var d Decision
	var s Stability
	if f.Kind != "" || otherIntent || err != nil {
		reason := "platform_evidence_unavailable"
		if f.Kind != "" {
			reason = "maintenance_active"
		}
		if otherIntent {
			reason = "unresolved_other_target_intent"
		}
		var gap *EvidenceError
		if errors.As(err, &gap) && regexp.MustCompile(`^[a-z_]{1,64}$`).MatchString(gap.Code) {
			reason = gap.Code
		}
		d = Decision{At: now, Action: "hold", Reason: reason, Status: "held", Armed: r.Controls.Armed, DryRun: r.Controls.DryRun, EvidenceGaps: []string{reason}, AlertsUSD: []int{}}
		s = Stability{LastSQLResize: r.State.LastSQLResize}
	} else {
		// Attribution has its own receipt/time; unknown or stale signals cannot be
		// replaced by a healthy-looking Cloud Monitoring CPU value.
		o.Metrics.SQLAttributedDelay = r.Signals.SQLAttributedDelay
		o.Metrics.SQLBottleneck = r.Signals.SQLBottleneck
		o.Metrics.ProviderBottleneck = r.Signals.ProviderBottleneck
		o.Metrics.Saturated = r.Signals.Saturated
		o.Metrics.LowerTierHeadroom = r.Signals.LowerTierHeadroom
		if r.Signals.At.IsZero() || r.Signals.At.After(now.Add(30*time.Second)) || now.Sub(r.Signals.At) > 10*time.Minute {
			o.Metrics.At = time.Time{}
		} else if r.Signals.At.Before(o.Metrics.At) {
			o.Metrics.At = r.Signals.At
		}
		d, s = Evaluate(now, c.Target, o, r.Controls, r.State)
		if r.Signals.SQLAttributedDelay == nil || r.Signals.SQLBottleneck == nil || r.Signals.ProviderBottleneck == nil || r.Signals.Saturated == nil || r.Signals.LowerTierHeadroom == nil {
			d.EvidenceGaps = append(d.EvidenceGaps, "attribution_missing_or_unverified")
		}
	}
	d.ID = id
	var intent *Intent
	if d.Action != "hold" {
		var qualification Qualification
		for _, q := range r.Controls.Qualifications {
			if q.Profile == d.Desired {
				qualification = q
				break
			}
		}
		if c.BudgetCheck == nil || c.BudgetCheck(ctx, d.Desired, qualification) != nil {
			d.Action = "hold"
			d.Desired = d.Current
			d.Reason = "connection_budget_unqualified"
			d.Status = "held"
			d.EvidenceGaps = append(d.EvidenceGaps, "connection_budget")
		} else {
			// Read latency may cross a freshness, qualification-expiry or
			// Jerusalem down-window boundary. Re-evaluate before committing the
			// intent, using the original persisted window (not a second sample).
			freshDecision, freshState := Evaluate(c.currentTime(), c.Target, o, r.Controls, r.State)
			freshDecision.ID = id
			if freshDecision.Desired != d.Desired && freshDecision.Action != "hold" {
				freshDecision.Action = "hold"
				freshDecision.Desired = freshDecision.Current
				freshDecision.Reason = "evidence_changed_before_dispatch"
				freshDecision.Status = "held"
			}
			d, s = freshDecision, freshState
			if d.Action != "hold" && (!c.AllowMutations || !r.Controls.Armed || r.Controls.DryRun) {
				d.Status = "dry_run"
			} else if d.Action != "hold" {
				var random [16]byte
				if _, err = rand.Read(random[:]); err != nil {
					return Decision{}, err
				}
				intent = &Intent{ID: hex.EncodeToString(random[:]), DecisionID: d.ID, CreatedAt: d.At, ControlVersion: r.Controls.Version, Action: d.Action, Before: o, Desired: d.Desired, Status: "prepared"}
				d.Status = "prepared"
			}
		}
	}
	if err = c.Journal.save(ctx, g, c.Target, r.Controls, d, s, intent); err != nil {
		return Decision{}, err
	}
	if intent == nil {
		return d, nil
	}
	if err = c.Journal.controlUnchanged(ctx, g, c.Target, r.Controls); err != nil {
		intent.Status = "cancelled"
		d.Status = "cancelled"
		d.Reason = "controls_changed_before_dispatch"
		return d, c.Journal.finish(ctx, g, c.Target, *intent, d, s, true)
	}
	op, applyErr := c.Platform.Apply(ctx, c.Target, *intent)
	intent.Operation = op
	terminal := false
	switch {
	case applyErr == nil && op != "":
		intent.Status = "submitted"
		d.Status = "submitted"
	case errors.Is(applyErr, ErrConflict) || errors.Is(applyErr, ErrRejected):
		intent.Status = "failed"
		d.Status = "failed"
		d.Reason = "platform_rejected"
		terminal = true
	default:
		intent.Status = "ambiguous"
		d.Status = "ambiguous"
		d.Reason = "dispatch_ambiguous"
	}
	// SQL interruption here leaves prepared intent/fence intact. The next run
	// reads/reconciles it; it never automatically sends the request again.
	if err = c.Journal.finish(ctx, g, c.Target, *intent, d, s, terminal); err != nil {
		return d, err
	}
	return d, nil
}

func (c *Controller) reconcile(ctx context.Context, g *maintenance.Guard, now time.Time, r record) (Decision, error) {
	i := *r.Pending
	d, err := c.Journal.existing(ctx, g, i.DecisionID)
	if err != nil || d == nil {
		if err == nil {
			err = errors.New("capacity intent has no decision")
		}
		return Decision{}, err
	}
	f, err := g.Fence(ctx)
	if err != nil {
		return *d, err
	}
	if i.Action == "sql" && (f.Kind != "sql-resize" || f.Owner != i.ID) {
		return *d, errors.New("capacity intent lost its durable SQL fence")
	}
	op, err := c.Platform.Reconcile(ctx, c.Target, i)
	if err != nil {
		return *d, err
	}
	now = c.currentTime()
	s := r.State
	d.At = now
	d.Armed = r.Controls.Armed
	d.DryRun = r.Controls.DryRun
	if !i.Before.Metrics.At.IsZero() {
		age := now.Sub(i.Before.Metrics.At).Seconds()
		d.MetricsAgeSeconds = &age
	}
	if !r.Controls.Cost.At.IsZero() {
		age := now.Sub(r.Controls.Cost.At).Seconds()
		d.CostAgeSeconds = &age
	}
	terminal := false
	switch {
	case op.Ambiguous:
		i.Status = "ambiguous"
		d.Status = "ambiguous"
		d.Reason = "operation_evidence_gap"
	case !op.Done:
		d.Status = "submitted"
		d.Reason = "operation_pending"
	case op.Failed:
		i.Status = "failed"
		d.Status = "failed"
		d.Reason = "operation_failed"
		terminal = true
	default:
		i.Status = "succeeded"
		d.Status = "succeeded"
		d.Reason = "operation_reconciled"
		terminal = true
	}
	if terminal {
		if op.Profile != nil && op.Profile.Valid() {
			d.Current = *op.Profile
		} else if !op.Failed {
			d.Current = i.Desired
		} else {
			d.Current = Profile{}
		}
		last := s.LastSQLResize
		if i.Action == "sql" {
			last = now
		} // A failed attempt may still have interrupted SQL.
		s = Stability{LastSQLResize: last}
	}
	return *d, c.Journal.finish(ctx, g, c.Target, i, *d, s, terminal)
}
