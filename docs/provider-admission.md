# Shared provider admission

All deployed API, fee-authorizer and indexing clients must call
`Client.ConfigureAdmission` with their shared `store.DB`. Configuration loaded
through `config.Load` requires admission; a missing database/admission binding
fails closed before provider I/O. 
## Free limits and accounting

The selected baseline is one current SQL-fenced Ogmios owner, five Kupo
requests/second and five UTxO RPC calls/stream opens per second per configured
physical port. Remote socket retirement and accounting remain unknown. The
request limit is a PostgreSQL-clock sliding one-second window, not a per-pod
counter or a wall-second bucket. URL case, HTTP/WebSocket variants, explicit
default ports and URL paths cannot multiply a host/port's budget. Credentials and
hostnames are absent from persisted port identifiers. A network disagreement for
an existing port fails closed before a second budget is created.

Anonymous reads and read-only batches can use at most three of the five request
positions in a sliding window; ingestion and fresh transaction work can use the
remaining capacity. At the default five-request limit, ingestion leaves one
foreground position and all non-ingestion work leaves one ingestion position; a
burst through a public fresh-query route cannot consume ingestion's last slot.
Each category can use at most four positions. Lowered limits can reduce usable
capacity and do not promise both classes an independent request at one request/s.
The public per-request work bound and local concurrency
limits remain additional admission layers. Read-only `/assets/batch` and
`/collections/batch` POSTs do not consume the durable-write limiter.

Ogmios JSON-RPC uses an admitted WebSocket even for unary queries. HTTP keepalive
must not leave an uncounted Ogmios connection behind. A session has an eight-second
usable deadline and a two-second reconnect quarantine. Every protocol call checks
the current SQL owner/token and usable deadline. During orderly shutdown,
transport cancellation and local physical close precede SQL release. Sources
commit a validated prefix and resume
from committed progress when their turn ends; expiry never acknowledges evidence.
The source and transaction seams preserve the byte and unknown/known-empty
contract in [chain-provider-evidence.md](chain-provider-evidence.md).

Pending session turns are globally bounded to 32, with at most eight anonymous
waiters. SQL rotates fairly between ingestion, transaction, startup, batch and
anonymous classes, FIFO within a class. A bounded wait expires with typed
backpressure. Request handlers return HTTP 429 and a bounded `Retry-After`; private
fee authorization preserves that response through the public API. No handler
replays a submit or requests another wallet signature automatically. A known
pre-dispatch capacity rejection preserves the same reviewed body and witnesses;
any error after a possible submit write remains pending under the original body
hash.

UTxO RPC `RESOURCE_EXHAUSTED` from ReadGenesis or FollowTip is propagated through
the isolated Adder bridge as a fixed category. It records a shared thirty-second
UTxO RPC cooldown and returns typed backpressure; a failed cooldown write fails
closed. The entire uncommitted native prefix is discarded, with no Ogmios outage
fallback. The worker defers this work without spending its poison-job retry budget.
The SDK HTTP/2 transport cannot replay a rejected request internally: the first
body is preserved, including empty unary bodies, and every rewind is refused.
Thus one admitted RPC cannot silently become multiple wire requests after
REFUSED_STREAM or GOAWAY. Transport failures remain distinct from provider quota.

The accepted metering basis is pinned public implementation plus bounded endpoint
checks, with deployed-version and downstream account-pipeline uncertainty retained.
The public [Demeter proxy](https://github.com/demeter-run/ext-cardano-utxorpc/blob/6ec8e2cceb8fcc17104d5e2ad2b7e1633aab6bf8/proxy/src/proxy.rs)
counts terminal requests, not each streamed block; its quota filter runs on opening.
This source evidence does not verify actual quota exhaustion, account billing,
reporting latency or forced closure of an already-open stream. Qualification flags
remain separate explicit gates; these error-handling changes do not enable them.

Provider 429 cooldown is shared. Blockfrost remains default-off, with its existing
absolute emergency expiry and durable per-minute/day budget from archived NFT-131. Admission
does not enable paid fallback, change a tier or infer that an unknown datum is
empty. A notice, authentication failure or unavailable database cannot silently
route work to a paid source.

Datum lookup preserves shared admission failures at both fallback boundaries. A
Kupo rejection, or a Koios rejection when its URL shares a configured Kupo/UTxO
RPC physical port, stops lookup before another provider call or Blockfrost budget
reservation. Capacity returns bounded HTTP 429 guidance; missing or failing
admission storage returns HTTP 503. These errors are not cached. Ordinary
not-found responses can still fall back to Koios and separately enabled, budgeted
Blockfrost; returned datum bytes must still match the requested hash.

| Backend setting | Default | Allowed range |
| --- | --- | --- |
| `PROVIDER_PLAN` | `free` | `free` or `flexible` |
| `KUPO_REQUESTS_PER_SECOND` | 5 | 1–5 on Free, 1–20 on Flexible |
| `UTXORPC_REQUESTS_PER_SECOND` | 5 | 1–5 on Free, 1–20 on Flexible |
| `PROVIDER_ADMISSION_QUEUE_WAIT_MS` | 12000 | 50–15000 |
| `PROVIDER_SESSION_HOLD_MS` | 8000 | 100–8000 |
| `PROVIDER_RECONNECT_GRACE_MS` | 2000 | 2000–5000 |

The UTxO RPC qualification port has no automatically enabled production consumer.
An explicitly selected Adder source also requires its separately qualified original
CBOR and stream-metering configuration. A conservative single active UTxO stream
turn uses the same lifecycle; its open consumes the shared request budget.

## Flexible plan (#365)

`PROVIDER_PLAN=flexible` selects Demeter's Flexible plan, which Ben enabled on
27 Nov 2026 for the Ogmios, Kupo and UTxO RPC ports: five concurrent Ogmios
connections, twenty Kupo and twenty UTxO RPC requests per second (about 1.7M per
day each), billed at $0.30 per 100k messages or requests. Free stays the default
and unchanged. Session hold, reconnect grace and queue wait are the same on both
plans.

**Ogmios.** On Flexible the port is five independent single-owner slots. Slot 0
is the port's own admission row, the one Free fences; slots 1–4 are rows keyed by
a digest of it. `operations.provider_ogmios_flexible_admit` takes the first slot
that is free in one statement. A slot is free again once its owner released or
expired and the reconnect grace (two seconds) passed, so a closing socket retires
before the slot is dialed again. There is no recovery episode, replacement budget
or five-minute escalation, so a deploy's old and new broker, and a replacement for
a crashed owner, never wait on each other beyond that grace. When all five are
held, a take polls every 250 ms within the normal queue wait; unlike Free's
waiter queue it has no work-class order or FIFO. An episode the Free routine left
open on a slot is resolved when Flexible takes or releases that slot, so Free and
Flexible clients can share the port during the switch or a rollback.

The backoff is short and shared through the port's cooldown: two seconds after a
transport or protocol failure, thirty seconds after an authentication failure or
a 429. If the provider still counts a dead owner's socket after the grace, the
next dial can be one connection too many; the provider then answers 429 and the
port cools down for thirty seconds, not hours. A caller's own cancellation is a
clean release on both plans (#364).

**Kupo and UTxO RPC.** `KUPO_REQUESTS_PER_SECOND` and
`UTXORPC_REQUESTS_PER_SECOND` accept up to 20 on Flexible; the default stays 5.
A client on `PROVIDER_PLAN=flexible` always uses
`operations.provider_request_reserve_flexible`, at any rate; it keeps the sliding
one-second windows in `operations.provider_request_windows`, with the same class
reservations relative to the limit (anonymous and batch work leave two positions,
ingestion and foreground work leave one each). The port row's shared cooldown and
counters still apply. Neither the app nor SQL enforces a daily request cap: at a
sustained 20 per second a day is about 1.73M requests, Demeter's daily figure, so
the production setting is **15 per second** for both, about 1.3M per day at most,
with headroom below the per-second limit for the boundary between our sliding
window and Demeter's own window. UTxO RPC still runs one active stream turn.
While Free and Flexible clients share a port (during the switch or a rollback)
each plan keeps its own window, so the port can briefly see up to 5 plus the
Flexible rate per second: 20 at the production setting, but 25 at a configured
20, which Demeter answers with 429 and a thirty-second cooldown. Switch every
broker and API instance in one step.

The routines are the additive `provider-flexible-plan-v1` upgrade
([baseline runbook](render-database-baseline.md#flexible-plan-admission-upgrade)).
An active broker started with `PROVIDER_PLAN=flexible` refuses to start without
it. Only the broker role admits provider sessions and requests; the API and
authorizer reach the providers through the broker and accept the same settings.
Key rotation (#214) was postponed by Ben on 27 Nov 2026 and is not a precondition.

## Expired owners and confirmed recovery

SQL expiry invalidates the previous owner's logical turn. It cannot prove that a
frozen process or partitioned host's remote socket or provider accounting closed.
The fresh PostgreSQL 18 baseline makes **Ogmios logical ownership
recovery automatic** while preserving that distinction. Bootstrap it before running
the new source; missing or denied recovery routines fail before provider I/O.

After the usable deadline and reconnect grace, the shared port row admits one
replacement candidate with a new monotonic token. Fair queue order, bounded
waiters and shared cooldown still apply. The predecessor stays in an immutable
recovery episode; candidate crashes never reset its attempts or backoff. Each
candidate must prove the configured Shelley network magic on its **own socket**,
then pass a fresh SQL ownership check and commit a token-guarded `ready` outcome
before application code receives the session. Cached identity or a second
connection cannot satisfy this proof. Unknown/malformed/wrong network identity
closes the candidate and records a protocol failure.

Failures persist fixed categories (`throttled`, `transport`, `auth`, `protocol`,
`release_failed`, `close_failed`, `abandoned`), per-candidate observations, attempt
counts and the next eligible database time. Retry delays grow from one second to
five minutes; a 429 imposes at least the shared thirty-second cooldown. At eight
attempts, or on authentication/protocol failure, the episode is visibly escalated
and remains subject to five-minute backoff plus six replacement reservations per
rolling hour and 24 per rolling 24 hours. The durable budget spans resolved episodes
and restarts, excludes the predecessor token, and is checked under the port lock
before reservation/dial. Full windows automatically defer unchanged work.
Repeated callbacks for one token
cannot spend another attempt or shorten its backoff. A new process/client resumes
that persisted schedule. No provider response body, endpoint or key is stored.

Runtime roles still cannot edit ownership/counters/tables or execute physical
termination confirmation. Fixed validated routines reconcile the logical owner;
stale check/release/outcome callbacks cannot affect its successor. During an open
episode, the compatibility wrapper refuses old Ogmios take/release and manual
confirmation paths, preventing an older worker from clearing its tombstone or
bypassing backoff. Private conservative helpers are not granted to runtime roles.

`AdmissionLease.OnExpireChecked` remains bound before upstream I/O; ordinary
shutdown closes the transport before release. An unconfirmed local close or lost
release is recorded for automatic Ogmios recovery. The broker runs Ogmios
admission on its reserved connection, so a release is not lost to a starved
shared pool ([continuous workers](continuous-worker.md#launch-limits), #334); a
release that fails for another reason, such as an unavailable database, still
opens a budget-charged episode by design. A generic/UTxORPC release that
fails while its transport is already closed is retried in the background for
about three minutes by the same process (SQL release needs only the exact owner
and token), because nothing else reconciles that row. Generic sessions keep their
conservative confirmed-termination boundary. UTxO RPC keeps it too, with one
bounded exception (below). The schema-owner-only
`provider_session_confirm_terminated` helper remains available for separately
authorized conservative recovery outside an open automatic episode, with exact
expired owner/token and reviewed physical-termination receipt. A receipt digest
alone never proves remote closure.

### UTxO RPC expiry reclaim

With the `utxorpc-expiry-reclaim-v1` forward upgrade installed, a UTxO RPC `take`
reclaims an owner whose lease expired at least **30 seconds** earlier. Under the
port row lock it writes an `automatic-expiry` row to
`operations.provider_session_recoveries` for the exact expired owner and token
(the confirmation digest is the SHA-256 of a fixed text naming the upgrade,
network, port, owner, token and expiry), clears the owner and then runs the
unchanged conservative routine, so the fair queue still picks the next owner.
That admission advances the token, so the expired owner's `check`, `release` and
frame callbacks are fenced. At most **6 reclaims per rolling hour and 24 per
rolling 24 hours** per port are allowed; past that, `take` stays refused as
before until the window frees or an operator confirms termination. Ogmios,
the conservative routine and the owner confirmation path are unchanged.

Why 30 seconds: the Adder bridge child arms a 7 second hard `os.Exit` timer at
spawn, and its parent kills and waits for it before releasing the session. The
child's sockets therefore close within 7 seconds of spawn, which is no later than
a few seconds past lease expiry even at the minimum hold, so 30 seconds past expiry
leaves a wide margin on a live host.

Residual risk: a frozen (paused VM or process) or partitioned host stops its
own timers, so its child and socket may outlive the grace, and the provider may
still count that half-open connection. A reclaim can then briefly overlap two
connections on the port. The 6/hour and 24/day ceiling bounds how often this can
happen, a provider `RESOURCE_EXHAUSTED` still imposes the shared 30 second
cooldown, and each reclaim leaves a durable receipt row. A receipt here records
expiry, not proof of remote closure. Install and rollback steps are in
[database bootstrap](render-database-baseline.md#utxo-rpc-expiry-reclaim-forward-upgrade).

Durable queue work defers typed provider admission/recovery failures by recording
a fixed `last_error` and future `run_at` on the same unfinished job. It advances
the claim token, returns only that live claim's attempt, and preserves payload,
idempotency key and checkpoint/window state. An expired/replaced claim cannot
reschedule its successor. Ordinary turn yield is still an interruption; actual
bad job data retains the normal bounded failure/dead-letter policy. None of these
paths retries an uncertain transaction submission or changes its body/hash.

Automatic logical recovery does **not** guarantee one remote physical socket
while an old host is frozen or partitioned. The accepted logical recovery boundary
requires SQL-fenced owner/stale-work rejection and the durable 6/hour and 24/day ceiling.
Provider retirement and accounting remain unknown unless independently observed;
they are not inferred from logical recovery. All consumers sharing an upstream
port must share one SQL admission scope. Local hard-cap peer fixtures remain
simulations, not evidence of provider enforcement. Install the explicit forward
upgrade before new-runtime rollout and qualify actual target freshness separately.
See
[provider-recovery.md](provider-recovery.md). No live probe, spending, paid
fallback, deployment, source shutdown or cutover is authorized by this runbook.

## Metrics and permissions

The fresh PostgreSQL 18 baseline installs port state, bounded waiter state,
owner-confirmed recovery receipts, automatic Ogmios recovery episodes/attempts
and fixed SQL routines. Its grants restrict each Render role to the operations
it needs.
The owner bootstrap installs the schema and grants together. Runtime startup
verifies the baseline identity and checksum and cannot repair grants or replay
the retired migrations. See [database bootstrap](render-database-baseline.md).

`provider_admission_metrics()` (executable by the broker role) exposes admissions/rejections, active/waiting
sessions, blocked expired holders, attempted protocol calls, attempted outgoing
and observed incoming messages, and delivered stream events. Calls, wire messages
and events are separate counters. Ogmios `nextBlock` responses and UTxO stream
emissions count observed events, independently from whether their effects commit.
Counters are durable cumulative evidence, not an invoice or a billing period.
`billingKnown` remains false: paid stream-event/message coefficients and billing
periods have not been qualified. Zero displayed usage never implies free or
unmetered events. Controller decisions must preserve
that evidence gap.

`provider_session_recovery_metrics()`
exposes aggregate open/connecting/retrying/escalated/resolved episodes and retained
attempt counts without endpoint/owner identities. `physicalClosureProved` and
`billingKnown` remain false. Unresolved episodes are preserved; resolved episodes
and their attempts are retained for thirty days and pruned in batches of at most
32 during admission calls. These are operational history counts, not lifetime
usage or a bill. SQL/storage unavailability cannot be recorded in that same
unavailable database; callers fail closed, and a later candidate reconciles the
expired owner once SQL returns. If an unfinished session's failure-outcome write
is denied, its locally closed transport does not authorize an empty-slot release:
the logical owner is retained until automatic expiry recovery can record it.

## Local verification

Use the repository Go runtime and an isolated loopback-only PostgreSQL 18 database
named `aggro_go_ci`. Integration fixtures reset their isolated schemas; never point
`TEST_DATABASE_URL` at development or production data.

```sh
go -C backend test -race -count=1 ./internal/provider ./internal/store ./internal/queue ./internal/indexer ./internal/config ./internal/api ./internal/feeauthorizer ./internal/transactions
go -C backend vet ./...
go -C backend build ./...
```

The PostgreSQL suite covers concurrent clients, sliding windows, process restart,
protected ingestion/fresh work, round-robin session turns, reconnect quarantine,
old-token rejection, a real killed/frozen helper process, failed SQL release,
unconfirmed physical shutdown, and owner/runtime role boundaries. Separate
private HTTP/API and transaction tests preserve bounded retry guidance and pending
body hashes. Local fixtures do not prove production Free enrollment, a provider's
remote timeout/accounting behavior, metering, target throughput, deployment or
activation.
