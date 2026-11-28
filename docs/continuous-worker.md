# Continuous chain and market worker

`backend broker` runs both indexers continuously alongside the private typed
provider service, including when the API has no visitors. Separate chain and
market engines share the broker SQL workload pool and durable provider admission.
The public API and authorizer call named operations over private mutual TLS;
only the broker owns provider credentials. See [private broker](private-chain-broker.md).

## Launch limits

The broker workload pool is bounded to four connections, plus one reserved
connection (`DB.LeasePool`, a one-connection pool built from the same
configuration) used for source-lease renewal and release and for Ogmios
session admission (take, check, release, cancel, outcome and the per-call
Ogmios metric and cooldown). Neither waits for a free shared-pool connection
when pipeline transactions hold all four. Ogmios admission moved there after
#334: on 26 Nov, slow history commits held the shared pool, the 2 s Ogmios
ownership check timed out, and each fenced session opened a recovery episode
that spent the replacement budget until every Ogmios take was refused. Kupo,
UTxO RPC and stream-frame admission stay on the shared pool because they are
high-rate. Ogmios statements are short single-row autocommit statements, but
they are frequent: each waiting caller polls `take` every 100-250 ms, and each
Ogmios protocol call adds an ownership check and a metric write. Renewal queues
behind them; at normal millisecond latency that costs nothing, but if these
statements slow to around a second each, renewal can exceed its 10 s attempt
and retries within its 40 s budget. A statement canceled by its 2 s client
bound makes pgx discard the reserved connection, and the next statement
redials it (at a two-revision overlap that redial counts against the
zero-headroom login cap). The reserved connection keeps its
`application_name=aggro:worker-lease` for both uses. Startup logs `database reserved connection ready` with
`uses=source-lease,ogmios-admission` when the connection exists. Two overlapping revisions use 2 x (4 + 1) = ten
connections, exactly the broker login cap of ten. We accept zero headroom at a
two-revision overlap: any extra broker-login session during an overlap is
refused with 53300, and raising the cap to 12 is a later operator option. The
lease connection sets `lock_timeout=5s` and `statement_timeout=8s` (below the
10 s renewal attempt timeout) and `application_name=aggro:worker-lease`.
Runtime memory/process limits and native capacity acceptance are defined in
[Render operations](render-runtime.md).
A Go soft memory limit is not a container memory limit.

Chain discovery, policy, asset and market dispatch have one worker each. Market
items get half the shared pool, at least one (two of four connections,
`continuousItemWorkers`, #388): item jobs are mostly provider-bound and hold at
most one shared connection at a time plus their claim renewal, so a second
worker overlaps provider latency and keeps one slow settlement item from
blocking the cheap ones behind it, while the other half stays free for the
single-worker chain and dispatch queues. The overlap is partial in history
mode: item reads pass the per-engine history proof gate one at a time, and
busier item SQL makes the history prefetch skip more often (`pool_busy`), so
watch `history_behind_tip` and `sqlPool.waits` after a scale change. Two item
transactions can deadlock on collection or volume rows they lock in event
order; PostgreSQL aborts one (40P01, or 40001 for a serialization failure), and
the worker returns that job to its queue without spending an attempt and
retries it after 250 ms. The second process can increase projection capacity without opening
a second authoritative chain stream. Request services and workers share the
provider quotas described in [chain provider evidence](chain-provider-evidence.md).
Replica count never increases the selected Free allowances.

Quiet queues back off from 100 ms to two seconds; completed work resets the
delay. Root kicks continue every minute. Neither live ingestion nor projection
recovery depends on HTTP traffic. Expected provider turn expiry returns
interrupted work immediately without recording a data failure or consuming a
retry. The source reconnects from the committed checkpoint.

Typed provider admission/recovery failures defer the same unfinished job with a
fixed durable error and future run time. Its claim token advances and its
bad-data retry attempt is returned; deterministic job failures retain the normal
bounded failure policy. A queue disposition write (abandon, provider deferral,
datum reschedule or failure record) that fails transiently (its own 5 s timeout,
a saturated or broken connection, lock timeout 55P03 or statement timeout 57014)
is logged as `queue disposition failed; claim will expire` and the worker loop
continues: the claim is fenced by `locked_until`, so the job is reclaimed after
its visibility lapses. A transient claim-renewal error likewise only ends that
attempt. Non-transient disposition errors still stop the supervised worker. The fresh baseline supports automatic Ogmios logical session
recovery with persisted backoff and same-socket network proof. See
[provider recovery](provider-recovery.md) for its separate live admission gate.

When private evidence archiving is explicitly enabled, both engines receive the
same verified reader and one additional supervised maintenance loop delivers the
durable outbox. Its work is bounded to 30 seconds, with a five-second normal
cadence. Object/verification failures record a fixed safe metric and back off
from one to 30 seconds while indexing continues; SQL persistence or recording
failure stops the supervised worker. Raw object errors never enter these logs.
Archive access is default off, and eviction retains its separate qualification
and activation gates.

Only indexing and explicitly supported historical operator commands open the
archive client. The API and authorizer do not acquire archive credentials or hydration
write permissions from shared environment variables. Their live/unspent/pending
dependencies must remain pinned hot in SQL. Enabling eviction therefore requires
verified consumer/pin coverage, not just a configured reader constructor.

## Ownership and recovery

The fresh PG18 baseline includes `operations.worker_leases` and private
`operations.worker_processes` snapshots. The broker never installs a schema on
startup; baseline identity and restricted-role admission must pass first.

Every process receives a cryptographically random identity. Exactly one holds
`chain-source:<network>` for one minute, renewing every ten seconds. This lease
owns all discovery-queue work, including root cursor scheduling and historical
metadata repair. Standby processes can still claim catalog and market jobs.

Claim heartbeats (`Queue.Renew`) still use the shared pool. Their failures
under a held `indexer_jobs` row lock are lock waits, which a reserved
connection would not remove.

A renewal that reports the lease gone, owned by another process, on a different
fence or past its deadline (`ErrWorkerLeaseLost`) cancels both pipelines
immediately. Any other renewal error (attempt timeout, pool or network failure,
lock timeout) is retried with 1 s, 2 s, 4 s... backoff, and cancels only once 40
seconds (TTL minus two renewal intervals) have passed since the start of the last
successful renewal attempt (initially, just before lease acquisition); success
resets that budget. The attempt timeout may not exceed the renewal interval. This is safe because every protected commit
ends in a locking assertion of owner, fence and deadline, so work continued
during retries cannot commit after the lease is lost; the worst case is wasted
work.

Every protected queue commit checks the source lease without locking before
writing, then locks and rechecks owner, fence and deadline (database wall clock)
as the final statement before commit. The job row is likewise locked only by
the final completion update (an earlier read is lock-free), so claim renewal
and takeover never wait on the commit body. The lock order is job row, then
lease row, including source-claim recovery, which also bounds its waits with a
20 s lock timeout and fails closed.
Per-job claim tokens and deadlines remain mandatory
for every queue. The lease row survives release so old fences cannot be reused.
Taking over the source also advances tokens on interrupted discovery claims;
the old process cannot renew, fail or commit those claims. Finished checkpoints,
ledger effects, queued successors and signed resync completion retain their
existing transaction boundaries.

Alert on the `commit_ms` metric. Warn when p95 `commit_ms` exceeds 8000 ms for
15 minutes. Page on any `commit_ms` above 60000 ms or repeated
`error_class=context`. The hard bound is the 180 s discover claim visibility
(`queue.go`); a commit that outlives it loses its claim.

SIGTERM cancels both pipelines, stops new claims, interrupts network work and
drains started engines before their resources close. Interrupted claims return
without consuming a retry; already committed work remains committed. Startup,
queue, unrecoverable lease-renewal or non-retryable archive/metrics SQL failure (permission, missing relation, constraint, syntax) cancels both pipelines. A timed-out or otherwise transient metrics snapshot, archive pass or archive failure-metric write is logged and retried (archive with 1-30 s backoff) and never stops the process; a stale snapshot already marks it not ready. The
Render worker drain is bounded to 30 seconds within the broker supervisor's
35-second bound; timeout is reported as a failure.
A managed process restart opens the persisted checkpoint; it never installs an
uncommitted received point. After a hard crash, a replacement waits for the
source lease deadline, then recovers source claims immediately. An unreleased
Ogmios session fails closed until confirmed termination/recovery: SQL expiry
alone cannot prove that a frozen old process closed its physical socket.
Source-lease replacement never bypasses that admission gate. Ordinary projection
claims retain their existing visibility/recovery rules.

## Private capacity snapshots

Every 15 seconds the process writes schema version 1 to
`worker_processes.metrics` and structured logs. Snapshot rows are keyed by
process identity and contain:

- Chain/market startup readiness and current source owner, fence and lease
  deadline. Overall `ready` requires both initialized pipelines and a live
  source lease; it does not assert that historical indexing is caught up.
- Process user plus system CPU percentage relative to one CPU. The first sample
  is unknown. Go heap/system allocation bytes and current/maximum SQL connections
  are separate measurements; Go allocation bytes are not resident memory.
- Per-queue runnable count and oldest runnable age, plus delayed, leased,
  exhausted and dormant counts. Runnable uses the same admission rules as
  claiming. Age starts at `run_at`; delayed, currently leased and accepted
  unavailable datum jobs do not produce runnable age. Revealed datum evidence
  wakes the matching jobs normally.
- Archive enablement/health, fixed failure count and last successful maintenance
  time. An archive outage is visible separately from ingestion readiness.
- Optional `historyCursor` (`height`, `slot`, `updatedAt`): the durable
  `chain_history_cursor` row, read once per snapshot, so every process reports
  committed progress whichever one owns the source lease. Absent without
  history ingestion or before the first commit. Optional `lastPull`
  (`stopReason`, `blocks`, `totalMs`, `finishedAt`): the most recent discovery
  pull seen by this process, cached in memory, so only the source-lease owner
  reports it and it resets on restart. Both are additive; the schema version
  stays 1.
- `sqlPool` (`acquired`, `waits`, `waitMs`): connections checked out at the
  snapshot, and acquires since the previous snapshot that found no idle
  connection (waiting for a release or for a new connection to be dialed),
  with their total wait. `sqlConnections` counts open connections, idle
  included, so it cannot show saturation; sustained `waits` with `acquired` at
  the maximum can. A snapshot that is not written keeps its job counts for the
  next one.
- `jobs`: one row per queue and work kind with the attempts since the previous
  snapshot by outcome (`done`, `failed`, `deferred`, `abandoned`,
  `rescheduled`) and their `totalMs`/`maxMs`, measured from claim to
  disposition. `totalMs` divided by attempts is the per-job cost that bounds a
  worker's throughput. Unknown kinds are reported as `other`.
- `marketFreshness`: `coveredSlot`/`coveredAt` (the history covered slot),
  `newestActivityAt`, `newestSaleAt`, `historyLagSeconds` (tip slot minus
  covered slot) and `activityLagSeconds` (tip time minus the newest activity).
  With history ingestion the market reads only retained history, so
  `historyLagSeconds` bounds how stale every sale, listing and offer is.
  Unknown values are null.

When a snapshot misses a freshness target, the process also logs
`market freshness behind` (warn, at most every five minutes) with `missed`
naming each one: `history_behind_tip` (history lag over an hour) and
`market_items_behind` (oldest runnable `market-indexer-item` job over an
hour), plus the lag, oldest age and runnable count. Alert on that line.

Stopped processes clear readiness when SQL is available. A hard crash can leave
a snapshot behind, so consumers must verify freshness and compare source fence
information with the current lease. Reject missing/stale CPU, SQL or provider
evidence rather than treating it as zero pressure. Aggregate queues once per
database, not once per process. Combine queue age and CPU with the shared
provider-admission/SQL bottleneck evidence before changing capacity; snapshots
alone never authorize cloud changes. Snapshot cleanup trims operational process
identities older than 24 hours in bounded batches; it never deletes searchable
indexing evidence.

## Local verification

The focused tests use the existing dedicated loopback `aggro_go_ci` database
guard and disposable provider fixtures. They cover fenced replacement and
expiry, callback rollback, interrupted claims, dormant/runnable classification,
pipeline failure/drain and an actual SIGTERM subprocess. A two-process fixture
checks zero-visitor progress, single-connection admission and source handoff
against original persisted evidence. Run the relevant packages with `-race` and
`TEST_DATABASE_URL` pointing only to that disposable fixture database.

Local fixtures do not qualify production throughput, a complete chain replay,
the target Render allocation or a live provider. Deployment, production data,
paid enrollment, signing and trading activation retain their separate gates.
