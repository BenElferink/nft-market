# Automatic Ogmios recovery and qualification

Ordinary Ogmios crash/reconnect recovery is automatic on the fresh PostgreSQL 18
baseline.
It uses shared SQL state, a new fenced logical owner and persisted retry/backoff;
operators do not clear a lock after each failed job. A usable replacement is
returned only after network identity is proved on that same socket and a fresh
owner/token `ready` outcome commits. Missing SQL/schema/permissions, an invalid
identity or an uncommitted outcome never becomes a successful session.

This recovers logical ownership. An expired lease, a local socket close, a
successful new connection and a provider's accounting retirement are different
observations. No client-side SQL routine can prove a remote frozen/partitioned
peer disappeared. The accepted recovery criterion is one SQL-fenced owner across
all consumers with durable 6/hour and 24/day replacement limits and automatic
deferral. This does not establish a one-physical-socket provider guarantee; remote
retirement and accounting remain unknown.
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

Cancellation before an Ogmios dial begins releases an ordinary reservation
without inventing a transport failure. A dial starts only after its cleanup is
bound atomically to a still-usable lease. Once dialing begins, uncertain closure,
a deadline and any recovery candidate retain conservative recovery tracking; an
ordinary caller cancellation is a clean release (see below). A replacement already
reserved for an open episode remains charged even if canceled before dialing;
SQL records that candidate as abandoned. Cancellation or lease loss during the
same-socket identity proof remains a transient failure, while a rejected or
invalid identity still escalates as a protocol failure.

Native startup and candidate-stability proofs allow the configured SQL queue wait
plus one session hold (20 seconds by default, at most 23 seconds). The granted
session still bounds dialing and proof together to at most eight seconds, and a
shorter caller deadline wins. Waiting for another owner must not consume the
new owner's entire proof budget. Without SQL admission, the existing total
eight-second request bound remains.

Failed connection attempts emit a `provider connection failed` diagnostic with
fixed phase/category, work class, SQL lease token, HTTP status, upgrade result and
local timings. `remaining_at_dial_ms` records the effective context budget before
dialing; `before_dial_ms` includes SQL and local waiting. `total_ms` includes
bounded cleanup. No raw error, endpoint, key, header or response body is logged.
Match the token to the recovery attempt to distinguish a dial failure from a
post-upgrade ownership or identity-proof failure.

A caller that cancels its own ordinary (non-recovery) Ogmios turn before it is
established, during the dial or the ownership check, records no failure outcome:
the transport is closed locally first and the turn is released like an
established session, so it opens no episode and spends no replacement
reservation. This covers broker shutdown, a discarded pull and an API client
dropping a relayed request. A failed local close still records `close_failed`.
A caller deadline is not cancellation: a handshake that runs out of time, a
refused upgrade and every recovery candidate keep their outcomes. Before this
rule, such cancellations filled the 24-hour budget and stalled ingestion (#364).

The ordinary failure delay is one/two/four seconds, increasing to a five-minute
cap. HTTP429 keeps at least the shared thirty-second cooldown. Eight attempts,
authentication or protocol failure makes escalation visible; automatic attempts
remain subject to the five-minute backoff and a durable ceiling of six
replacement reservations per rolling hour and 24 per rolling 24 hours. These limits
span resolved episodes and process restarts; only the initial predecessor token
is excluded. Admission defers before reservation/dial when either window is full.
Success requires the same candidate's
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
These fixed metrics do not open a provider session.
`physicalClosureProved=false` and `billingKnown=false` mean those claims have not
been established. They do not establish a physical outage or zero cost.

The owner bootstrap installs these functions and indexes with the fresh baseline;
runtime admission verifies its identity and checksum at startup.

## Local crash and reconnect fixtures

`backend/internal/provider/physical_recovery_test.go` uses disposable loopback
PostgreSQL18 and a real WebSocket peer. The peer explicitly simulates an enforced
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
candidate death, stale outcomes, missing schema objects, real SQL permission denial,
wrong/missing/malformed network magic, queue deferral and ordinary final failures.

Use the pinned repository Go runtime and an isolated loopback-only PostgreSQL18
`aggro_go_ci` database. The test helpers reset only that dedicated test schema:

```sh
go -C backend test -race -count=1 -timeout=150s \
  -run '^(TestPhysicalQualification|TestAutomaticRecovery|TestCrashedProcessRecovers|TestFailedReleaseAutomatically)' ./internal/provider

go -C backend test -race -count=1 ./internal/store ./internal/queue ./internal/indexer

go -C backend test -race -count=1 \
  -run '^(TestAdmissionBeforeDispatchPreservesIntentAndDoesNotBecomePending|TestAdmissionInfrastructureFailureAfterPossibleWriteRemainsPending)$' ./internal/transactions
```

## Live rollout and exceptional recovery

The accepted Ogmios recovery boundary is one SQL-fenced owner, rejection of stale
work, and a durable replacement ceiling of six/hour and 24/day with automatic
deferral. All source/qualification/target consumers of the same physical port
must share its admission store. Native qualification must demonstrate these
logical fences and the installed forward upgrade; checkpoint continuity and
actual freshness remain separate target evidence.

Remote socket retirement, provider accounting delay and cost remain unknown
unless independently observed. A successful replacement, local close, SQL expiry
or billing/control-plane denial does not prove remote retirement. Those unknowns
must remain explicit; they are not prerequisites for claiming this narrower
logical recovery criterion, nor may its success turn physical/accounting flags
true. Do not start a target lineage while an old writer/restart barrier remains
unconfirmed. Install the [explicit forward upgrade](render-database-baseline.md#explicit-provider-recovery-forward-upgrade)
before new-runtime rollout.

Generic sessions retain conservative release/confirmed-recovery semantics.
UTxORPC and the Adder relay do too, except for the bounded
[expiry reclaim](provider-admission.md#utxo-rpc-expiry-reclaim): with
`utxorpc-expiry-reclaim-v1` installed, a take reclaims an owner 30 seconds past
lease expiry, records an `automatic-expiry` receipt and is capped at 6 per hour
and 24 per day per port. The schema-owner physical-confirmation procedure remains privileged
and refuses an open automatic Ogmios episode. It is an exceptional separately
authorized operation with exact physical observations, not the ordinary automatic
job-retry path. Runtime API/indexer/authorizer/operator roles cannot execute
it or mutate the episode tables directly. See
[provider admission](provider-admission.md#expired-owners-and-confirmed-recovery).

This runbook authorizes no live probes, support outreach, paid capacity, key
changes, deployment, restart, source shutdown, signing or cutover. Native provider
qualification and the separate platform/bootstrap gates remain open.

## Offline qualification preparation

The retained planner below describes the stronger physical-retirement/accounting
experiment. Its unknown fields and strict gates remain unchanged. It does not
replace the narrower approved SQL-fence/replacement-budget acceptance above;
passing that acceptance must not fabricate this planner's missing evidence.


[`plan-provider-qualification.py`](../scripts/plan-provider-qualification.py)
prepares a review packet and assesses supplied receipts for the selected mainnet
Ogmios one-session baseline. It has no network, credential or execution mode and
does not resolve references or read other evidence files. Preparing this packet
does not require a paid provider account. The actual provider trial still requires
separate exact-target authority, current account/consumer evidence and independent
native review. Existing `chain-check` and loopback fixtures do not supply that trial's physical/admission/accounting evidence.

```sh
python3 -B scripts/plan-provider-qualification.py \
  --input /absolute/private/provider-input.json \
  --input-sha256 EXACT_RAW_INPUT_SHA256 \
  --out /absolute/private/provider-review.json
```

The input is at most 256 KiB, strict UTF-8 JSON: duplicate keys, floats, nonfinite
numbers and unknown fields are refused. Integers exclude booleans. UTC timestamps
use `YYYY-MM-DDTHH:MM:SS[.1-to-9-digits]Z` and exact integer nanoseconds. The CLI uses
the current UTC clock; there is no clock override. Paths must be absolute, without
`..` or any symlink component. Inputs must be regular files. Output is exclusive,
mode0600, at most512 KiB, and file/directory synchronized. Existing output is never
overwritten; a failed write may leave a partial file requiring operator review.
Diagnostics omit supplied paths, values and raw errors. Use a private parent
directory. No endpoint, URL, credential, environment, command or arbitrary prose
field is accepted.

The top-level object has exactly `schemaVersion: 2`,
`kind: ProviderQualificationPreparation`, `plan` and `receipts`. Every nullable
field must still be present; `null` means unknown, not zero or absent evidence.
The focused test's `fixture()` is a complete **synthetic** example, not a native
receipt or selected execution plan.

| Plan section | Exact fields and meaning |
| --- | --- |
| Review period | `preparedAt`, `reviewExpiresAt`; preparation cannot be future-dated, expired, or valid for more than24h. This is evidence-review lifetime, not execution approval. |
| `target` | `provider: ogmios`, `network: cardano-mainnet`, `networkMagic: 764824073`, `accountRef`, `portRef`, nullable `admissionScopeRef`. |
| `release` | Nullable immutable `sourceCommit` (40 lowercase hex), `runtimeInputSHA256`, `baselineSHA256` (64 lowercase hex), and `baselineIdentity` (`aggro-render-v1`). These are supplied bindings, not publication/deployment proof. |
| `inventory` | Nullable `complete`, `observedAt`, `evidenceSHA256`; `consumers` has at most16 entries. Each has `ref`, `role` (`source`, `qualification`, `target`, `other`), `state` (`active`, `stopped`, `planned`, `unknown`), matching `accountRef`/`portRef`, nullable `admissionScopeRef`, `observedAt`, `evidenceSHA256`. Account for the source and exactly one proposed qualification consumer. A stopped consumer does not imply upstream retirement. Unknown consumers/scopes, incomplete inventory or independent SQL stores block preparation; the same account requires one shared admission scope. |
| `contract` | Nullable `evidenceSHA256`, `observedAt`, `validThrough`, `freeEligible`, `maximumAccountSessions` (only1), `admissionEnforced`, `revocationAvailable`, `accountingRetirementBoundSeconds` (0–86400). Keep provider contract references separate from observations. Unknown or false entitlement/enforcement remains a blocker. A reference/hash does not authenticate terms or entitlement. |
| `bounds` | Nullable `maximumAttempts` (1–16 across all phases/retries), `maximumConcurrentDials` (only1), `maximumTrialSeconds` (1–900 including cleanup), `cleanupSeconds` (1–120), `sessionHoldMilliseconds` (100–8000), `reconnectGraceMilliseconds` (2000–5000), `throttleCooldownSeconds` (30–300). These are proposed preparation ceilings, not authorization or measured recovery SLOs. One dial at a time does not prove one remote physical session. |
| `phases` | Exactly ordered `identity`, `crash-recovery`, `frozen-holder`, `partitioned-holder`, `accounting-retirement`, each with nullable `maximumAttempts`, `maximumSeconds`. Attempt minima are1/2/3/3/3. Phase times exclude cleanup; their sum plus cleanup must fit the trial. Known partial bounds already count against the aggregate caps; unknowns never count as zero. Crash/frozen/partition phases must allow natural hold+grace; frozen/partition/accounting also reserve the proposed cooldown. These are minimum proposal windows, not a promise that an actual provider recovers within them. |
| `cleanup` | Nullable `ownerRef`; fixed `scope: owned-local-processes-and-sockets-only`. No source/provider account mutation or deletion is implied. |
| `authorization` | Nullable `approvalRef`, `evidenceSHA256`, `approvedAt`, `expiresAt`. Missing, expired or future-reported approval is a blocker. Even a complete supplied approval is unverified and cannot authorize itself. |

Opaque references have fixed prefixes (`account`, `port`, `scope`, `consumer`,
`operator`, `approval`, `receipt`, `holder`, `clock`) followed by `-` and32 lowercase
hex digits. Use nonsensitive identifiers/digests; never put a key into a reference
or digest field. Different host paths or independent SQL databases cannot be
declared coordinated merely by sharing a provider/account name.

### Imported observations

`receipts` has nullable `complete` and an `observations` array of at most64 rows.
Each row has exactly `ref`, `planSHA256`, `accountRef`, `portRef`,
`admissionScopeRef`, `runtimeInputSHA256`, `baselineIdentity`, `baselineSHA256`, `phase`, `attempt`,
`kind`, `holderRef`, `clockRef`, `startedAt`, `finishedAt`, `observedAt`,
`evidenceSHA256`, `claimedOrigin` (`imported` or `native`), and `data`.
`planSHA256` is SHA256 of the plan serialized with Python `json.dumps` options
`sort_keys=True, separators=(',', ':'), allow_nan=False`, UTF-8, without newline.
Identity/release/plan mismatches are refused. A receipt never changes its original
clock/time when this review is generated.

The baseline binding comes from the installed `identity` and `sha256` in
`operations.database_identity`, reviewed against the source release's
[fresh baseline contract](render-database-baseline.md). Its SHA-256 covers the
ordered `schema.sql` and `grants.sql` filenames, each followed by a zero byte and
the exact file contents, as implemented by `baseline.checksum`. It is not a hash
of a retired migration or of a local qualification report. The planner only
compares supplied bindings; it never queries SQL or authenticates that receipt.
Both fields remain null when unknown and block readiness. Every observation must
match the plan's baseline identity and checksum. Schema 1 packets and the removed
`migration041SHA256` field are refused; importing them as fresh-baseline evidence
would misstate what was tested.

| Kind | Exact `data` fields; nullable facts remain unknown |
| --- | --- |
| `connection-attempt` | `result`: `accepted`, `capacity-rejected`, `rate-limited`, `auth-denied`, or `unavailable`. Every actual dial, including automatic retries, needs its own unique phase/attempt row. Other observations reference that attempt without recounting it. |
| `logical-expiry` | Nullable boolean `expired`; this is a supplied logical observation. |
| `local-eof` | Nullable boolean `eofObserved`; local EOF supplies no remote closure/accounting proof. |
| `replacement-ready` | Nullable `sameSocketProof`, `networkMagic` (only764824073), `currentSQLFence`; HTTP101 or a cached/different socket cannot substitute. |
| `provider-admission` | Nullable `enforcedAccountLimit` (only1), `capacityRejectionReported`; a claimed capacity rejection must reference a `capacity-rejected` attempt. Generic429 alone cannot supply it. |
| `provider-revocation` | Nullable boolean `acknowledged`; keep the exact holder reference. |
| `accounting-retirement` | Nullable boolean `retired`; SQL expiry, local close or successful replacement does not substitute. |
| `cleanup` | Nullable booleans `processStopped`, `localSocketClosed` for the exact owned holder. This is local cleanup reporting, never provider retirement or physical erasure. |

The assessor checks original same-clock brackets (`startedAt` ≤ `finishedAt` ≤
`observedAt`), proposed attempt/time/cleanup caps, serial phases/dials and the
shared cooldown. A linked observation is a post-dial bracket: when its clock is
comparable, it must start at or after its own connection attempt finishes. Local
cleanup must start after all observations/activities for that exact owned holder,
including readiness, not merely after its dial. These checks still reject known
same-clock inversions when another linked observation uses an independent clock.
Unknown linked/cleanup ordering is an explicit gap and does not report complete
owned cleanup. A `holderRef` identifies the exact owned holder/session incarnation.

Cooldown applies to the complete phase/attempt-ordered connection stream, for
both capacity rejection and rate limiting; starting a new phase cannot reset it.
Every later comparable-clock dial must respect the original rejection's deadline,
even if an intervening dial uses an independent clock. The assessor compares
ordering only within one supplied `clockRef`; it never aligns independent clocks.
Different clocks yield an unknown aggregate duration and explicit gaps; their
intervals are never spliced into a synthetic global timer. The largest known
same-clock span remains a lower bound. These are observation brackets, not an
invitation to substitute provider/SQL timestamps for the observer's clock. Keep
independent upstream clocks in their original evidence, referenced by hash.
Missing attempts, stale/future observations, partial cleanup or unavailable
facts remain acceptance gaps. Cleanup is checked for every observed owned holder;
one successful cleanup cannot cover another holder or phase. A frozen-holder
receipt cannot cover the separate partitioned-holder phase.

The output includes the original plan/observations, raw input hash, canonical plan
hash, `preparationGaps`, `preExecutionBlockers`, typed receipt counts and
`acceptanceGaps`. `readyForReview` means only that the supplied preparation fields
are complete/current; measured trial results are not required to prepare a
proposal. Every packet retains external approval/native verification blockers.
`source` is always `imported`; authenticity, verified approval, execution,
physical/accounting proof, native/profile qualification, source mutation and
cutover flags stay false—even if all receipts claim native origin and contain
hashes. No field closes NFT203, changes recovery policy or extends the retained
SQL stage/USD35/RETAIN/consumed-clone authority.

Focused offline verification:

```sh
python3 -B -m unittest discover -s scripts -p test_plan_provider_qualification.py -v
```
