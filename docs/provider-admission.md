# Shared provider admission

All deployed API, fee-authorizer and indexing clients must call
`Client.ConfigureAdmission` with their shared `store.DB`. Configuration loaded
through `config.Load` requires admission; a missing database/admission binding
fails closed before provider I/O. The console collector uses redacted SQL metrics
and opens no independent Ogmios connection. Its live tip is explicitly unavailable
until an admitted worker observation is supplied; no old successful tip is reused.

## Free limits and accounting

The selected baseline is one Ogmios connection, five Kupo requests/second and
five UTxO RPC calls/stream opens per second per configured physical port. The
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
the current SQL owner/token and usable deadline. Transport cancellation and
physical close precede SQL release. Sources commit a validated prefix and resume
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

Provider 429 cooldown is shared. Blockfrost remains default-off, with its existing
absolute emergency expiry and durable per-minute/day budget from NFT-131. Admission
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
| `PROVIDER_PLAN` | `free` | `free` only |
| `KUPO_REQUESTS_PER_SECOND` | 5 | 1–5 |
| `UTXORPC_REQUESTS_PER_SECOND` | 5 | 1–5 |
| `PROVIDER_ADMISSION_QUEUE_WAIT_MS` | 12000 | 50–15000 |
| `PROVIDER_SESSION_HOLD_MS` | 8000 | 100–8000 |
| `PROVIDER_RECONNECT_GRACE_MS` | 2000 | 2000–5000 |

The UTxO RPC qualification port has no automatically enabled production consumer.
An explicitly selected Adder source also requires its separately qualified original
CBOR and stream-metering configuration. A conservative single active UTxO stream
turn uses the same lifecycle; its open consumes the shared request budget.

Five Ogmios connections / twenty HTTP or gRPC requests per second are paid-plan
limits and are rejected by this implementation. Continuing Free program approval,
renewal and expiry are unavailable facts; a selected Free UI and displayed zero
usage do not establish them. An operator must decide future capacity and any paid
transition. Ben's one-time acceptance of the current Free key exposure permits the
current Free work; [NFT-202](https://linear.app/yulegent/issue/NFT-202) requires
rotation and secure handling before a future paid transition.

## Expired owners and confirmed recovery

SQL expiry proves that the old holder may no longer send; it cannot prove that a
frozen process or partitioned host's remote physical socket closed. An **expired,
unreleased owner stays occupied**. New replicas return bounded backpressure rather
than opening a second connection. Healthy turn expiry closes the socket and
releases automatically; abrupt process death, an unconfirmed child shutdown or a
lost SQL release can require owner recovery. This deliberately limits availability
instead of claiming uninterrupted automatic failover on a one-connection plan.

`AdmissionLease.OnExpireChecked` must be bound before upstream I/O and must return
success only after the physical connection or relay process has terminated. A
failed close retains SQL ownership. The Ogmios client binds completion of an
in-flight dial before starting it. A relay must cancel its transport, wait for
termination and then release; a successful SQL lease alone is never that proof.

Only the migration/schema owner can confirm an abandoned holder terminated.
Runtime API, indexer, authorizer and console roles cannot clear ownership, rewrite
counters or execute the confirmation routine. No recovery follows merely from a
TTL, an empty queue, a local timeout or a missing process observation.

For an authorized recovery:

1. Read `provider_admission_metrics()` and inspect `blocked_expired_sessions`.
   As the schema owner, identify the exact network, provider, opaque port ID,
   lease owner, token and expiry in `provider_admission_ports`.
2. Prove that exact holder's process has exited and its upstream physical peer
   closed. For a partition or frozen holder, terminate/reconcile that peer through
   an authorized operator path. If physical termination remains unknown, keep
   backpressure and request an operator capacity decision.
3. Save a redacted, reviewed termination receipt and compute its SHA-256. The
   receipt must identify the observed holder/token, peer/process termination
   evidence, time and operator; the digest is an audit pointer, not proof by itself.
4. With the exact observed values and the reviewed digest, execute
   `provider_session_confirm_terminated(network, provider, port_id, owner, token,
   true, confirmation_sha256)`. It returns false if ownership changed or the lease
   has not expired. A success records the caller and receipt digest atomically,
   then retains a two-second reconnect quarantine.
5. Confirm the new owner/token and resumed committed checkpoint. Retain the
   receipt with operational evidence. Do not reset evidence or transaction intent.

The corresponding owner helper is
`store.DB.ConfirmProviderSessionTerminated`. It is unavailable to runtime SQL roles.
[NFT-203](https://linear.app/yulegent/issue/NFT-203) owns target physical-termination
and recovery qualification. No live recovery, probe or enrollment is authorized by
this reference.

## Metrics and permissions

Migration `030_provider_admission.sql` adds port state, bounded waiter state,
owner-confirmed recovery receipts and fixed SQL routines. Existing migrations
through 029 remain unchanged. API/indexer/authorizer roles receive only routine
execution; the collector receives only redacted metrics execution. An owner can
run `provider_admission_reconcile_grants()` after pre-existing runtime roles are
created. `backend console-grants` includes this reconciliation.

`store.DB.ProviderAdmissionMetrics` exposes admissions/rejections, active/waiting
sessions, blocked expired holders, attempted protocol calls, attempted outgoing
and observed incoming messages, and delivered stream events. Calls, wire messages
and events are separate counters. Ogmios `nextBlock` responses and UTxO stream
emissions count observed events, independently from whether their effects commit.
Counters are durable cumulative evidence, not an invoice or a billing period.
`billingKnown` remains false: paid stream-event/message coefficients and billing
periods have not been qualified. Zero displayed usage never implies free or
unmetered events. Owner-console adaptation and controller decisions must preserve
that evidence gap.

## Local verification

Use the repository Go runtime and an isolated loopback-only PostgreSQL 16 database
named `aggro_go_ci`. Integration fixtures reset their isolated schemas; never point
`TEST_DATABASE_URL` at development or production data.

```sh
go -C backend test -race -count=1 ./internal/provider ./internal/store ./internal/config ./internal/api ./internal/feeauthorizer ./internal/transactions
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
