# Local release-image runtime rehearsal

`scripts/rehearse-release-runtime.py` starts the actual cached API,
continuous-worker and console release images with fresh disposable PostgreSQL
and synthetic loopback provider fixtures. It checks runtime behavior beyond
static image contents. It cannot qualify Cloud Run, Cloud SQL, provider
accounting/session enforcement, native recovery, capacity or cost.

## Inputs and invocation

Use Docker Desktop, the pinned Go toolchain with existing module caches, a
cached PostgreSQL 16.13 image and a private final-local-artifact summary in the
NFT-314 or NFT-338 format. Each supported artifact kind selects a fixed
provenance-label prefix (`org.aggro.nft314.` or `org.aggro.nft338.`); image labels
must match that kind, source revision and target. Unknown kinds, cross-format
labels and mixed format labels are refused. The summary records exact application Engine and configuration
digests, source revision and the original static inspections. No remote registry,
mutable application tag, externally supplied database/provider or image pull is
accepted. The helper builds offline for the cached PostgreSQL image's Linux
architecture; the release images remain linux/amd64.

Select the final reviewed artifact summary. Preserve failed candidates and their
receipts separately; a static file-hash check alone does not establish that the
non-root runtime can traverse asset directories.

```sh
REHEARSAL_GO="$(command -v go)" python3 scripts/rehearse-release-runtime.py \
  --artifacts /private/tmp/aggro-release-artifacts/local-artifact-summary.json \
  --out /private/tmp/aggro-release-runtime-review
```

The output directory must be new and absolute. Files remain private and are
created exclusively. Configure `GOCACHE`/`GOMODCACHE` when reusing prepared
offline caches. Docker host/context/config environment overrides are refused.
The launcher reads the current Docker context once, verifies a local Unix
socket, then pins every exchange to that endpoint with its own empty Docker
configuration. No application/provider/cloud credentials or proxies are
inherited.

## Isolation and lifecycle

PostgreSQL owns a `NetworkMode=none` namespace. Every other fixture and
application joins that exact container ID's namespace. All connections use
literal `127.0.0.1`, and no ports are published to the host. This also makes
configured provider URLs compatible with the application's existing loopback
plaintext validation. No external route, service-account mount or host socket
is exposed to an application.

PostgreSQL has a 384 MiB data tmpfs; no volume is created. Helper invocations
override the PostgreSQL base image's declared data volume with a small tmpfs.
The only host bind is the owned, readonly fixture executable. Application/helper
root filesystems are readonly, run as `65532:65532`, drop capabilities and use
`no-new-privileges`. Each container is capped at one CPU, 512 MiB and 128 PIDs;
bounded local logs have a one-MiB single-file rotation with compression disabled
(the local driver rejects compression with one retained file). Actual log
settings are verified before startup. Prepared images and
shared caches remain untouched.

The launcher has a 600 second total lifetime plus a separate 90 second exact-owned
cleanup allowance. Subprocess groups have individual wall-clock and output
bounds. Each create/start/fault/replacement is journaled before dispatch. SIGINT
and SIGTERM enter bounded cleanup. SIGKILL or host/daemon loss can leave an
unresolved attempt: reconcile its exact name, ID, immutable image and all three
ownership labels before any removal. A missing/uncertain creation response is
not proof of absence. Never remove by prefix or replay a failed attempt into
the same output directory.

## Exercised behavior

The fixed helper accepts no database or provider routing input. Its bootstrap
uses the existing fresh-cluster guard and restricted runtime roles. The actual
API image runs `/backend migrate` as the migration role before fixture seeding.
The helper checks 39 transactional migration checksums and 38 valid, ready,
correctly owned concurrent index identities against its source inventory. It
seeds a minimal compatible embedded-watch checkpoint and
separately protects exact economic, pending transaction and unknown-field state.
The unrelated synthetic mint must affect its exact supply/checkpoint once while
retaining zero transaction bodies under the existing selective-history rules.

The API runs as `aggro_api`, worker as `aggro_indexer`, console as
`aggro_console_web` and separate actual `/backend admin-collector` as
`aggro_console_collector`. Runtime mode is `legacy`; requesting `cloud-run`
would require the actual authenticated connector and is deliberately not
emulated. The separate collector exercises the real SQL observer→cached
pipeline→authenticated console projection, not the Cloud Run worker's in-process
collector supervision. Missing Kubernetes/cloud observations remain unavailable.

The bounded sequence checks real API fixture reads, console authentication,
served assets and restricted-role behavior, then SIGKILLs the actual worker
while its loopback provider turn is observed. Recovery uses natural SQL lease
and retry deadlines. One deliberate synthetic WebSocket upgrade 503 records a
real durable transport failure/backoff; the collector samples the unresolved
state before a bounded replacement resolves it. No failure row, cached
observation or deadline is manufactured. At most four worker incarnations are
allowed across the initial run, this failure/recovery sequence and one possible
SQL-fault replacement. No Docker restart policy is enabled.

The SQL-fault phase terminates only the exact disposable application's
role/database/loopback/backend identities and verifies new connections and
continued state. A worker supervisor may fail closed on database loss; a single
journaled replacement models platform restart if needed. This is client
connection-loss/reconnect evidence. PostgreSQL is neither restarted nor restored;
its tmpfs and network namespace stay intact. No PITR or production recovery
claim follows from this test.

## Evidence and checks

Review `run.json`, source/image digests, per-container create/start/identity
receipts, phase checks, fault/replacement records and exact cleanup results.
`commands.jsonl` records operation names and statuses without argv, environment,
password hashes, session cookies, SQL URLs or raw application errors. The
exact owned Docker `start` control call additionally preserves bounded private
stderr and allowlisted post-failure state when startup fails, before cleanup;
it never captures application logs or general command output. The
synthetic console hash exists only in process memory/configuration. Local Engine
and configuration digests remain separate from unpublished registry manifests.

Every target qualification, funding, publication, cutover and retirement flag
stays false. The test changes no real SQL stage, retention, billing, IAM,
provider account, signing/activation or GKE resource. It reuses source/UI proofs
only where their exact bytes remain relevant; HTTP/image integration does not
claim a new browser-rendering or native deployment pass.

```sh
python3 -m unittest discover -s scripts -p 'test_rehearse_release_runtime.py'
go -C backend test -race ./internal/releaserehearsal ./cmd/release-rehearsal
go -C backend vet ./internal/releaserehearsal ./cmd/release-rehearsal
```

Boundary unit tests do not start Docker, SQL or a provider. Only the explicit
disposable runtime invocation supplies actual application-image evidence.
