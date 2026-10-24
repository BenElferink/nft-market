package capacity

import "time"

func episode(start time.Time, condition bool, at time.Time) time.Time {
	if !condition {
		return time.Time{}
	}
	if start.IsZero() {
		return at
	}
	return start
}

func elapsed(start, now time.Time, d time.Duration) bool {
	return !start.IsZero() && now.Sub(start) >= d
}

// Evaluate advances only continuous, fresh observations. A missed invocation,
// restart with no persisted history, profile change or evidence gap resets the
// windows; elapsed wall time alone cannot certify a quiet week.
func Evaluate(now time.Time, target Target, o Observation, c Controls, s Stability) (Decision, Stability) {
	d := Decision{At: now, Action: "hold", Reason: "within_bounds", Status: "held", Current: o.Profile, Desired: o.Profile, Armed: c.Armed, DryRun: c.DryRun, AlertsUSD: []int{}, EvidenceGaps: []string{}}
	if !o.Metrics.At.IsZero() {
		v := now.Sub(o.Metrics.At).Seconds()
		d.MetricsAgeSeconds = &v
	}
	if !c.Cost.At.IsZero() {
		v := now.Sub(c.Cost.At).Seconds()
		d.CostAgeSeconds = &v
	}
	gap := func(reason string) (Decision, Stability) {
		d.Action = "hold"
		d.Desired = d.Current
		d.Status = "held"
		d.Reason = reason
		d.EvidenceGaps = append(d.EvidenceGaps, reason)
		return d, Stability{LastSQLResize: s.LastSQLResize}
	}
	if target.Validate() != nil || o.TargetFingerprint != target.Fingerprint() || c.TargetHash != target.Fingerprint() || c.Version <= 0 || !o.Profile.Valid() || o.At.After(now.Add(30*time.Second)) || now.Sub(o.At) > 10*time.Minute || o.WorkerETag == "" || o.SQLSettingsVersion <= 0 {
		return gap("target_or_settings_evidence")
	}
	created, _ := time.Parse(time.RFC3339Nano, target.SQLCreateTime)
	if created.After(now.Add(30 * time.Second)) {
		return gap("target_creation_in_future")
	}
	if forecast, ok := c.Cost.Forecast(now, o.Profile, o.Profile); ok {
		d.ForecastUSDMicros = &forecast
		for _, threshold := range []int{250, 375, 450} {
			if forecast >= int64(threshold)*1_000_000 {
				d.AlertsUSD = append(d.AlertsUSD, threshold)
			}
		}
	}
	if !o.Metrics.Valid(now) {
		return gap("metrics_missing_stale_or_invalid")
	}
	if _, ok := c.Cost.Forecast(now, o.Profile, o.Profile); !ok {
		return gap("cost_missing_stale_or_incomplete")
	}
	if o.WorkerReconciling || o.SQLOperationActive {
		d.Reason = "platform_operation_active"
		return d, Stability{LastSQLResize: s.LastSQLResize}
	}
	if !s.LastMetricAt.IsZero() && !o.Metrics.At.After(s.LastMetricAt) {
		return gap("metrics_not_advanced")
	}
	if s.Profile != o.Profile || s.LastSample.IsZero() || !now.After(s.LastSample) || now.Sub(s.LastSample) > 10*time.Minute {
		s = Stability{LastSQLResize: s.LastSQLResize, Profile: o.Profile}
	}
	m := o.Metrics
	s.WorkerUp = episode(s.WorkerUp, *m.RunnableAgeSeconds > 120 && *m.WorkerCPU > 70 && !*m.ProviderBottleneck && !*m.SQLBottleneck, m.At)
	s.WorkerDown = episode(s.WorkerDown, *m.RunnableAgeSeconds < 30 && *m.WorkerCPU < 35 && !*m.Saturated && !*m.ProviderBottleneck && !*m.SQLBottleneck, m.At)
	s.SQLUp = episode(s.SQLUp, *m.SQLCPU > 70 && *m.SQLAttributedDelay && !*m.ProviderBottleneck, m.At)
	s.SQLQuiet = episode(s.SQLQuiet, *m.SQLCPU < 20 && !*m.Saturated && !*m.SQLBottleneck && !*m.ProviderBottleneck && !*m.SQLAttributedDelay && *m.LowerTierHeadroom, m.At)
	s.LastSample = now
	s.LastMetricAt = m.At
	idx := tierIndex(o.Profile.Tier)
	// One action per invocation. An attributed SQL bottleneck takes priority.
	if idx < 2 && elapsed(s.SQLUp, m.At, 10*time.Minute) {
		d.Action = "sql"
		d.Desired.Tier = tiers[idx+1]
		d.Reason = "sql_sustained_pressure"
	} else if o.Profile.Workers == 1 && elapsed(s.WorkerUp, m.At, 5*time.Minute) {
		d.Action = "worker"
		d.Desired.Workers = 2
		d.Reason = "worker_sustained_pressure"
	} else if o.Profile.Workers == 2 && elapsed(s.WorkerDown, m.At, 30*time.Minute) {
		d.Action = "worker"
		d.Desired.Workers = 1
		d.Reason = "worker_quiet"
	} else if idx > 0 && elapsed(s.SQLQuiet, m.At, 7*24*time.Hour) && downWindow(now) {
		d.Action = "sql"
		d.Desired.Tier = tiers[idx-1]
		d.Reason = "sql_qualified_quiet_week"
	}
	if d.Action == "sql" && !s.LastSQLResize.IsZero() && now.Sub(s.LastSQLResize) < 24*time.Hour {
		d.Action = "hold"
		d.Desired = d.Current
		d.Reason = "sql_cooldown"
	}
	forecast, known := c.Cost.Forecast(now, d.Current, d.Desired)
	if !known {
		return gap("requested_profile_cost_missing")
	}
	d.ForecastUSDMicros = &forecast
	d.AlertsUSD = []int{}
	for _, threshold := range []int{250, 375, 450} {
		if forecast >= int64(threshold)*1_000_000 {
			d.AlertsUSD = append(d.AlertsUSD, threshold)
		}
	}
	if d.Action == "hold" {
		return d, s
	}
	growth := d.Desired.Workers > d.Current.Workers || tierIndex(d.Desired.Tier) > tierIndex(d.Current.Tier)
	if growth && forecast > 450_000_000 {
		d.Action = "hold"
		d.Desired = d.Current
		d.Reason = "forecast_above_450"
		return d, s
	}
	qualified := false
	qualificationCount := 0
	for _, q := range c.Qualifications {
		if q.Profile == d.Desired {
			qualificationCount++
		}
		if q.Profile == d.Desired && q.TargetFingerprint == target.Fingerprint() && q.SourceRevision == target.SourceRevision && sha256RE.MatchString(q.ReceiptSHA256) && !q.QualifiedAt.IsZero() && !q.QualifiedAt.Before(created) && !q.QualifiedAt.After(now) && q.ExpiresAt.After(now) && q.MaxConnections > 0 && q.ConnectionBudgetOK && (tierIndex(d.Desired.Tier) >= idx || q.LowerHeadroomTested) {
			qualified = true
		}
	}
	if qualificationCount > 1 {
		return gap("qualification_contradiction")
	}
	if !qualified {
		d.Action = "hold"
		d.Desired = d.Current
		d.Reason = "profile_unqualified"
		d.EvidenceGaps = append(d.EvidenceGaps, "profile_qualification")
		return d, s
	}
	d.Status = "proposed"
	return d, s
}

func downWindow(now time.Time) bool {
	loc, err := time.LoadLocation("Asia/Jerusalem")
	if err != nil {
		return false
	}
	t := now.In(loc)
	return t.Hour() == 3 && t.Minute() < 5
}
