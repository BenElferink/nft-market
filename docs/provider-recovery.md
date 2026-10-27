# Automatic Ogmios recovery and qualification

Ordinary Ogmios crash/reconnect recovery is automatic after additive migration041.
It uses shared SQL state, a new fenced logical owner and persisted retry/backoff;
operators do not clear a lock after each failed job. A usable replacement is
returned only after network identity is proved on that same socket and a fresh
owner/token `ready` outcome commits. Missing SQL/schema/permissions, an invalid
identity or an uncommitted outcome never becomes a successful session.

This recovers logical ownership. An expired lease, a local socket close, a
successful new connection and a provider's accounting retirement are different
observations. No client-side SQL routine can prove a remote frozen/partitioned
peer disappeared. The selected project baseline remains one physical Ogmios
session across all consumers; production rollout must establish the provider's
enforced admission/revocation boundary before relying on automatic recovery.
No live provider contract, Free eligibility, RPO/RTO or capacity is established by
these source/local fixtures.

## Durable state and retry behavior

`provider_session_recovery_episodes` preserves the first abandoned owner/token,
current candidate, attempts, next eligible database time and escalation/resolution.
`provider_session_recovery_attempts` preserves each candidate's fixed outcome
categories. There is at most one unresolved episode per port. A crash during
recovery, duplicate failure callback or client restart cannot reset the episode
or its delay. If an initial handshake fails but its outcome write is denied,
the locally closed session retains its logical owner. Automatic expiry recovery
later records the predecessor; failed persistence cannot enable an untracked
empty-slot retry. New admission is atomic under the port row lock; stale outcomes and
releases cannot change a successor. Compatibility wrappers also prevent older
clients/manual confirmation from clearing an open automatic episode.

The ordinary failure delay is one/two/four seconds, increasing to a five-minute
cap. HTTP429 keeps at least the shared thirty-second cooldown. Eight attempts,
authentication or protocol failure makes escalation visible; automatic attempts
continue at most once per five minutes. Success requires the same candidate's
Shelley network-magic proof and a current usable SQL fence, not HTTP101 or a
cached verifier that would open another connection. All endpoint/key/error-body
text stays outside these tables. Unresolved history is retained; resolved history
is eligible for bounded batch32 pruning after thirty days.

Typed admission/recovery failures defer the same unfinished queue job with a
fixed durable error and a future run time, without consuming its bad-data retry
budget. Claim tokens advance so stale callbacks cannot overwrite the deferred
job. Payloads, idempotency keys, committed cursors and unfinished windows remain
unchanged. Deterministic invalid work still follows the normal exhausted-failure
policy. Possibly dispatched transactions remain pending under the original body
hash; recovery never rebuilds/re-signs or blindly replays them.

Use `provider_session_recovery_metrics()` for redacted aggregate states/attempts
and the existing `provider_admission_metrics()` for admission/cooldown pressure.
The collector can read these fixed metrics without opening a provider session.
`physicalClosureProved=false` and `billingKnown=false` mean those claims have not
been established. They do not establish a physical outage or zero cost.

After migration042, the owner console's Sources and Pipeline evidence views
expose a sanitized collector-cached recovery summary, episode states, recent
fixed outcomes and retry deadlines. An observed empty sample, stale history and
unavailable evidence remain separate. Escalation continues automatic retries;
the console cannot release sessions, reset backoff or retry a job manually.
The collector alone executes the bounded helper; the web role reads stored
observations and has no direct recovery-table or helper permission. See
[console recovery evidence](console.md#automatic-provider-recovery) for sample
limits, clocks and rollout requirements. Apply the additive042 migration and
its concurrent indexes through the normal migration procedure before deploying
the new collector. Before that, the optional recovery pane remains unavailable
while existing pipeline observations continue.

## Local crash and reconnect fixtures

`backend/internal/provider/physical_recovery_test.go` uses disposable loopback
PostgreSQL16 and a real WebSocket peer. The peer explicitly simulates an enforced
single-session limit; its behavior is not inferred from an actual provider.

* A SIGKILLed holder loses its real local peer. After natural usable/grace expiry,
  three replicas contend; exactly one reconnects, proves network identity on its
  own socket and records automatic resolution without schema-owner confirmation.
* A holder is paused after its final SQL message validation and before wire
  dispatch, then SIGSTOPped across natural expiry. Its physical socket remains
  open. The simulated provider rejects one replacement with429, and the database
  blocks a replica burst during the actual thirty-second cooldown. After
  SIGCONT, the stale call stays fenced; a restarted client recovers automatically
  after the persisted deadline. Neither test rewrites the elapsed SQL clocks.
* Separate accounting occupancy after local EOF still rejects a new upgrade.
  Physical EOF and accounting retirement remain distinct, with one rejection
  installing a shared cooldown.

Each resumed lineage checks the exact retained synthetic slot/hash/watch/coverage
and unchanged original noncanonical unsigned CBOR/body hash. No wallet/KMS signing
or ledger submission occurs. The fixed protocol proof does not advance a saved
chain cursor. Additional tests exercise failed release, concurrent reservations,
candidate death, stale outcomes, missing migration, real SQL permission denial,
wrong/missing/malformed network magic, queue deferral and ordinary final failures.

Use the pinned repository Go runtime and an isolated loopback-only PostgreSQL16
`aggro_go_ci` database. The test helpers reset only that dedicated test schema:

```sh
go -C backend test -race -count=1 -timeout=150s \
  -run '^(TestPhysicalQualification|TestAutomaticRecovery|TestCrashedProcessRecovers|TestFailedReleaseAutomatically)' ./internal/provider

go -C backend test -race -count=1 ./internal/store ./internal/queue ./internal/indexer

go -C backend test -race -count=1 \
  -run '^(TestAdmissionBeforeDispatchPreservesIntentAndDoesNotBecomePending|TestAdmissionInfrastructureFailureAfterPossibleWriteRemainsPending)$' ./internal/transactions
```

## Live rollout and exceptional recovery

Before deploying automatic recovery, establish the exact network/provider/account
and aggregate session limits, all source/qualification/target consumers, provider
capacity enforcement or revocation semantics and rejection/accounting behavior.
Require actual checkpoint continuity and freshness on the target. The one-session
baseline alone supplies none of that evidence. Billing/control-plane denial does
not prove a process or remote socket stopped. Do not start a target lineage while
an old writer/restart barrier remains unconfirmed.

Generic/UTxORPC and the Adder relay retain conservative release/confirmed-recovery
semantics. The schema-owner physical-confirmation procedure remains privileged
and refuses an open automatic Ogmios episode. It is an exceptional separately
authorized operation with exact physical observations, not the ordinary automatic
job-retry path. Runtime API/indexer/authorizer/operator/console roles cannot execute
it or mutate the episode tables directly. See
[provider admission](provider-admission.md#expired-owners-and-confirmed-recovery).

This runbook authorizes no live probes, support outreach, paid capacity, key
changes, deployment, restart, source shutdown, signing or cutover. Native provider
qualification and the separate platform/migration gates remain open.
