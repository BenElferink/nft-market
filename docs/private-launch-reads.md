# Bounded private launch HTTP reads

`scripts/run-private-launch-reads.py` is the NFT-273 target-specific HTTP driver.
Its default mode only validates local files and creates a private review receipt.
It never creates Jobs, tokens, cloud resources or SQL connections. The
[launch proposal](launch-qualification.md) and [local smoke](load-qualification.md)
retain their separate contracts. Source merge and local tests authorize no target
execution. Every mode keeps `qualificationPassed: false`, controller publication
null and cutover unauthorized.

## Approval and external operators

A later separately approved execution packet must bind this exact driver hash,
the raw reviewed proposal hash, immutable release, the retained native API/SQL
identities, independently selected response expectations, a future execution
Job's exact identity, funding, private route, request limits and cleanup scope.
An arbitrary nonnull SHA256 is not approval, identity verification or evidence
that a prerequisite passed. The driver checks bindings and refusal bounds; all
native observations and approval/provenance receipts remain supplied/unverified.
The old cold-stage Job allowance is consumed. Nothing here extends that allowance
or creates replacement execution infrastructure.

Use the existing receipt-bound operators to establish fresh API/revision/SQL
identity, scoped roles and max_connections, native private routing, internal
Run ingress, IAM checks/invoker scope, default-deny namespace egress, admitted
runner resources, one-Job/Pod ownership, token production and exact UID cleanup.
The runner has no alternative target, metadata/auth URL, proxy, DNS, tunnel,
provisioning, interruption, worker-control or recovery option. No original
source/shared SQL/backups, registry policy or signing boundary changes here.

Before traffic, independently approve and verify representative data/catalog,
original bytes and NULL/known-empty, economic/signed-intent/claim invariants,
physical headroom, the selected proposal/profile and exact funding/lifetime.
The producer of `api.image` binds the approved immutable release image to the
native observed revision, including a reviewed index/platform-child relationship
when applicable. An image publication alone proves no runtime adoption.

## Three modes

A dry review (no token read, HTTP, authentication or native lookup):

```sh
python3 -B scripts/run-private-launch-reads.py \
  --packet /private/path/execution-packet.json --packet-sha256 "$PACKET_SHA256" \
  --proposal /private/path/reviewed-proposal.json --out /private/path/new-review
```

The directory must not exist. All input files are bounded regular nonsymlink
files, read consistently and checked against their exact raw byte SHA256. Input
parsing rejects duplicate JSON fields, fractional/nonfinite JSON numbers and
unsupported execution-packet fields. Output is a new mode0700 directory of
exclusive mode0600 JSON files. The synthetic shape is `fixture()` in
`scripts/test_run_private_launch_reads.py`; none of its observations, selectors,
UIDs, receipt hashes or credentials are native evidence to submit.

After separate actual approval, `--execute --token-fd N` is the only execution
mode. `N` is an inherited read-only regular-file descriptor owned by the current
UID, mode0600 or stricter, containing at most16KiB of one exact JWT. Pipes,
sockets, writable descriptors, CR/LF and malformed tokens are refused before
reading as a credential. There is no JWT argument/environment option and no
metadata/auth request. The external operator must produce the credential in the
approved memory-backed private lifecycle, preserve the exact audience/principal,
remove its own credential files and reconcile Job/Pod/credential cleanup. The
runner closes its inherited descriptor after reading, keeps the bearer only in
memory, clears its reference on completion, and never writes headers, claims,
body/error text, paths, query strings or tokens to receipts. Python does not
promise secure memory zeroization.

JWT audience must equal the fixed native URI; issuer/principal/boolean email
verification and integer issue/expiry/not-before claims are checked. These
checks do **not** verify its signature or authenticate the principal. Only the
target verifies IAM. No token refresh or automatic retry exists; expiry stops
new dispatch and shuts down active sockets. A wall-clock check and a monotonic
expiry bound both apply, so a backward wall-clock adjustment cannot extend the
initial token lifetime. A new token/run needs the external stop/reconciliation
and approval workflow.

TLS key logging is forbidden. Any `SSLKEYLOGFILE` setting, including an empty
value, is refused before execute-mode input/output, credential access or TLS
context creation. The credential reader and transport independently repeat
the guard; the connection checks it before the default TLS factory, verifies
that `keylog_filename` is disabled when the runtime supports it, and rechecks
the context before creating a socket. Certificate verification and hostname
checking must remain enabled. The runner does not silently clear settings or
claim to remove files created by another process. Local fake-context tests
cover supported logging states; they prove no live TLS/key-log behavior of a
future runtime.

Execution first synchronizes exclusive `attempt.json` and its directory before
reading the token or dispatching. An existing output cannot be reused. An
uncertain/failed/interrupted attempt is retained; never retry by deleting it,
renaming the run or treating a missing result as proof of no requests. Local
file/directory fsync orders synchronization before dispatch; hardware power-loss
survival is not experimentally established. The operator's Job/process deadline
and cleanup remain necessary for host/process loss or local runtime failure.

The output includes per-phase start/end receipts and `result.json`. Exit0 means
valid offline input; it is never profile qualification. Execute returns2 after
complete traffic because cache/native qualification remains unresolved. Counter
assessment also returns2: it can establish complete characterization, but neither
the selected low-rate workload nor legacy undescribed traffic establishes
sustained acceptance. Inspect `characterizationComplete` separately from the
acceptance gaps. Exit1 means refused input or incomplete execution.
Parse/validation/transport diagnostics contain no raw input values.

## Exact version1 packet

Required top-level fields are exactly `schemaVersion` (integer1), `runId` (canonical UUID),
`driverSHA256`, `proposalSHA256`, `releaseRevision` (Git40), `api`, `sql`, `route`,
`approvals`, `window`, `limits`, `selectors`, `phases`. The only optional field is
`characterization`, described below. Unknown fields remain refused.

| Object | Exact fields |
| --- | --- |
| `api` | `resource`, `uid`, `createTime`, `revision`, `revisionUID`, `uri`, `image`, `minInstances`, `maxInstances`, `concurrency`, `poolSize`, `observedAt`, `evidenceSHA256` |
| `sql` | `resource`, `connectionName`, `createTime`, `databaseOID`, `maxConnections`, `observedAt`, `evidenceSHA256` |
| `route` | `vip`, `namespaceUID`, `jobUID`, `podUID`, `serviceAccountUID`, `serviceAccountEmail`, `observedAt`, `evidenceSHA256` |
| `approvals` | SHA256 refs `execution`, `funding`, `cleanup`, `sourceData`, `catalog`, `headroom`, `rolesNetwork`, `iamCacheTransport`, `selectors`; string `maximumExperimentUsd` |
| `window` | Absolute UTC `startsAt`, `expiresAt`; lifetime at most4h |
| `limits` | Integer `maxRequests`1–1,000,000, `concurrency`1–160, string `requestsPerSecond` greater than0 and at most1000, integer `perRequestSeconds`1–15, `maxResponseBytes`1–262144, `trafficSeconds`1–3600, `cleanupReserveSeconds`9–3600 |

The fixed API is `projects/ben-gcloud/locations/us-central1/services/aggro-run-api`,
UID `7413b6b9-6a9f-47f3-bc23-0fac5da75849`, exact URI
`https://aggro-run-api-5xpkb3ia5q-uc.a.run.app`; revision names belong to that
service. Images are immutable `public-api` digests in the existing Aggro
repository. SQL is `projects/ben-gcloud/instances/aggro-run-sql`, connection
`ben-gcloud:us-central1:aggro-run-sql`, createTime
`2026-10-24T16:24:16.039Z`, max_connections150, with a supplied actual database
OID. API min0/pool2 remain fixed. Selected max/concurrency must match the parent
proposal. Native observation metadata must be at most15minutes old at dispatch
validation; it is not fetched or verified here. UTC uses `Z` and up to six
fractional digits. The route VIP is one literal address199.36.153.8–11, with the
existing `aggro-run-probe@ben-gcloud.iam.gserviceaccount.com` principal.

The actual raw parent proposal must be `AggroLaunchQualificationProposal`.
Release/target/selector receipt bindings must match. Selected request, concurrency,
rate, key count, traffic duration, total lifetime and funding must be known;
execution limits cannot exceed them, API max×concurrency or450USD. Parent expiry
bounds the execution window. A proposal with unknown required selections cannot
supply defaults or eligibility. Separate exact execution approval remains
required even when all comparisons pass. Neither the proposal nor this driver
enforces a cloud billing cap.

## Selectors and workload

Each selector is exactly `{id, path, evidenceSHA256, expected}`. Only fixed GET
routes `/listings/page` and `/wallet/cardano/listings` are supported: both are
SQL-only at the reviewed source. No provider/chain/config/holdings/owner endpoint,
POST, request body or automatic discovery is permitted.

Feed query keys are `limit`, `asOf` (both required), and optionally `chain`,
`venue`, `q`, `from`, `to`, `cursor`, with one value each and bounded reviewed
values. Chain is Cardano; limit is1–100. Wallet queries allow exactly one bounded
`address`, with no inferred seller equality: same-stake/key enterprise rows can
legitimately have a different seller. The server remains responsible for address
validation. No arbitrary nonce fields, query-order/escape/case/whitespace aliases or
default/JPG-venue aliases can create
"unique" workload. The entire request path is at most4KiB.

`expected` has exactly `rows`, `asOf`, `hasMore`, `nextCursor`. Rows must be
nonempty independently expected ordered rows, at most100 per feed or500 per
wallet. Feed envelope fields must match exactly with correct JSON types; wallet
envelope expectations are all `null`. Each expected row requires `id`, `chain`,
`venue`, `seller`, `priceLovelace`, `asset`, `utxo`, `collectionPolicyId`.
`asset` includes exact `unit`, `policyId`, `assetName`, `quantity` strings;
`utxo` includes exact `txHash` and integer `index`. Chain must be Cardano in the
feed; `null` explicitly means absent from the wallet row, not a wildcard.
Collection/unit/policy/name identities must agree. Price is a positive integer
string and quantity a positive integer string. Only simple ADA listings are
supported: any `nativePrice`, `priceAssets` or `marketOrder` field in an actual
row is refused, including a null value; `auction`, `cnftClose` and `projectionId`
are also unsupported. Optional `priceScope: asset` and `recoveryOnly: false`
are accepted only when explicitly present in the expected row and matched
exactly; absent and present states cannot drift. Order pricing or recovery-only
rows are refused. Do not use this subset to qualify native
consideration/bundles. Original row venues remain exact even for JPG filter
aliases. Unknown rows, numeric/rounded prices, changed source/asset/owner,
empty200, duplicates or drift fail; `asOf` is not an immutable SQL snapshot.

Exactly six ordered phases each have `{kind, requests, maxSeconds, selectors}`:
`warmup`, `popular`, `unique`, `private-authorization`, `private-cookie`, `wallet`.
Warmup, private and wallet traffic are separate from the popular denominator.
Popular selectors must be warmed; unique selectors must have distinct meaningful
semantic keys outside the warmed/popular set, used exactly once. Every supplied
selector must be used. All attempts, including warmup, failures and interrupted
attempts, consume the aggregate budget. Request dispatch is paced globally;
phases and delayed requests cannot reset the rate or cause catch-up bursts.
Concurrency is bounded, no unbounded future queue is created, and no failure is
retried. A first error stops new traffic and closes active sockets; already
scheduled attempts may record status0 if dispatch never reached HTTP. Status,
errors including401/403/429, bytes and latency are retained only as safe aggregate
counts. Latencies cover all attempted outcomes, not only successful requests.

### Selected low-rate characterization

An optional `characterization` object must equal the parent proposal's selected
`input.workload.characterization` under canonical JSON byte comparison. It has
exactly `purpose: sustained-low-rate-characterization`, `cachePolicySha256`,
`marketTtlSeconds: 5`, `perRequestSeconds: 15`, and `phases`. The policy hash must
be a nonnull lowercase SHA256 for a runner packet; a planner's unknown policy is
not executable evidence. A supplied hash is still independently unverified.
Both packet and parent must select 1 RPS and workload concurrency 1, and packet
request deadlines remain 15 seconds. Every selected phase has exactly
`{kind, requests, maxSeconds, distinctKeys, keyGroup}`:

| Kind | Requests | Maximum seconds | Distinct keys | Key group |
| --- | ---: | ---: | ---: | --- |
| `warmup` | 1 | 15 | 1 | `shared-feed` |
| `popular` | 700 | 715 | 1 | `shared-feed` |
| `unique` | 32 | 47 | 32 | `unique-feeds` |
| `private-authorization` | 25 | 40 | 1 | `shared-feed` |
| `private-cookie` | 25 | 40 | 1 | `shared-feed` |
| `wallet` | 25 | 40 | 1 | `wallet` |

The execution packet's six phases must match these request/time bounds exactly.
Warmup, popular and both private phases reuse the same selector; 32 meaningful
unique feed keys and one wallet key are disjoint from it. Exactly 34 selectors
represent 34 semantic keys; duplicate aliases cannot change key skew. The total
is 808 requests with 897 seconds of phase budgets, within the parent's 900-second
traffic and 1,000-request ceilings. Five separately collected cold samples would
bring requests to 813; this driver does not collect native cold-start samples.
All existing parent budgets, lifetime, funding and approval checks still apply.

Selected traffic summaries must also admit the recorded attempted counts under
the pacing limit. Each phase requires elapsed time of at least
`max(0, attempted - 1) / rate`. The whole result and the first-phase-start to
last-phase-end interval must each satisfy that same lower bound for total
attempts. At 1 RPS, 700 popular attempts require at least 699 seconds and 808
total attempts require at least 807 seconds. Cleanup time cannot hide missing
cross-phase dispatch intervals. Comparisons use integer microseconds and the
exact decimal rate; a popular duration of 699 seconds fits, while 698.999999
seconds is contradictory. Zero/one attempts require no pacing interval;
interrupted phases use actual attempts rather than the full planned sample.
Impossible selected timing is refused as inconsistent evidence, without
changing or retrying the preserved original attempt. Legacy summaries retain
their older format checks and unknown-workload status.

Recorded phase-budget, aggregate traffic-budget or absolute cleanup-boundary
overruns remain visible as characterization gaps. Raw interrupted/overrun
receipts are retained for reconciliation; they cannot establish a bounded
characterization. The result's final completion timestamp may include cleanup
after the last phase, so that cleanup tail is not counted as traffic duration.
The aggregate upper bound starts at `result.startedAt` and ends at the last
phase's end: an initial setup/receipt delay consumes this same traffic budget.
These summary checks can reject contradictions; they do not independently prove
individual dispatch times, native provenance or target execution.

Absent/null characterization on both sides remains compatible legacy input,
with an explicit unknown-workload assessment gap. Selecting it on only one side
or changing its allocation, policy binding, rate or key reuse is refused. Frozen
older packets/results keep their original source and raw hashes; the revised
driver requires a newly reviewed matching driver/parent/packet identity. Do not
rewrite an existing attempt or relabel older evidence as the selected workload.

Each phase's deadline includes its in-flight drain. Before execution, the first
phase reserves at least `(requests - 1) / rate + perRequestSeconds`; every later
phase reserves at least `requests / rate + perRequestSeconds`. The extra interval
covers inherited global pacing even when the preceding phase drains immediately.
Unused earlier `maxSeconds` does not transfer to a later phase, and a long total
window cannot repair an insufficient individual phase budget. These are scheduling
refusal bounds; they do not guarantee completion under network delay, process
scheduling or token/deadline limits. Sum of phase budgets fits trafficSeconds;
the absolute window additionally reserves cleanup time. A late
start shortens available time rather than extending expiry. Wall and monotonic
checks apply before dispatch and throughout collection; the watchdog shuts down
and closes registered TCP/TLS sockets at attempt/experiment/token deadlines or
SIGINT/SIGTERM, including slow headers/body trickles. There is no automatic
retry, redirect, proxy, TLS bypass, compression, DNS or HTTP fallback. TLS keeps
the exact native hostname/SNI and certificate verification while connecting only
to the approved private VIP. Headers are capped at8KiB, bodies at the selected
limit (one additional byte may be read only to detect oversize). Error bodies,
redirect locations and arbitrary headers are never retained.

## IAM, cache attribution and limits of acceptance

All requests use `X-Serverless-Authorization` for IAM. Popular/unique/warmup leave
application Authorization/Cookie absent; private phases add fixed synthetic
Authorization/Cookie presence and require `Cache-Control: no-store`; wallet is
also no-store. This does not weaken any cache bypass rule. Header support alone
proves neither native transport nor privacy/cache behavior: actual
`iamCacheTransport` qualification must establish those on the exact target before
this workload is approved. The driver cannot manufacture that proof.

`result.json` leaves every cached/uncached-only latency and popular hit rate null.
Cache-Control, Age, ETag, latency and authenticated200 cannot establish a hit.
Existing process-cumulative cache logs are emitted at most once per minute;
unbound minute logs cannot establish phase boundaries, all-instance coverage,
resets or absence of other requests.

The separate offline assessment uses the same frozen packet/source and raw
proposal, `--assess-cache COUNTERS --counters-sha256 SHA`, and
`--result RESULT --result-sha256 SHA`, plus a new `--out` directory. It accepts
historical execution metadata using the recorded run start, without making new
requests or requiring a new token. The counter document is exactly
`{runSHA256, packetSHA256, reviewSHA256, phases}`. Each phase is exactly
`{kind, startedAt, endedAt, allInstancesCovered, noOtherTraffic,
boundaryReviewSHA256, instances}`. Windows must match the run; coverage and
exclusivity require explicit independently reviewed evidence. Each instance has
`{revision, revisionUID, instanceID, before, after}`. Each sample has
`{observedAt, resetID, hits, misses, coalesced, bypasses, rejected}`. Reset IDs are
reviewed provenance SHA256s. All counters are nonnegative integers; before/after
bracket the phase, match the exact revision/process, never decrease, and cannot
reuse or overlap a preceding accepted sample window. All deltas must account for
exactly the phase's attempted requests. Private phases must be entirely bypasses.
Fully valid200 traffic cannot include a rejected-cache delta: that backend path
returns429, so contradictory attribution remains unknown/incomplete.
Missing, inconsistent or unreviewed coverage keeps attribution null and fails
HTTP criteria. Coalesced reads are not cache hits.

Each assessed phase retains `attempted`, `valid` and
`allAttemptP95Microseconds` from the bounded traffic result. With complete reviewed
attribution it additionally emits `reviewedCounterDeltas`; the popular phase has
`popularHitNumerator`, `popularAttemptedDenominator`, `popularValidRequests` and
`cacheHitMillionths`. Only reviewed popular hits divided by popular attempts
produce that fraction. For the selected plan the denominator is 700, and the
unchanged 95% target would require 665 hits. Warmup and the other phases cannot
inflate it. Unknown attribution leaves counter totals, numerator, denominator
and cache-specific latency fields null rather than assuming zero or a hit.

Aggregate counters cannot identify individual cached request timings in a mixed
phase: cached-only p95 is established only for an all-hit phase, uncached-only
p95 only for an all-miss/bypass phase. Otherwise those latency fields stay null;
the all-attempt p95 remains separately labeled. The selected unique distribution
has 32 samples; each private/wallet distribution has 25, and they are not pooled.
An internally consistent supplied counter assessment is explicitly not verified
native provenance and never profile qualification.

The retained five-second TTL and a sustained single-hot-key1RPS/15minute plan
can yield roughly80–83% hits, not95% (NFT-275). A tiny fully warm within-TTL
characterization can hit100%, but cannot qualify representative sustained
browsing. `characterizationComplete` requires the selected exact workload,
complete validated traffic and all reviewed phase counters;
`characterizationGaps` reports missing characterization evidence. An observed
80–83% popular hit fraction can be a complete characterization while its separate
acceptance gaps remain open. Even 100% does not establish representativeness or
the distinct sustained acceptance: both `sustainedPopularAcceptanceEstablished`
and `httpCriteriaEstablishedBySuppliedReviewedEvidence` remain false for this
selection and for legacy traffic. Legacy traffic additionally has an unknown
workload-definition gap. No TTL, load, funding or acceptance-threshold change is
included here; cached p95≤300ms, uncached p95≤1000ms and popular hits≥95% remain
separate target acceptance requirements.

Native cold starts/scale-zero, SQL delay/headroom, continuous worker/provider
freshness, cost, interruption/reconnection and recovery remain independent
acceptance. Read-only browsing supplies no transaction preparation/submission,
wallet ownership, signing or trading authority. No provider traffic is generated
by this route allowlist. Controller publication, live cutover, retirement and
registry reactivation remain separately gated.

## Dedicated local runner image

`deploy/local/private-launch-reads/Dockerfile` packages the reviewed Python driver
with a fixed local capability check. Its default command is `--help`; the image
has no token producer, cloud authentication helper or Job generator. The earlier
curl-only probe image is not a Python runtime substitute.

The opt-in local smoke uses only the explicit Docker Unix socket and the existing
pinned Python base already present in that daemon's cache. It reads no Docker
credentials/configuration and sends fixed requests through that local socket;
cloud and provider operations are unsupported. In its cached-build mode,
fixed local metadata reads check the daemon's supported API range and
the exact repository digest independently of a mutable tag. The helper sends an
allowlisted three-file tar, resolves `FROM` to a verified legacy cache resolver
key, requests the legacy local builder with `pull=0` and network mode `none`,
and has no `RUN`, package installation or automatic builder/pull fallback. A cache
miss or unavailable builder fails with preserved evidence.

The returned image `Id` may identify a platform child manifest that the legacy
builder cannot resolve locally. Before dispatch, the exact pinned base's native
history must supply a canonical legacy cache key, and inspecting that key must
match the selected image ID, OS/architecture, decoded configuration, RootFS and
pinned RepoDigest. With an explicit platform, an additional unplatformed native
lookup must resolve the same OS/architecture, configuration, RootFS and pin;
platform-aware selection alone can hide the legacy resolver's host default.
Missing history, an unresolved key or any drift refuses before build. A backend
without a suitable cached legacy key cannot use this build path; the helper does
not switch builders. The receipt distinguishes the selected image ID from the legacy resolver
key; its decoded-configuration SHA256 is not an OCI config-blob digest.
`pull=0` and network mode `none` alone do not establish absence of daemon registry
requests. Preserve native build failures and the successful cached build stream;
the helper does not observe network-level registry traffic or retry a fallback.

```sh
# Without --run this only prints help and does not contact Docker.
python3 -B deploy/local/private-launch-reads/smoke.py

# Requires a new evidence directory and the locally cached pinned base.
python3 -B deploy/local/private-launch-reads/smoke.py --run \
  --out /private/tmp/new-private-read-runtime-smoke \
  --socket "$HOME/.docker/run/docker.sock" --platform linux/amd64
```

Optional `--platform linux/amd64` or `linux/arm64` requires that exact cached
base and built-image architecture, passes the platform to both build and create,
and refuses a mismatch before starting a container. It requires Engine API1.49
for the [platform-specific image inspect](https://docs.docker.com/reference/api/engine/version-history/#v149-api-changes),
using its JSON-encoded OCI platform parameter; build/create use the platform
string. The supported API range is checked before cache lookup. Without this
option the existing local platform selection remains available. The helper
never pulls a missing variant; necessary public-base preparation is a separate
authorized operation. Evidence for one architecture does not establish another.

When the daemon cannot safely resolve that cached legacy key, a separately
authorized BuildKit operation may prepare the same three-file image explicitly.
Bind that operation's exact source, recipe, file modes, platform, public base and
build-tool identities independently. Driver and capability files must be readable
by UID65532; private source archives with mode0400 cannot be copied unchanged as
runtime permissions. The smoke helper never selects BuildKit as a fallback.

Its optional `--prepared-image` accepts only one canonical local
`sha256:<64 lowercase hex>` ID together with an explicit `--platform`. This path
does not build or pull. It checks the pinned cached base, exact requested image
ID, source-snapshot labels, user, entrypoint, default help command, working
directory, base environment and base filesystem-layer prefix, with no image
healthcheck or declared volume. Before starting the same capability container,
it reads the exact driver and capability files back from that stopped container.
Each archive must contain just the expected root-owned, world-readable regular
file with exactly the reviewed bytes. Missing, changed, unreadable or unexpected
payloads refuse start and enter the existing exact-container cleanup path.

```sh
# PREPARED_IMAGE_ID is the independently prepared exact local image ID.
python3 -B deploy/local/private-launch-reads/smoke.py --run \
  --out /private/tmp/new-prepared-private-read-runtime-smoke \
  --socket "$HOME/.docker/run/docker.sock" --platform linux/amd64 \
  --prepared-image "$PREPARED_IMAGE_ID"
```

One credential-free capability container uses UID/GID65532, a read-only root,
network `none`, no added capabilities, no-new-privileges, a 16MiB temporary tmpfs,
250m CPU, 256MiB memory and 32 PIDs. Before starting it, the helper checks exact
image/container labels, identities and resource readback. Inside it, the check
imports the exact driver, verifies TLS roots/hostname/certificate checks and the
key-log guard, exercises a plain noncredential read-only file descriptor, checks
cgroup limits and runs the driver's nonexecuting help. It makes no HTTP request
and never reads a token. The work deadline is 75 seconds, followed by a separate
15-second exact-container cleanup window. Each Docker exchange has one total
deadline covering connect, write, response status/headers and body; a watchdog
shuts down its retained Unix socket at expiry. HTTP response ownership cannot
remove that transport from deadline control. Watchdogs are canceled and joined
before each exchange returns, including on failure; an unverified watchdog stop
refuses success after transport cleanup.

The new mode0700 evidence directory retains exclusive mode0600 source hashes,
build intent/log or prepared-image and prestart payload readback, local image
ID/configuration, capability output and cleanup result. An acknowledged creation is reconciled by its exact container ID;
image, labels and intended name must still match before deletion. An uncertain
creation is initially looked up by exact intended name. A name404 after an
unacknowledged create is only a point-in-time observation: creation can still
finish later, so `absenceVerified` stays false and `reconciliationRequired` true.
The intent's exact name, image and labels remain available for external
reconciliation. A verified owned200 confirms completion and permits deletion of
that exact ID with a subsequent exact-ID404 readback. A confirmed creation's
exact-ID404 can also establish absence. A renamed/mismatched identity refuses
deletion and preserves uncertainty.
Interrupted/failed evidence is retained. No automatic retry, unrelated deletion
or image prune occurs, and no reconciliation watcher is started. The resulting
local image is retained as the prepared artifact; an uncertain build leaves its
disposition unknown and its exact tag in the attempt receipt.
Receipts distinguish `prepared-local-image` from `cached-local-build`. Prepared
image retention remains unknown until its native lookup; an exact200 records
observed retention even if a later eligibility check refuses. Prepared receipts
have no new local tag: their `localImageTag`/`tag` is null because this path
creates no image or tag. The exact supplied image ID remains the reference for
local ownership; capability-container cleanup never removes that image.

A local image ID is not a published manifest, and these local resource limits
prove no target capacity or admission. Publication, immutable platform binding,
private route/IAM, native admission, token lifecycle, selectors, funding and exact
execution approval remain external prerequisites. Every local receipt keeps
`qualificationPassed: false` and `publishedManifest: null`; no old stage allowance
is reused. Focused packaging/failure tests need no daemon:

```sh
python3 -B -m unittest discover -s deploy/local/private-launch-reads -p 'test_*.py' -v
```

## Focused local verification

```sh
python3 -B -m unittest discover -s scripts -p test_run_private_launch_reads.py -v
```

Tests use synthetic packets/expectations/JWT bytes, injected transports and local
AF_UNIX socket pairs. They exercise protocol/deadline controls without real
HTTP/TLS target access, identity minting, cloud, SQL or provider calls. Fake
claims/counters are not native evidence. The real execution runtime must include
Python3.9+ with TLS roots; the earlier curl-only probe image is not assumed to
contain Python. Publishing/admitting an exact runner runtime remains an external
release/funding prerequisite, not an implicit infrastructure change here.
