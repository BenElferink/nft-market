# Timed broker ingestion qualification

The manual **Render bounded broker qualification** GitHub workflow runs one
existing, immutable broker image as a one-off job on the existing private broker
service. It does not deploy an image, provision a service, configure credentials,
change the persistent broker mode, enable trading or introduce a runtime bypass.
It shares `render-production-delivery` concurrency with image delivery.

## Preparation and admission

Use `prepare` first. It is GET-only and reports key presence and exact target
matches without returning secret values or hashes of keys. Supply the successful
current-main Render delivery run ID. The controller verifies the GitHub run and
its bounded delivery artifact, registry/platform digest, binary inventory, all
five live services, private database identity and inactive configuration. No PR
workflow, non-main dispatch or rerun attempt can execute it.

The source-controlled `scripts/render-broker-qualification-admission.json` ships
**unarmed**. Before a separately reviewed execution, bind original-byte and
metering receipt hashes, evidence bucket, expiry and
fresh cost reserve within the existing qualification allowance. Set the installed
script's `admission_deadline` to the same Unix expiry; it ships as zero. The
controller requires the source script hash to equal the delivered image inventory
and its deadline to match the reviewed descriptor. The recovery
budget forward SQL artifact must exist with its reviewed hash; the remote SQL
receipt must match it. Deploy PR100's runtime/upgrade and remove its one-use
delivery stage before admitting this experiment. Preparation is not permission
to fill these values or run the job.

Configuration is a separate operation. This workflow never writes Render env
vars, files, GitHub secrets or provider credentials. The existing broker needs:

- Matching `UTXORPC_URL` / `UTXORPC_API_KEY`, `OGMIOS_URL` / `OGMIOS_API_KEY` and
  `KUPO_URL` / `KUPO_API_KEY`; `UTXORPC_KEY_HEADER` defaults to `dmtr-api-key`.
  Ogmios is pinned to `wss://cardano-mainnet-v7.ogmios-m1.dmtr.host`, and
  Kupo to `https://cardano-mainnet-v2.kupo-m1.dmtr.host`, exactly matching
  the separately reviewed provider configuration writer.
- `HISTORY_SOURCE=adder`, `NETWORK=mainnet`, the image's `/app/aggro-adder`, and
  the Free provider settings. Kupo is required by the actual engines' startup
  identity proof, even though ingestion uses native Adder originals.
- Its existing restricted broker `DATABASE_URL`, private database TLS host,
  mTLS files, exact broker AWS role/region and archive bucket/prefix. Retain
  `EVIDENCE_ARCHIVE_ENABLED=true`, eviction=false and no emergency Blockfrost.
- Persistent `BROKER_MODE=standby`, both UTxORPC qualification flags=false,
  `MARKET_IS_LIVE=false`, no contract release or signing key.

The byte flag attests compatible original native bytes at the reviewed target;
it does not assert full history coverage. The metering flag uses the accepted
pinned official implementation plus bounded target observations. Deployed
provider version, account billing pipeline and remote physical socket retirement
remain explicitly unproved. The command-local flags admit this bounded use of
the normal runtime; they do not alter the persistent configuration.

## One attempt, bounded work, reliable cleanup

`execute` uses the existing Render API credential only. It refuses other active
jobs and any visible prior job for this one-use experiment. It issues exactly one
job creation POST with the fixed plan `plan-srv-008`. An uncertain response is
reconciled by GET and never retried. Preserve the intent and stop if no exact job
can be identified; do not dispatch another experiment to work around ambiguity.

The image installs the reviewed script as `/app/qualify-broker`; the job command
is exactly that path. No quoted shell payload or dollar expansion crosses the
Render job command parser. The script emits the six non-writable runtime file
hashes, which the controller compares with the authenticated delivery inventory
before accepting evidence. The image itself is admitted before job creation.
The script verifies readable matching mTLS material, the exact AWS identity with
`runtimecheck`, and restricted PostgreSQL18/private TLS/forward-upgrade identity. Secret-file and
OIDC inheritance are tested inside the job, not assumed from environment names.
All provider keys remain in the inherited process environment. PostgreSQL reads
use the inherited URL through libpq environment, never command arguments. These
libpq settings, including read-only `PGOPTIONS`, are scoped to the SQL subprocess;
they never enter the normal broker process.

Only then does the normal broker run for120 seconds under GNU `timeout`, TERM
then KILL after45 seconds. `--preserve-status` distinguishes graceful backend
exit0 from failed cleanup or forced termination; elapsed time must also match
the full120..165-second window. A separate240-second outer timeout bounds the
entire remote script. The provider child retains its own6/7-second cancellation
and exit bounds. GitHub polls for at most600 seconds and cancels only the exact
owned job on error or timeout. An `always()` step independently reconciles cleanup
from immutable local intent/ID receipts. It does not require a still-current main
or unexpired admission to stop its own job. Both cleanup paths read the original
cancel intent; after any uncertain cancellation POST, only GET reconciliation
is allowed. Render removes the job's compute when
the command terminates; this controller never deletes the broker service.

This is the full chain/market/archive supervisor, not the earlier finite12-RPC
test. Shared SQL request limits apply to Kupo requests and UTxORPC unary/open
attempts; Ogmios calls and stream events are counted separately, not subject to
that same five-request counter. The durable6/hour,24/day budget applies to
recovery replacements. Duration, existing session/pull bounds and the reviewed
cost envelope bound this experiment; the counters are not an invoice. Admission
requires a quote no older than24 hours for this exact plan at the conservative
$0.035/hour rate, an explicit provider allowance, and a fixed $1.00 reservation.
That reserve must cover900 seconds of charged-controller time plus the provider
allowance, with the prior ledger plus reserve no greater than$50. Decimal
arithmetic enforces the bound. Current tariff, billing lag and the prior ledger
remain externally reviewed evidence, not a measured invoice from this job.

## Evidence and limits

The wrapper suppresses arbitrary backend output. It retains strictly validated,
job-attributed fixed messages and before/after read-only SQL projections:
checkpoint/hash/watch/covered-slot, job and failure counts, local source/session
ownership, provider counters, archive outbox counts and up to16 exact manifest
locators. Other log text is counted and discarded. A failed run retains its
terminal metadata and any valid bounded evidence; it never becomes success just
because compute terminated.

Acceptance requires the exact job/image/config, successful runtime preflight,
graceful bounded exit, checkpoint advance, unchanged watch identity where already
present, no new queue/archive failures, no remaining local source/session owner,
and unchanged persistent services/database configuration. Successful archive
outbox completion means the existing archive worker wrote and read back exact
object versions before SQL completion. Zero selected evidence is zero object
delivery proof; the manifest sample is not a complete listing when the count is
larger. SQL checkpoint advance alone does not attribute each commit to native
versus the existing authenticated Ogmios fallback, and is reported accordingly.

The run does not prove full history, populated marketplace/API coverage, ongoing
capacity, remote socket destruction, invoice units or trading readiness. It starts
at the existing durable point (fresh mainnet authenticates the last Allegra point
and then processes Mary); it does not substitute a recent checkpoint. No SQL
rewind or rollback of committed projections is performed after the job ends.

Offline checks: `python3 -B -m unittest discover -s scripts -p 'test_render*.py'`
and `sh -n scripts/render-broker-qualification-remote.sh`. These mocks and the local shell environment regression make no
provider, Render, AWS or database calls; real preflight and ingestion remain an
explicitly admitted GitHub operation.

The SQL boundary also has a real disposable PostgreSQL18 regression:

```sh
python3 scripts/qualify-broker-sql.py --upgrade-sql /path/to/reviewed/provider-recovery-budget-v1.sql --receipt /tmp/broker-sql-proof.json
```

It requires the already available official `postgres:18.4-bookworm` image and
local Docker access. The supplied forward artifact must match the fixed reviewed
SHA; this preparation branch does not copy the separate upgrade into its source.
The fixture installs the unchanged baseline/grants and forward SQL in an isolated
internal network, then executes every extracted preflight/snapshot query with the
actual restricted broker login using TLS/SCRAM. It verifies nonzero metrics,
active and expired-but-owned sessions, released/other-network exclusion and
continued denial of the underlying table. Metrics come only from the already
granted `operations.provider_admission_metrics()` function. No grant is expanded.
The fixture constructs the exact forward receipt table/SELECT grants as owner;
it does not claim to test the separate Go upgrade command or native Render.
Owned container/network removal is checked before a success receipt is written.
