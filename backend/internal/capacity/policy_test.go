package capacity

import (
	"math"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"
)

func ptr[T any](v T) *T { return &v }
func fixtureTarget() Target {
	return Target{Network: "mainnet", Project: "aggro-example", Region: "us-central1", WorkerPool: "aggro-worker", WorkerUID: "qualified-worker-uid", WorkerRevision: "projects/aggro-example/locations/us-central1/workerPools/aggro-worker/revisions/aggro-worker-00001", SQLInstance: "aggro-sql", SQLConnectionName: "aggro-example:us-central1:aggro-sql", SQLCreateTime: "2026-01-01T00:00:00Z", SourceRevision: strings.Repeat("a", 40)}
}
func fixture(now time.Time) (Target, Observation, Controls) {
	t := fixtureTarget()
	profile := Profile{1, Launch}
	o := Observation{At: now, TargetFingerprint: t.Fingerprint(), Profile: profile, WorkerETag: "etag-1", SQLSettingsVersion: 1, Metrics: Metrics{At: now, WorkerCPU: ptr(80.0), RunnableAgeSeconds: ptr(121.0), SQLCPU: ptr(30.0), SQLAttributedDelay: ptr(false), SQLBottleneck: ptr(false), ProviderBottleneck: ptr(false), Saturated: ptr(false), LowerTierHeadroom: ptr(false)}}
	c := Controls{Version: 1, TargetHash: t.Fingerprint(), Armed: true, Cost: CostEvidence{Profile: profile, At: now, ReceiptSHA256: strings.Repeat("b", 64), Currency: "USD", Hours: 730, Gross: true, FreeProvider: true, ProviderEligible: ptr(true), ProviderMeterKnown: true, Components: map[string]int64{}, ProfileDeltas: map[string]map[string]int64{}}}
	for _, k := range CostComponents {
		c.Cost.Components[k] = 0
	}
	c.Cost.Components["sqlCompute"] = 133_370_000
	for _, tier := range tiers {
		for workers := 1; workers <= 2; workers++ {
			p := Profile{workers, tier}
			delta := map[string]int64{}
			for _, k := range CostComponents {
				delta[k] = 0
			}
			c.Cost.ProfileDeltas[p.Key()] = delta
			c.Qualifications = append(c.Qualifications, Qualification{Profile: p, TargetFingerprint: t.Fingerprint(), SourceRevision: t.SourceRevision, ReceiptSHA256: strings.Repeat("c", 64), QualifiedAt: now.Add(-time.Hour), ExpiresAt: now.Add(30 * 24 * time.Hour), MaxConnections: 200, ConnectionBudgetOK: true, LowerHeadroomTested: true})
		}
	}
	return t, o, c
}
func fresh(o Observation, c Controls, at time.Time) (Observation, Controls) {
	o.At = at
	o.Metrics.At = at
	c.Cost.At = at
	return o, c
}

func TestWorkerHysteresisStrictBoundaries(t *testing.T) {
	now := time.Date(2026, 10, 24, 10, 0, 0, 0, time.UTC)
	target, o, c := fixture(now)
	d, s := Evaluate(now, target, o, c, Stability{})
	if d.Action != "hold" {
		t.Fatal(d)
	}
	o, c = fresh(o, c, now.Add(5*time.Minute-time.Nanosecond))
	d, s = Evaluate(o.At, target, o, c, s)
	if d.Action != "hold" {
		t.Fatal("early scale", d)
	}
	o, c = fresh(o, c, now.Add(5*time.Minute))
	d, _ = Evaluate(o.At, target, o, c, s)
	if d.Action != "worker" || d.Desired.Workers != 2 {
		t.Fatal(d)
	}
	for _, v := range []float64{70, 69.99} {
		o.Metrics.WorkerCPU = ptr(v)
		d, _ = Evaluate(o.At, target, o, c, s)
		if d.Action != "hold" {
			t.Fatal("CPU boundary", d)
		}
	}
	o.Metrics.WorkerCPU = ptr(80.0)
	o.Metrics.RunnableAgeSeconds = ptr(120.0)
	d, _ = Evaluate(o.At, target, o, c, s)
	if d.Action != "hold" {
		t.Fatal("age boundary", d)
	}
	o.Metrics.RunnableAgeSeconds = ptr(121.0)
	for _, block := range []*bool{o.Metrics.ProviderBottleneck, o.Metrics.SQLBottleneck} {
		*block = true
		d, _ = Evaluate(o.At, target, o, c, s)
		if d.Action != "hold" {
			t.Fatal("bottleneck scale", d)
		}
		*block = false
	}
}

func TestSQLPressureCooldownAndOneTier(t *testing.T) {
	now := time.Date(2026, 10, 24, 10, 0, 0, 0, time.UTC)
	target, o, c := fixture(now)
	o.Metrics.SQLCPU = ptr(71.0)
	o.Metrics.SQLAttributedDelay = ptr(true)
	o.Metrics.SQLBottleneck = ptr(true)
	_, s := Evaluate(now, target, o, c, Stability{})
	for _, minutes := range []int{5, 10} {
		o, c = fresh(o, c, now.Add(time.Duration(minutes)*time.Minute))
		d, next := Evaluate(o.At, target, o, c, s)
		s = next
		if minutes == 5 && d.Action != "hold" {
			t.Fatal(d)
		}
		if minutes == 10 && (d.Action != "sql" || d.Desired.Tier != Medium) {
			t.Fatal(d)
		}
	}
	o, c = fresh(o, c, o.At.Add(time.Second))
	s.LastSQLResize = o.At.Add(-24*time.Hour + time.Second)
	d, _ := Evaluate(o.At, target, o, c, s)
	if d.Reason != "sql_cooldown" {
		t.Fatal(d)
	}
	s.LastSQLResize = o.At.Add(-24 * time.Hour)
	d, _ = Evaluate(o.At, target, o, c, s)
	if d.Action != "sql" || d.Desired.Tier != Medium {
		t.Fatal(d)
	}
	o.Metrics.ProviderBottleneck = ptr(true)
	d, _ = Evaluate(o.At, target, o, c, s)
	if d.Action != "hold" {
		t.Fatal(d)
	}
}

func TestSQLOverloadPreservesPressureAndRejectsInvalidNumbers(t *testing.T) {
	now := time.Date(2026, 10, 24, 10, 0, 0, 0, time.UTC)
	target, o, c := fixture(now)
	o.Metrics.SQLCPU = ptr(125.0)
	o.Metrics.SQLAttributedDelay = ptr(true)
	o.Metrics.SQLBottleneck = ptr(true)
	var s Stability
	for minutes := 0; minutes <= 10; minutes += 5 {
		o, c = fresh(o, c, now.Add(time.Duration(minutes)*time.Minute))
		d, next := Evaluate(o.At, target, o, c, s)
		s = next
		if minutes < 10 && d.Action != "hold" {
			t.Fatal("overload bypassed hysteresis", d)
		}
		if minutes == 10 && (d.Action != "sql" || d.Desired.Tier != Medium) {
			t.Fatal("SQL overload lost pressure", d)
		}
	}
	for _, value := range []float64{-1, math.NaN(), math.Inf(1), math.Inf(-1)} {
		o.Metrics.SQLCPU = ptr(value)
		if o.Metrics.Valid(o.At) {
			t.Fatal("invalid SQL CPU accepted", value)
		}
	}
}

func TestWorkerDownNeedsThirtyQuietMinutesAndNeverZero(t *testing.T) {
	now := time.Date(2026, 10, 24, 10, 0, 0, 0, time.UTC)
	target, o, c := fixture(now)
	o.Profile.Workers = 2
	c.Cost.Profile = o.Profile
	o.Metrics.WorkerCPU = ptr(34.9)
	o.Metrics.RunnableAgeSeconds = ptr(29.9)
	var s Stability
	var d Decision
	for minutes := 0; minutes <= 30; minutes += 5 {
		o, c = fresh(o, c, now.Add(time.Duration(minutes)*time.Minute))
		d, s = Evaluate(o.At, target, o, c, s)
		if minutes < 30 && d.Action != "hold" {
			t.Fatal(d)
		}
	}
	if d.Action != "worker" || d.Desired.Workers != 1 {
		t.Fatal(d)
	}
	o.Profile.Workers = 1
	c.Cost.Profile = o.Profile
	o, c = fresh(o, c, o.At.Add(5*time.Minute))
	d, _ = Evaluate(o.At, target, o, c, s)
	if d.Action != "hold" || d.Desired.Workers != 1 {
		t.Fatal(d)
	}
}

func TestFreshnessCostCompletenessBudgetAndQualification(t *testing.T) {
	now := time.Date(2026, 10, 24, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name   string
		mutate func(*Observation, *Controls)
		want   string
	}{
		{"metric stale", func(o *Observation, c *Controls) { o.Metrics.At = now.Add(-10*time.Minute - time.Nanosecond) }, "metrics_missing_stale_or_invalid"},
		{"metric unknown", func(o *Observation, c *Controls) { o.Metrics.SQLBottleneck = nil }, "metrics_missing_stale_or_invalid"},
		{"future", func(o *Observation, c *Controls) { o.Metrics.At = now.Add(31 * time.Second) }, "metrics_missing_stale_or_invalid"},
		{"cost stale", func(o *Observation, c *Controls) { c.Cost.At = now.Add(-48*time.Hour - time.Nanosecond) }, "cost_missing_stale_or_incomplete"},
		{"cost missing", func(o *Observation, c *Controls) { delete(c.Cost.Components, "archiveVersions") }, "cost_missing_stale_or_incomplete"},
		{"eligibility unknown", func(o *Observation, c *Controls) { c.Cost.ProviderEligible = nil }, "cost_missing_stale_or_incomplete"},
		{"meter unknown", func(o *Observation, c *Controls) { c.Cost.ProviderMeterKnown = false }, "cost_missing_stale_or_incomplete"},
		{"wrong current cost profile", func(o *Observation, c *Controls) { c.Cost.Profile.Workers = 2 }, "cost_missing_stale_or_incomplete"},
		{"unqualified", func(o *Observation, c *Controls) { c.Qualifications = nil }, "profile_unqualified"},
		{"wrong source qualification", func(o *Observation, c *Controls) {
			for i := range c.Qualifications {
				c.Qualifications[i].SourceRevision = strings.Repeat("d", 40)
			}
		}, "profile_unqualified"},
		{"missing requested delta", func(o *Observation, c *Controls) { delete(c.Cost.ProfileDeltas[Profile{2, Launch}.Key()], "egress") }, "requested_profile_cost_missing"},
		{"over budget", func(o *Observation, c *Controls) { c.Cost.Components["sqlCompute"] = 450_000_001 }, "forecast_above_450"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target, o, c := fixture(now)
			tc.mutate(&o, &c)
			s := Stability{Profile: o.Profile, LastSample: now.Add(-5 * time.Minute), WorkerUp: now.Add(-5 * time.Minute)}
			d, _ := Evaluate(now, target, o, c, s)
			if d.Action != "hold" || d.Reason != tc.want {
				t.Fatalf("%+v", d)
			}
		})
	}
	for _, usd := range []int64{249, 250, 374, 375, 449, 450} {
		target, o, c := fixture(now)
		c.Cost.Components["sqlCompute"] = usd * 1_000_000
		c.Cost.At = now.Add(-48 * time.Hour)
		s := Stability{Profile: o.Profile, LastSample: now.Add(-5 * time.Minute), WorkerUp: now.Add(-5 * time.Minute)}
		d, _ := Evaluate(now, target, o, c, s)
		if d.Action != "worker" {
			t.Fatal("boundary should qualify", d)
		}
		want := 0
		for _, v := range []int64{250, 375, 450} {
			if usd >= v {
				want++
			}
		}
		if len(d.AlertsUSD) != want {
			t.Fatal(d)
		}
	}
	_, o, _ := fixture(now)
	o.Metrics.At = now.Add(-10 * time.Minute)
	if !o.Metrics.Valid(now) {
		t.Fatal("exact metric freshness boundary refused")
	}
}

func TestRepeatedMetricAndContradictoryQualificationCannotGrow(t *testing.T) {
	now := time.Date(2026, 10, 24, 10, 0, 0, 0, time.UTC)
	target, o, c := fixture(now)
	_, s := Evaluate(now, target, o, c, Stability{})
	o.At = now.Add(5 * time.Minute)
	d, _ := Evaluate(o.At, target, o, c, s)
	if d.Action != "hold" || d.Reason != "metrics_not_advanced" {
		t.Fatal(d)
	}
	o, c = fresh(o, c, now.Add(10*time.Minute))
	c.Qualifications = append(c.Qualifications, c.Qualifications[1])
	s = Stability{Profile: o.Profile, LastSample: o.At.Add(-5 * time.Minute), WorkerUp: o.At.Add(-5 * time.Minute)}
	d, _ = Evaluate(o.At, target, o, c, s)
	if d.Action != "hold" || d.Reason != "qualification_contradiction" {
		t.Fatal(d)
	}
}

func TestQuietWeekJerusalemDSTAndMissingInvocation(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Jerusalem")
	if err != nil {
		t.Fatal(err)
	}
	for _, end := range []time.Time{time.Date(2026, 3, 27, 3, 0, 0, 0, loc), time.Date(2026, 10, 25, 3, 0, 0, 0, loc)} {
		start := end.Add(-7 * 24 * time.Hour)
		target, o, c := fixture(start)
		o.Profile.Tier = Medium
		c.Cost.Profile = o.Profile
		o.Metrics.WorkerCPU = ptr(20.0)
		o.Metrics.RunnableAgeSeconds = ptr(0.0)
		o.Metrics.SQLCPU = ptr(19.9)
		o.Metrics.LowerTierHeadroom = ptr(true)
		var s Stability
		var d Decision
		for at := start; !at.After(end); at = at.Add(5 * time.Minute) {
			o, c = fresh(o, c, at)
			d, s = Evaluate(at, target, o, c, s)
			if at.Before(end) && d.Action != "hold" {
				t.Fatal("early quiet resize", at, d)
			}
		}
		if d.Action != "sql" || d.Desired.Tier != Launch {
			t.Fatalf("DST %s: %+v", end, d)
		}
		if downWindow(end.Add(5*time.Minute)) || downWindow(end.Add(-time.Minute)) {
			t.Fatal("down window escaped")
		}
		o, c = fresh(o, c, end.Add(11*time.Minute))
		d, s = Evaluate(o.At, target, o, c, s)
		if d.Action != "hold" || s.SQLQuiet != o.At {
			t.Fatal("missing invocation fabricated continuity", d, s)
		}
	}
}
