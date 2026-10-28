# Local load smoke and target profile evidence

The NFT-197 harness exercises the actual Go API handler, its origin cache and
scoped PostgreSQL roles on a fresh disposable database. It produces a bounded
local smoke receipt and a machine-readable profile evidence map. A successful
local run establishes fixture execution and invariants on the recorded host;
it does not qualify a Cloud Run/Cloud SQL profile, a full historical index,
ledger inclusion, cold starts, recovery or monthly cost.

For the later exact-target launch experiment, prepare the separate
[launch qualification proposal](launch-qualification.md). It retains missing
data, headroom, provider, funding and acceptance measurements as gaps; the local
smoke below does not authorize or qualify that experiment. The separate
[private-target read runner](private-launch-reads.md) implements bounded HTTP
collection after its own reviewed target, funding and lifetime gates; it does
not turn this local smoke into target qualification.

For the actual cached API, continuous-worker and console image entrypoints,
use the separate [local release runtime rehearsal](local-release-runtime.md).
It covers application startup and bounded failure/reconnect behavior in an
isolated loopback namespace; this load smoke builds its own local Go handler.

## Run locally

Use the repository's pinned Go toolchain, Python 3, Docker Desktop and an already
cached `postgres:16.13` image. From the repository root:

```sh
REHEARSAL_GO="$(command -v go)" python3 scripts/rehearse-load.py \
  --out /private/tmp/aggro-load-review

REHEARSAL_GO="$(command -v go)" python3 scripts/rehearse-load.py \
  --fixture volume --out /private/tmp/aggro-volume-review

REHEARSAL_GO="$(command -v go)" python3 scripts/rehearse-load.py \
  --fixture skewed --out /private/tmp/aggro-skewed-review

REHEARSAL_GO="$(command -v go)" python3 scripts/rehearse-load.py \
  --fixture mixed --out /private/tmp/aggro-mixed-review
```

The output directory must not exist. The launcher rejects Docker host/context
overrides and remote endpoints; every operation pins the verified local Unix
socket. It builds offline using existing module caches with readonly modules.
Set `GOMODCACHE` and `GOCACHE` when using a prepared cache. It creates one
immutable-image container on an ephemeral literal-loopback port, with one CPU,
512 MiB memory, a 384 MiB tmpfs and 128 PIDs. Port 55690 is reserved and refused.
There is no persistent volume or externally supplied HTTP target.
The actual immutable image, memory/swap, CPU/PID, tmpfs, isolation and published
loopback port are verified on Docker readback before workload execution.

The default launcher has a 300-second lifetime and a 90-second Go command bound;
the volume/skewed fixtures use 390 and 180 seconds respectively, and mixed uses
420 and 210 seconds. Each has a
separate 55-second cleanup allowance, and Go retains five seconds of its command
bound for writing failure receipts. SIGINT/SIGTERM run cleanup. SIGKILL/host loss require exact
receipt reconciliation. Creation is journaled before Docker runs, including the
name, run labels and cidfile. Cleanup compares the exact CID/name and both
labels, then verifies absence; mismatched identity or uncertain absence fails
closed. Never remove containers by prefix or interfere with another fixture.

The Go command accepts only the launcher's credential-free loopback bootstrap
URL and refuses pre-existing custom roles, application databases or objects
before mutation. It reuses the guarded migration-rehearsal bootstrap and creates
NOSUPERUSER/NOCREATEROLE/NOCREATEDB runtime roles. Actual API reads use
`aggro_api` with pool two; queue work uses `aggro_indexer` with pool one; schema
setup uses the separate `aggro_migrator` pool one. It never loads application
provider URLs, authorizer credentials or production configuration.

## Work and limits

The fixture reuses the exact through029 economic/signed-intent/NULL semantics
fixture, then applies the production additive migration runner. The default adds
64 named listings spanning Aggro, JPG v2/v3 and CNFT.io historical venue labels.
These are synthetic indexed rows, not newly enabled venue actions. Integer
prices above JavaScript's exact range remain strings. Every HTTP response must
contain the exact requested row identities, original venue and wallet owner with
exact prices; missing expected rows, wrong-but-valid rows and rounded values fail
the smoke. The sparse-tail phase also verifies explicitly empty selectors.

Only the fixed `smoke`, `volume`, `skewed` and `mixed` fixture names are accepted; there
are no caller-selected row counts, queries, durations or concurrency settings.

| Fixture | Synthetic listings | Policies | Wallets | Planned requests | Attempt cap |
| --- | ---: | ---: | ---: | ---: | ---: |
| `smoke` (default) | 64 | 4 | 2 | 141 | 160 |
| `volume` | 4096 | 64 | 64 | 237 | 320 |
| `skewed` | 4096 | 64 | 64 | 237 | 320 |
| `mixed` | 4096 | 64 | 64 | 397 | 512 |

The volume fixture spreads rows uniformly across the policies and four venue
labels. The skewed fixture puts 3686 rows (about 90%) in one policy and Aggro,
with the remainder across the other 63 policies and three historical venue
labels. Wallets stay evenly distributed at 64 rows each to keep wallet responses
within the existing byte cap. These are deterministic listing distributions,
not a fully indexed marketplace or a production traffic model.

| Phase | Requests | Purpose |
| --- | ---: | --- |
| First origin request | 1 | Local first-request timing; no Cloud Run cold-start claim |
| Popular warmup | 4 | Four known keys, reported separately |
| Popular cacheable | 64 | Reuse four listing keys; only this phase has the 95% hit target |
| Unique cacheable | 32 | Distinct real matching searches and cache misses |
| Private cache bypass | 16 | Public browse with synthetic Authorization/Cookie headers; requires no-store |
| Wallet specific | 8 | Actual wallet-listings SQL for selected synthetic owners; requires no-store |
| Venue mix | 16 | Separate venue filters, including the existing JPG alias behavior |
| Deep cursor (larger fixtures) | 32 | Canonical seek pages far into the listing cohort |
| Sparse tail (larger fixtures) | 32 | Exact tail selectors and explicitly empty results |
| Policy selectors (larger fixtures) | 32 | Exact policy queries across uniform or hot-policy data |
| Collections catalog (mixed) | 24 | Populated catalog, individual collections and browse variants |
| Assets and desks (mixed) | 32 | Exact asset identities and collection-desk results |
| Sales history (mixed) | 32 | Actual returned cursor traversal over 128 owned sales |
| Activity history (mixed) | 32 | Actual returned cursor traversal over 256 owned activity rows |
| Indexing retry freshness (mixed) | 40 | Paced private reads spanning a real persisted queue retry |

The default plans 141 requests. Hard limits are 160 HTTP attempts, concurrency
two, 3 seconds per request, 30 seconds for all HTTP phases, 85 seconds for Go
setup/execution, no outgoing request body, a 4 KiB path bound, 8 KiB response
headers and 256 KiB per response. Redirects, proxies, alternate destinations and
automatic decompression are disabled. Responses, addresses, headers, SQL URLs
and subprocess error text are not retained in reports.
The volume/skewed fixtures use the same concurrency, per-request/byte and eight-job
bounds, with at most 320 attempts, 60 seconds for HTTP phases and 175 seconds
for Go setup/execution. Their extra phases cannot be replaced by the small
smoke: both receipts bind the selected fixture, exact work counts, actual
dataset dimensions and selected bounds.
Mixed retains those concurrency, byte and eight-job bounds with a 512-attempt
cap, 90 seconds for HTTP phases and 205 seconds for Go setup/execution. Its
397-request phase inventory must agree with actual handler/profile counters.

Eight synthetic projection jobs run through the real queue enqueue, claim and
transactional commit functions alongside the requests. Pending duplicate keys
are rejected. Completion state and unchanged economic, signed-intent, cursor
and unknown-field invariants are checked afterward. The original claim/window/
completion digest excludes only this dedicated harness queue. Rolled-back local
negative probes verify that changing each original claim, window and completion
receipt is detected before running traffic. This exercises local queue
SQL contention; it does not process chain blocks, acknowledge source evidence
or measure the freshness of the production indexer.

Per-phase receipts include planned/attempted counts, HTTP status/error counts,
bytes, distinct keys, latency and aggregate cache deltas. Cached-only p95 is
present only if every successful request in that phase was an observed cache
hit; uncached-only p95 similarly requires all misses or all bypasses. Otherwise
those fields remain null. Warmup and private/unique traffic cannot inflate the
popular hit denominator. SQL pool acquisition counters are local client-pool
observations, not PostgreSQL wait attribution. Local SLO observations can fail
while execution/invariants succeed; inspect both before drawing conclusions.
Credential-bearing browse is a cache-bypass check, not an authenticated owner
session, privacy audit or transaction workflow.

Dataset evidence reports observed synthetic listing/policy/wallet/venue counts,
largest wallet and dominant-policy size; missing observations remain null.
Local SQL evidence records bounded relation/index sizes and representative fixed
`EXPLAIN (FORMAT JSON)` estimates after collecting statistics on the owned
fixture tables. The projected plan summaries are not traced API-handler SQL,
actual execution timings or SQL wait attribution. `EXPLAIN ANALYZE` is not run,
and a sequential scan is not automatically a failure. These observations cannot
select a Cloud SQL tier or prove production index capacity.

## Mixed data and actual API SQL profiling

The mixed fixture adds an owned cohort of 64 collections, 4096 assets, 128 sales
and 256 activity rows to the listing fixture. It uses the real relational API
routes and validates exact identities, ordered returned pages, decimal economics
and cursor continuity. This synthetic cohort does not represent complete chain
history or production data distribution.

Eight synthetic projection jobs commit owned listing changes and exact event
IDs while 40 private reads continue at one-second intervals. One job fails once
through the real queue API, retains its database failure/deadline and waits the
actual 30-second cooldown before claim attempt two. All eight final reads must
see the updated rows; duplicate commit callbacks must be fenced. The fixture
records observed effects, restores only the eight exact owned listing rows and
removes only its eight exact effect events before comparing the original full
economic/signed/NULL/claim invariants. It does not backdate the retry deadline or
claim real chain ingestion/production freshness.

Direct archive-reader checks use eight local immutable cold records (four
datums and four transaction bodies) and 16 fixed probes. Original bytes, missing
records, corrupted objects, repaired reads and wrong-network refusal are checked.
These checks are separate from the HTTP workload: public chain endpoints use
the provider client, so local archive probes do not establish deployed API
archive wiring, hosted object storage or provider behavior.

`actualApiSqlProfile` instruments only mixed's real `aggro_api` pool. It records
fixed route labels, SQL SHA256 fingerprints, execution/error/command-tag counts
and p50/p95/max/total pgx client lifecycle elapsed time. Durations include network
and row consumption, exclude pool acquisition, and are not server execution time
or SQL wait attribution. Internal connection-identity reads have a separate
`pool-identity` label. SQL-free request counts are distinct from origin-cache
hits; use cache counters to assess cache behavior.

The profiler records at most 64 route/query keys, 4096 query events and 4096
request records, and hashes SQL only within a 64KiB input bound. It retains no
raw SQL, arguments, request paths, addresses, headers or errors. Missing lifecycle
pairs, unknown routes, overflow, in-flight work or inconsistent counters refuse
acceptance. These limits bound recorded evidence; workload/request/SQL deadlines
bound execution. Completeness describes a point-in-time snapshot after the
fixture has verified response completion and zero in-flight work. Other fixture
modes remain uninstrumented. Representative EXPLAIN
estimates in `localSqlEvidence` remain a separate observation, and every native
profile/controller/cost/PITR/provider qualification gate remains unchanged.

## Read the evidence map

Private artifacts are `run.json`, `commands.log`, creation/cid receipts, the
built command, `smoke.json` and `profile-evidence.json`. Files are exclusive and
remain for review. The outer receipt records image/runtime/build identity,
actual container bounds in `container-bounds.json`, duration and exact cleanup results. The smoke records source
revision/dirty state, OS/architecture/CPU settings, actual SQL version and data
row counts/digest. Run-specific timestamps and IDs may change the data digest;
workload definitions and fixture source remain reproducible.

`profile-evidence.json` has kind `local-profile-evidence-map`, binds the smoke
receipt SHA-256, and lists all six worker1–2/SQL launch–medium–large combinations
from the capacity contract. Every profile remains unqualified with automatic
selection false, target identity/time null and no controller publication.
Monthly cost components are null, preserving unknown versus known-zero.
This artifact is not a `capacity.Publication` or a qualification receipt and has
no publisher or activation command.
The smoke's `fixtureName` and evidence map's `localFixtureName` must agree;
the map's local limits describe that selected fixture. Larger local fixtures
leave all six native profiles and every future target workload disarmed.

To create only the offline plan, build the command and use an existing private
directory with `load-smoke -mode plan -out DIR`. This performs no SQL/HTTP work.
The optional `-fixture smoke|volume|skewed|mixed` selects only the local fixture plan.
The plan records 1,000 simultaneous browsing sessions, 200 anonymous requests/s
for one hour, 500 popular requests/s for five minutes, two transaction workflows/s
for five minutes, 10k daily users and 1,000 modeled daily submissions. All those
workloads have `executed:false`; there is no switch to execute target load.
Browser sessions, in-flight requests, application submission capacity and ledger
inclusion remain separate quantities.

Real provider quotas/eligibility/metering, SQL waits/CPU, chain queue freshness,
cold starts/scale-to-zero with a continuous worker, revision overlap/reconnection,
actual target connection/disk headroom, preparation/submission, SKU/storage/
backup/WAL/archive churn and native seven-day PITR/RPO/RTO remain explicit null
metrics. Single-zone outage limits remain unresolved by a Mac smoke. Reuse the
accepted NFT-192 logical recovery evidence instead of rerunning an unchanged
restore to imply new target proof.

NFT-196 combined QA/security, NFT-192 target recovery/privileges/headroom and
NFT-197 exact-target performance/cost acceptance must pass before a reviewed
controller qualification is published through its existing operator workflow.
Every target load/profile/restore exercise still needs exact target, budget,
TTL and cleanup approval. This harness cannot raise caps or arm profiles.
See [Capacity controller](capacity-controller.md), [Public read cache](public-read-cache.md)
and [Migration and evidence recovery](migration-recovery.md).

## Focused verification

```sh
go -C backend test -race -count=1 ./internal/loadqualification ./cmd/load-smoke
python3 -m unittest discover -s scripts -p 'test_rehearse_load.py'
```

The unit HTTP servers are control fixtures for limits, deadlines, body validation
and no-redirect/proxy behavior. Only the disposable SQL/API run supplies the
local workload timing. No cloud, provider, signing, hosted CI or recurring
performance schedule is created by these commands.
