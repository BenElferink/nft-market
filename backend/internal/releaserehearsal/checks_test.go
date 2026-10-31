package releaserehearsal

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func phaseFixture() (*controller, observation) {
	now := time.Now().UTC()
	until := now.Add(time.Minute)
	usable := now.Add(7 * time.Second)
	sampled := now.Add(-10 * time.Second)
	checked := now.Add(-9 * time.Second)
	c := &controller{fixture: &fixture{baseline: cohort{12, strings.Repeat("a", 64)}, baselineID: "aggro-render-v1", watchHash: strings.Repeat("d", 64)}, peer: newPeer()}
	c.peer.active.Store(1)
	c.peer.peak.Store(1)
	c.peer.gating.Store(true)
	s := observation{cohort: c.fixture.baseline, height: 2, slot: fixtureSlot + 1, hash: mintedHash, watch: c.fixture.watchHash, quantity: "1", mintRows: 1, transactionRows: 0, apiStatus: 200, apiItems: 1, apiShapeKnown: true,
		sourceOwner: "synthetic-source-one", sourceFence: 1, sourceUntil: &until, workerReady: true, workerAt: &now, marketFinished: true,
		portOwner: "synthetic-lease-owner", portToken: "901", portUsable: &usable,
		jobs:     []jobState{{id: "job-one", queue: "chain-indexer-discover", payload: digest("fixture-payload"), key: "chain-start", maxAttempts: 8, attempts: 1, claim: 1}},
		apiReady: true, apiExact: true, apiDisarmed: true, consoleReady: true, authenticated: true, collectorActual: true, collectorSample: &sampled, collectorChecked: &checked, observerLive: true}
	return c, s
}

func failedSample(c *controller, s observation) observation {
	finished := time.Now().UTC().Add(-2 * time.Second)
	retry := finished.Add(time.Second)
	sampled := finished.Add(time.Second)
	s.recovery = recoveryState{id: "1", state: "retrying", attempts: "1", predecessor: s.portOwner, predecessorToken: s.portToken, retry: retry,
		history: []recoveryAttempt{{token: "902", started: finished.Add(-time.Millisecond), finished: &finished, outcomes: []string{"transport"}, fingerprint: digest("exact-first-attempt-row")}}}
	s.collectorRecoveryState = "retrying"
	s.collectorSample = &sampled
	c.peer.active.Store(0)
	c.peer.armed.Store(false)
	c.peer.injected.Store(1)
	return s
}

func resolvedSample(s observation) observation {
	finished := time.Now().UTC()
	s.recovery.state = "resolved"
	s.recovery.attempts = "2"
	s.recovery.resolved = &finished
	s.recovery.history = append(append([]recoveryAttempt(nil), s.recovery.history...), recoveryAttempt{token: "903", started: finished.Add(-time.Millisecond), finished: &finished, outcomes: []string{"ready"}, fingerprint: digest("exact-second-attempt-row")})
	s.sourceOwner = "synthetic-source-two"
	s.sourceFence = 2
	s.collectorRecoveryState = "resolved"
	s.collectorSample = &finished
	s.workerAt = &finished
	return s
}

func TestActualEvidencePhaseSequenceAndOneShotControls(t *testing.T) {
	c, s := phaseFixture()
	if got := c.assess("initial", s); !got.Passed || c.initial == nil {
		t.Fatal("valid native-shaped baseline rejected", got)
	}
	c.peer.active.Store(0)
	if got := c.assess("crashed", s); !got.Passed || !c.crashed || !c.peer.armed.Load() {
		t.Fatal("crash did not arm one bounded fault", got)
	}
	if got := c.assess("crashed", s); !got.Passed {
		t.Fatal("idempotent crash check changed state", got)
	}
	s = failedSample(c, s)
	if got := c.assess("failed", s); !got.Passed || c.failed == nil {
		t.Fatal("native-shaped unresolved failure/backoff rejected", got)
	}
	s = resolvedSample(s)
	if got := c.assess("restarted", s); !got.Passed || !c.restarted {
		t.Fatal("same-lineage successor rejected", got)
	}
	disconnected := time.Now().UTC().Add(-time.Second)
	c.disconnectAt = &disconnected
	c.targets = make([]backendIdentity, 4)
	c.terminated = 4
	s.disconnected = true
	if got := c.assess("sql-disconnected", s); !got.Passed {
		t.Fatal("valid connection-loss recovery rejected", got)
	}
	if got := c.assess("final", s); !got.Passed || got.NativeQualified || got.PhysicalClosureQualified || got.BillingKnown || got.CutoverAuthorized {
		t.Fatal("local evidence promoted a native gate", got)
	}
	encoded, _ := json.Marshal(c.facts(s))
	for _, private := range []string{"synthetic-source-one", "synthetic-source-two", "synthetic-lease-owner", "exact-first-attempt-row", "fixture-payload"} {
		if strings.Contains(string(encoded), private) {
			t.Fatal("raw private identity escaped receipt", private)
		}
	}
}

func TestBaselineRequiresExactIdentityEconomicsFreshnessAndLiveTurn(t *testing.T) {
	for name, mutate := range map[string]func(*controller, *observation){
		"wrong economic selector": func(_ *controller, s *observation) { s.apiExact = false }, "wrong network or activation": func(_ *controller, s *observation) { s.apiDisarmed = false },
		"changed signed orNULLrow": func(_ *controller, s *observation) { s.cohort.hash = digest("changed") }, "duplicate mint": func(_ *controller, s *observation) { s.quantity = "2" },
		"unwatched tx improperly retained": func(_ *controller, s *observation) { s.transactionRows = 1 },
		"wrong cursor hash":                func(_ *controller, s *observation) { s.hash = initialHash }, "wrong image watch": func(_ *controller, s *observation) { s.watch = digest("empty-watch") },
		"invented collector sample": func(_ *controller, s *observation) { s.collectorActual = false }, "collector lease absent": func(_ *controller, s *observation) { s.observerLive = false },
		"expired source lease": func(_ *controller, s *observation) { past := time.Now().Add(-time.Second); s.sourceUntil = &past }, "stale worker": func(_ *controller, s *observation) { past := time.Now().Add(-time.Minute); s.workerAt = &past },
		"future worker":         func(_ *controller, s *observation) { future := time.Now().Add(time.Minute); s.workerAt = &future },
		"socket already closed": func(c *controller, _ *observation) { c.peer.active.Store(0) }, "overlap exceeded": func(c *controller, _ *observation) { c.peer.peak.Store(2) },
		"gate not active":      func(c *controller, _ *observation) { c.peer.gating.Store(false) },
		"turn too near expiry": func(_ *controller, s *observation) { near := time.Now().Add(time.Second); s.portUsable = &near }, "unavailable auth": func(_ *controller, s *observation) { s.authenticated = false },
	} {
		t.Run(name, func(t *testing.T) {
			c, s := phaseFixture()
			mutate(c, &s)
			if got := c.assess("initial", s); got.Passed || c.initial != nil {
				t.Fatal("inexact baseline admitted", got)
			}
		})
	}
}

func TestCrashDoesNotInventTerminationOrPredecessorIdentity(t *testing.T) {
	for name, mutate := range map[string]func(*controller, *observation){"socketstillopen": func(c *controller, _ *observation) { c.peer.active.Store(1) }, "lostpredecessor": func(_ *controller, s *observation) { s.portOwner = "" }, "newtoken": func(_ *controller, s *observation) { s.portToken = "902" }, "newsource": func(_ *controller, s *observation) { s.sourceOwner = "another-source" }} {
		t.Run(name, func(t *testing.T) {
			c, s := phaseFixture()
			c.assess("initial", s)
			c.peer.active.Store(0)
			mutate(c, &s)
			if got := c.assess("crashed", s); got.Passed || c.peer.armed.Load() {
				t.Fatal("false crash receipt armed a fault", got)
			}
		})
	}
}

func TestFailureRequiresActualCachedUnresolvedEpisodeAndStoredBackoff(t *testing.T) {
	for name, mutate := range map[string]func(*observation){
		"wrongpredecessor": func(s *observation) { s.recovery.predecessor = "another-owner" }, "wrongtoken": func(s *observation) { s.recovery.predecessorToken = "900" },
		"shortbackoff": func(s *observation) {
			s.recovery.retry = s.recovery.history[0].finished.Add(time.Second - time.Nanosecond)
		},
		"nocachedfailure": func(s *observation) { s.collectorRecoveryState = "" }, "oldcachedfailure": func(s *observation) { past := time.Now().Add(-time.Hour); s.collectorSample = &past },
		"notransport": func(s *observation) { s.recovery.history[0].outcomes = []string{"ready"} },
	} {
		t.Run(name, func(t *testing.T) {
			c, s := phaseFixture()
			c.assess("initial", s)
			c.peer.active.Store(0)
			c.assess("crashed", s)
			s = failedSample(c, s)
			mutate(&s)
			if got := c.assess("failed", s); got.Passed || c.failed != nil {
				t.Fatal("failure/backoff evidence fabricated", got)
			}
		})
	}
}

func TestRecoveryContinuationRejectsRebasedOrDiscardedHistory(t *testing.T) {
	for name, mutate := range map[string]func(*observation){
		"new episode": func(s *observation) { s.recovery.id = "2" }, "resetattempts": func(s *observation) { s.recovery.attempts = "1" }, "deadlinechanged": func(s *observation) { s.recovery.retry = s.recovery.retry.Add(time.Nanosecond) },
		"droppedfailure": func(s *observation) { s.recovery.history = s.recovery.history[1:] }, "rewrittenfailure": func(s *observation) { s.recovery.history[0].fingerprint = digest("new") },
		"oldsource": func(s *observation) { s.sourceOwner = "synthetic-source-one" }, "oldfence": func(s *observation) { s.sourceFence = 1 }, "noresolvedcache": func(s *observation) { s.collectorRecoveryState = "retrying" },
	} {
		t.Run(name, func(t *testing.T) {
			c, s := phaseFixture()
			c.assess("initial", s)
			c.peer.active.Store(0)
			c.assess("crashed", s)
			s = failedSample(c, s)
			c.assess("failed", s)
			s = resolvedSample(s)
			mutate(&s)
			if got := c.assess("restarted", s); got.Passed || c.restarted {
				t.Fatal("replacement reset or discarded state", got)
			}
		})
	}
}

func TestOriginalJobIdentityClaimFenceAndBudgetChecks(t *testing.T) {
	old := []jobState{{id: "one", queue: "chain-indexer-discover", payload: digest("one"), key: "chain-start", maxAttempts: 8, attempts: 1, claim: 3}}
	for name, change := range map[string]func([]jobState) []jobState{
		"missing": func(_ []jobState) []jobState { return nil }, "newpayload": func(s []jobState) []jobState { s[0].payload = digest("two"); return s }, "resetfence": func(s []jobState) []jobState { s[0].claim = 2; return s },
		"changedbudget": func(s []jobState) []jobState { s[0].maxAttempts = 9; return s }, "overbudget": func(s []jobState) []jobState { s[0].attempts = 9; return s },
	} {
		t.Run(name, func(t *testing.T) {
			if originalJobsRetained(old, change(append([]jobState(nil), old...))) {
				t.Fatal("original job identity/budget changed")
			}
		})
	}
	current := append([]jobState(nil), old...)
	current[0].claim = 4
	current[0].attempts = 0
	if !originalJobsRetained(old, current) {
		t.Fatal("legitimate provider-deferred attempt refund rejected")
	}
}

func TestReadyAttemptCannotStartBeforeStoredRetryDeadline(t *testing.T) {
	c, s := phaseFixture()
	c.assess("initial", s)
	c.peer.active.Store(0)
	c.assess("crashed", s)
	s = failedSample(c, s)
	c.assess("failed", s)
	for name, mutate := range map[string]func(*recoveryState){
		"earlystartlatefinish": func(after *recoveryState) { after.history[1].started = after.retry.Add(-time.Nanosecond) },
		"finishbeforestart": func(after *recoveryState) {
			finished := after.history[1].started.Add(-time.Nanosecond)
			after.history[1].finished = &finished
		},
		"finishafterresolution": func(after *recoveryState) {
			finished := after.resolved.Add(time.Nanosecond)
			after.history[1].finished = &finished
		},
	} {
		t.Run(name, func(t *testing.T) {
			after := resolvedSample(s).recovery
			mutate(&after)
			if recoveryContinued(c.failed, after) {
				t.Fatal("impossible or premature ready attempt accepted")
			}
		})
	}
	after := resolvedSample(s).recovery
	after.history[1].started = after.retry
	if !recoveryContinued(c.failed, after) {
		t.Fatal("exact due deadline rejected or rebased")
	}
}

func TestDisarmedAPIRequiresPresentTypedFalseAndExplicitNullRelease(t *testing.T) {
	good := `{"network":"mainnet","networkMagic":764824073,"tradingAvailable":false,"release":null}`
	if !disarmedAPIConfig([]byte(good)) {
		t.Fatal("explicit disarmed config rejected")
	}
	for name, change := range map[string]func(map[string]json.RawMessage){
		"missingtrading": func(m map[string]json.RawMessage) { delete(m, "tradingAvailable") }, "nulltrading": func(m map[string]json.RawMessage) { m["tradingAvailable"] = json.RawMessage(`null`) },
		"truetrading": func(m map[string]json.RawMessage) { m["tradingAvailable"] = json.RawMessage(`true`) }, "wrongtypetrading": func(m map[string]json.RawMessage) { m["tradingAvailable"] = json.RawMessage(`"false"`) },
		"missingrelease": func(m map[string]json.RawMessage) { delete(m, "release") }, "objectrelease": func(m map[string]json.RawMessage) { m["release"] = json.RawMessage(`{}`) }, "stringrelease": func(m map[string]json.RawMessage) { m["release"] = json.RawMessage(`"null"`) },
	} {
		t.Run(name, func(t *testing.T) {
			var m map[string]json.RawMessage
			json.Unmarshal([]byte(good), &m)
			change(m)
			raw, _ := json.Marshal(m)
			if disarmedAPIConfig(raw) {
				t.Fatal("unknown/active release config became disarmed proof")
			}
		})
	}
}

func TestRecoveryNonQualificationFieldsRequireExplicitTypedFalse(t *testing.T) {
	good := `{"episodes":[],"physicalClosureProved":false,"billingKnown":false}`
	if _, _, ok := safeRecoveryProjection(json.RawMessage(good), nil); !ok {
		t.Fatal("explicit nonqualification projection rejected")
	}
	for _, field := range []string{"physicalClosureProved", "billingKnown"} {
		for _, value := range []string{"missing", "null", "true", `"false"`} {
			t.Run(field+"/"+value, func(t *testing.T) {
				var m map[string]json.RawMessage
				json.Unmarshal([]byte(good), &m)
				if value == "missing" {
					delete(m, field)
				} else {
					m[field] = json.RawMessage(value)
				}
				raw, _ := json.Marshal(m)
				if _, _, ok := safeRecoveryProjection(raw, nil); ok {
					t.Fatal("unknown or qualified value became explicit false evidence")
				}
			})
		}
	}
}
