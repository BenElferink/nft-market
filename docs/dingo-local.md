# Dingo local qualification

**Decision, 2026-10-24: qualify for local development; defer production.**
Dingo is outside Aggro's mainnet launch, HTTP/worker cutover and GKE retirement
paths. A later production proposal needs independent ledger/provider parity,
bounded soak and recovery, upstream support and measured total economics. There
is no production provisioning or activation implied by this local setup.

The [upstream warning at the pin](https://github.com/blinklabs-io/dingo/blob/8d3796436788d4d05f11abc3a27ad51bf4a15895/README.md)
continues to limit block-production use to testnets/devnets. The test network's
forger uses bundled **public test** credentials, never a wallet or real funds.
No wallet signature, managed-provider probe, cloud resource or hosted CI is
needed here. SQL marketplace projections/history/search and selective evidence
storage remain necessary with either a managed provider or an owned node. An
owned chain service and its required indexes run continuously; they do not scale
to zero with visitor traffic.

## Pin and isolation

| Component | Qualified selection |
| --- | --- |
| Dingo | `v0.87.1`, released 2026-10-22, commit `8d3796436788d4d05f11abc3a27ad51bf4a15895` |
| Go module checksum | `h1:72w7WCo1EaZzJV3HS512kfqjPSewtWCKGviekgPtDVw=` |
| Upstream Go declaration/toolchain | `1.26.8` / `1.26.10`; local checks use `1.27.3` |
| Dingo graph | gOuroboros `0.213.11`, Plutigo `0.9.10`, UTxO RPC codegen `0.19.2` |
| Released executable build | Go `1.26.10`, `dingo_extra_plugins`, expected revision with `vcs.modified=true`; release digest verification is not a clean-source reproducible-build proof |
| Released executable tested | macOS ARM64; exact archive and executable SHA-256 in [`pin.json`](../deploy/local/dingo/pin.json) |
| Disposable storage | Dingo's Badger blob + SQLite metadata stores; no Aggro PostgreSQL instance |

The [upstream manifest](https://github.com/blinklabs-io/dingo/blob/8d3796436788d4d05f11abc3a27ad51bf4a15895/go.mod)
is a third profile, separate from both `backend/go.mod` and
`backend/compat/adder/go.mod`. Do not combine these graphs with `go.work`,
`replace`, vendoring or backend imports. `backend/compat/dingo/go.sum` freezes
its resolved dependencies. This module has no production caller, source flag,
server, migration or change to browser/OpenAPI behavior. Existing PR51 action,
venue, accounting and original-evidence restrictions in the
[provider contract](chain-provider-evidence.md) still apply.

The frozen `provider.LedgerQueries` seams map to tip/protocol and exact-outref
queries; `Evaluator`/`Submitter` map to their corresponding response checks;
`ChainSource` and `evidence.Reader` require original blocks/components plus
checkpoint, fence and rollback semantics. This qualification compares those
contracts at the byte/response boundary. It does not wire a Dingo implementation
into any Aggro provider seam or broaden the existing datum-only reader.

## Reproduce the actual local process checks

Run from the repository root with Python 3 and the tested macOS ARM64 platform.
The explicit fetch step needs network access to the pinned public GitHub release;
the qualification step uses only loopback and disposable local state.

```sh
# The destination must not already exist. Archive and binary are checked
# before the executable is written; no installation or global package change.
python3 deploy/local/dingo/fetch.py /tmp/aggro-dingo-v0.87.1

# The receipt file must also be new. The private devnet is removed on exit.
python3 deploy/local/dingo/qualify.py \
  --binary /tmp/aggro-dingo-v0.87.1/dingo \
  --receipt /tmp/aggro-dingo-receipt.json

# Run the separate pinned Go module and selected upstream tests explicitly.
# Use Go 1.27.3 and a disposable module/build cache if the normal cache is read-only.
DINGO_LOCAL_RECEIPT=/tmp/aggro-dingo-receipt.json \
  sh deploy/local/dingo/test.sh
# DINGO_GO=/absolute/path/to/go may select the installed toolchain.
```

`qualify.py` verifies the executable digest and version before starting it. It
refuses occupied ports (3000, 3001, 3002, 8080, 9090, 12798 and 1442), disables
ambient proxy/provider environment, creates its own temporary working directory,
and stops only its owned wrapper/node process groups. The bundled `devnet` command initially
binds loopback, disables peers and generates network magic **42**. Its first run
sets genesis about 30 seconds ahead; readiness is bounded at 80 seconds. This
is deterministic in fixture allocations and assertions, not identical genesis
timestamps or block hashes between separate networks.

The first process forges a block, reads the faucet's one 900,000-test-ADA output,
fetches the same block/output through both UTxO RPC versions, and rejects malformed
evaluation/submission requests. After graceful shutdown, the runner enables only
the local Blockfrost, UTxO RPC and Kupo API providers in the generated private
configuration, restarts the **same** stores, and verifies saved block identity,
byte equality, unchanged faucet UTxO, Kupo Value/outref, invalid-filter rejection
and global-pattern semantics. The configuration, generated public test keys,
socket, logs and stores are removed even when a check fails. A graceful shutdown
exceeding 40 seconds is a failed check, followed by bounded cleanup of all owned
process groups. Separate test processes exercise a TERM-resistant child and an
already-exited wrapper; these are cleanup regressions, not Dingo parity evidence.

The JSON receipt contains only local block/output bytes, public identities and
check results. It is evidence transport for `TestDingoProcessOriginalBytes`,
not a production provider receipt or an archive. Without
`DINGO_LOCAL_RECEIPT`, that one Go test explicitly skips; the public PR51 original
fixtures still run offline. Other executable platforms have not been qualified;
the fetch/runner deliberately pins the tested macOS ARM64 asset. Source/module
checks are separately reproducible on supported Go platforms.

## Capability and evidence matrix

“Process” below means the actual released Dingo binary above. “Ledger fixture”
means pinned Dingo code using disposable real storage and seeded ledger state;
it does not mean a second node, live network or consensus fork. “Source” means
interface inspection only. The [API composition](https://github.com/blinklabs-io/dingo/blob/8d3796436788d4d05f11abc3a27ad51bf4a15895/api/utxorpc/utxorpc.go)
registers both API versions; beta aliases alpha handlers except `ReadState`.

| Capability | Evidence and boundary |
| --- | --- |
| Relay/node-to-client | Source supports chain following and node-to-client roles. Private devnet listeners start on loopback; reference-node interoperability, production relay operation and soak are untested. |
| Tip and protocol parameters | Process Blockfrost tip plus CBOR-header hash comparison; selected upstream real-ledger Connect `ReadTip`/`ReadParams` checks in both API versions. Not full protocol/era parity. |
| Exact outref/UTxO Value | Process `ReadUtxos` in both versions, exact output-CBOR/parsed coin/address comparison, Kupo and Blockfrost comparison, retained after restart. Genesis allocations are synthetic devnet state, not original historical transaction envelopes. Missing-key batch failure is covered by upstream real-ledger tests. |
| Original block evidence | Process alpha/beta `FetchBlock` returns identical, **unwrapped** stored block CBOR; the codec authenticates slot/header hash. PR51's fixed public mainnet block/body/transaction/datum fixtures are an additional offline codec comparison, not blocks ingested into this private network. |
| Transaction originals | Source `ReadTx` extracts a transaction from a block and calls `tx.Cbor()`. This may assemble an envelope. It cannot establish an observed original standalone transaction; retain original block and exact component slices. |
| Datum lookup | Source attaches stored `RawDatum` and returns NotFound when unavailable. Real-process absent datum fields remain null; noncanonical preimage hashing is tested offline. An actual noncanonical datum ingested/retrieved through this process remains untested. |
| Evaluation | Process rejects malformed CBOR. Upstream real-ledger Connect evaluates a fixed fixture and returns either execution units or explicit report errors. Purpose/index are present in source; successful Aggro/PR51 script-budget parity on the devnet is untested. HTTP 200 alone is not evaluation success. |
| Submission | Process rejects malformed CBOR without a reference. Upstream success test uses a no-op validator: it tests mempool/API response plumbing, not valid ledger acceptance. No signed wallet submission, propagation or inclusion is qualified. Body-hash response is not confirmation. |
| Restart | Process reopens the same Badger/SQLite stores; saved block/output bytes survive. Pinned real-storage ledger test also persists/reopens treasury state. No crash/restart soak or full-node recovery-time claim. |
| Ledger rollback | Selected real-storage Dingo ledger tests restore consumed UTxOs, refuse missing-ancestor/prune-floor rollback, and exercise undo/truncation ordering. Connect test emits retained-point Reset with original Apply bytes. A full process peer-induced consensus fork and combined Aggro replay remain untested; restart/reset is not rollback. |
| Kupo-compatible API | Process match/outref/Value and filters qualified with API storage and explicit port. It indexes globally: pattern PUT returns `["*"]`, it does not install a selective index; deletion fails. Missing datum/script behavior has unit-harness coverage. Full Kupo API/consumer parity is untested. |
| Beta parsed fields | Beta-only parsed `Tx.Votes` / `TxOutput.OriginalCbor` cannot be populated by the alpha encoders behind the beta aliases. Use verified native bytes; do not infer evidence completeness from an available beta route. |

Producer-specific byte wrapping matters: pinned
[Adder 0.45.0's mapper](https://github.com/blinklabs-io/adder/blob/be2e6f75307b50ef31af06ac1ba548056ca0c3d9/input/utxorpc/mapper.go)
decodes `NativeBytes` as an NtC `WrappedBlock`; Dingo's
[block conversion](https://github.com/blinklabs-io/dingo/blob/8d3796436788d4d05f11abc3a27ad51bf4a15895/api/utxorpc/blockref.go)
attaches unwrapped stored CBOR. The receipt test freezes that incompatibility.
Do not point the current Adder adapter at Dingo or guess encodings in an
authoritative decoder. Missing bytes, missing UTxOs/datums and failed report
results stay unavailable; no protobuf/JSON reconstruction or known-empty fallback.
Deep rollback of Aggro's committed evidence still requires its existing explicit
recovery gate, regardless of what Dingo itself can rewind.

The [Kupo implementation](https://github.com/blinklabs-io/dingo/blob/8d3796436788d4d05f11abc3a27ad51bf4a15895/api/kupo/handlers.go)
supports `/matches`, datum/script lookup, checkpoints, metadata and health.
Request `Accept: application/json;asset-quantity=string` for string native-asset
quantities; consumers must preserve integer precision. API storage mode keeps
additional witness/script/datum/redeemer data but is not itself proof of each
required capability or the original bytes required by Aggro.

## Companion products

| Product | Verified purpose and current decision |
| --- | --- |
| [Tx Submit API](https://github.com/blinklabs-io/tx-submit-api) | HTTP CBOR submission forwarded over Ouroboros LocalTxSubmission to an owned node. Potential HTTP boundary after separate exact-byte, rejection/ambiguity, validation and confirmation checks; no companion was installed or exercised here. Dingo already exposes its own submission API. |
| [Cardano Node API](https://github.com/blinklabs-io/cardano-node-api) | Archived 2026-10-05 and explicitly retired. Its README directs new integrations toward Dingo APIs or Haskell-node `cardano-rpc`. Do not add it as a maintained dependency. No companion runtime/parity test occurred. |
| Dingo built-in Kupo provider | Explicit API-mode listener on a nonzero port. Qualified subset above; global indexing and unsupported selective-pattern operations must remain visible. |
| Standalone Kupo/Ogmios or other indexes | Additional continuous processes/storage if a future design needs uncovered interfaces; no necessity, parity or resource sizing is inferred here. |

## Dependency audit limits

The exact macOS release binary continues to report
[GO-2026-5932](https://pkg.go.dev/vuln/GO-2026-5932) against
`golang.org/x/crypto v0.58.0`. The deprecated OpenPGP packages are unmaintained,
unsafe by design and have no fixed version. The advisory remains unsuppressed;
this is **not a clean binary audit** or a demonstrated devnet/API exploit.

The discrepancy is a scanner precision limit. The stripped release (`-s -w`)
provides 193 modules but **no package/symbol inventory** to `govulncheck`.
[Pinned scanner fallback](https://github.com/golang/vuln/blob/v1.9.0/internal/vulncheck/binary.go#L107)
then assumes advisory packages/symbols for affected modules; its wildcard frames
are synthetic placeholders, not recovered executable functions. Binary package
presence and call reachability therefore remain **unknown**, rather than absent
or proved reachable. A fresh bounded binary scan emits 15 records for this
advisory. JSON mode exits **0 despite those findings**; offline text conversion
of the same JSON exits **3**. Neither exit0 nor a wildcard is a clean/reachable
binary result.

The release was built with **Go1.26.10, darwin/arm64, CGO0,
`dingo_extra_plugins`, PGO**, the pinned revision and `vcs.modified=true`.
Aggro's Go1.27.3 upgrade does not rebuild this executable. The pinned source
archive matches all 3413 regular files and its in-tree testdata symlink. Under
Go1.27.3 with the release target/tags, an offline import inventory has 1467
packages, no deprecated `golang.org/x/crypto/openpgp` packages, and 17 maintained
ProtonMail OpenPGP packages via SOPS. The core inventory has 796 packages and no
SOPS/OpenPGP fork. These are source import inventories, **not a source call-graph
scan or Go1.26.10 reproducible binary rebuild**. Dirty/PGO release metadata keeps
the source-to-executable proof gap open. The earlier ten-minute source scanner
timeout remains no result, never a pass. Pinned upstream's
[unreachable-advisory comment](https://github.com/blinklabs-io/dingo/blob/8d3796436788d4d05f11abc3a27ad51bf4a15895/.github/workflows/go-test.yml#L230)
uses its own source workflow (scanner v1.8.0), not this v1.9.0 binary receipt.

The local disposition permits only the qualified disposable Badger/SQLite
profile, loopback with no peers, and no real secrets or KMS/SOPS configuration.
SOPS cloud paths belong to optional extra plugins and require explicit KMS
environment; the local runner passes neither. This bounded disposition leaves
binary reachability `needs_review` and production deferred. It installs no
advisory suppression or backend/Adder/Dingo module change. Any later production
proposal must resolve its selected executable, features and secret-handling
exposure explicitly. Qualification history remains in NFT-185; discrepancy
resolution and exact receipts belong to
[NFT-207](https://linear.app/yulegent/issue/NFT-207/resolve-dingo-release-binary-openpgp-audit-discrepancy).

### Reproduce the static audit receipt

[`audit.py`](../deploy/local/dingo/audit.py) reads artifacts and metadata; it never
starts Dingo, SOPS, KMS or a provider. Supply the exact release archive/binary and
matching source archive/tree plus cached dependencies. Missing inputs fail
instead of downloading modules or starting a source compilation. The selected
Go1.27.3 SDK and locally source-built scanner are separate from the release's
Go1.26.10 build. [`audit-pin.json`](../deploy/local/dingo/audit-pin.json) freezes the
source archive SHA-256, scanner module checksum, inspected fallback source, and
reviewed macOS ARM64 scanner executable SHA-256. The local scanner's Go metadata
says `(devel)` and JSON reports `v0.0.0`; its verified source is v1.9.0, not an
official prebuilt scanner release.

To prepare that scanner from the cached v1.9.0 module, use the exact Go1.27.3 SDK
and a **new private scratch directory**. This bounded build compiles the scanner,
not Dingo; it fails offline if dependencies are missing. Replace the input paths:

```sh
python3 - /absolute/go1.27.3/bin/go /absolute/module-cache \
  /absolute/build-cache /absolute/new-private-scratch <<'PYBUILD'
import os, pathlib, subprocess, sys
sdk, modules, cache, scratch = map(pathlib.Path, sys.argv[1:])
scratch.mkdir(mode=0o700)  # Refuse an existing directory.
env = {'PATH': os.defpath, 'HOME': str(scratch), 'TMPDIR': str(scratch),
       'GOENV': 'off', 'GOWORK': 'off', 'GOTOOLCHAIN': 'local',
       'GOPROXY': 'off', 'GOSUMDB': 'off', 'GOMAXPROCS': '2',
       'GOMODCACHE': str(modules), 'GOCACHE': str(cache),
       'GOOS': 'darwin', 'GOARCH': 'arm64', 'CGO_ENABLED': '0'}
subprocess.run([str(sdk), 'build', '-mod=readonly', '-trimpath',
                '-o', str(scratch / 'govulncheck'), './cmd/govulncheck'],
               cwd=modules / 'golang.org/x/vuln@v1.9.0', env=env,
               check=True, timeout=120)
PYBUILD

python3 deploy/local/dingo/audit.py \
  --binary /absolute/dingo --archive /absolute/dingo-release.tar.gz \
  --source /absolute/pinned-source --source-archive /absolute/source.tar.gz \
  --go /absolute/go1.27.3/bin/go \
  --govulncheck /absolute/new-private-scratch/govulncheck \
  --modules /absolute/module-cache --cache /absolute/build-cache \
  --receipt /absolute/new-audit-receipt.json --scan-binary

python3 -B -m unittest discover -s deploy/local/dingo -p 'test_*.py'
```

The two offline import commands and optional binary scan each have a 60-second
bound; extraction has 30 seconds and offline conversion 10. `--scan-binary`
explicitly permits only the official public vulnerability-database refresh.
Without it, the receipt records `performed=false`, not a scanner pass. A recorded
disposition deliberately exits **3** with `binaryAuditClean=false`,
`productionReady=false` and null binary package/reachability fields. Exit1 means
incomplete evidence; a new advisory, changed artifact, available symbol inventory
or changed source imports requires a new review. The receipt must be new.

## Economics and production decision

The selected account baseline from NFT-181/canonical P-NFT-13 is Demeter **Free**:
1 Ogmios connection and 5 requests/second each for Kupo and UTxO RPC, with selected
price USD0 while eligible. This run does not re-probe that account. Continuing
eligibility/renewal/expiry is unknown; preserve the operator decision before any
paid switch. The [current Free program](https://demeter.run/free-tier) requires
enrollment to retain access and periodic review; it is not guaranteed perpetual
production capacity.

| Cost/recovery component | Managed Free baseline | Future self-hosted node |
| --- | --- | --- |
| Provider fee | USD0 while the selected Free tier remains eligible | Avoided provider fee starts at USD0; fallback may still be required |
| Chain compute | Managed upstream | 730 monthly hours of node capacity plus continuous companions; benchmark CPU/RAM and catch-up separately |
| Chain disk/indexes | Managed upstream | Measured retained chain + API metadata/UTxO indexes, growth, IOPS/headroom and temporary upgrade/recovery space |
| Recovery/backup | Provider responsibility plus Aggro's own recovery | Node snapshots/backups, restoration, corruption/rollback and upgrade rehearsal; measure RPO/RTO and catch-up |
| Traffic/fallback | Existing provider/network allowances | Regional chain sync, peer/API egress, backup traffic and retained managed fallback |
| Operator effort | Enrollment/quota/incident handling | Patch/upgrade cadence, security, monitoring, disk growth and on-call recovery |
| Aggro SQL/archive | Required | Still required; not a savings line |

A useful comparison is
`node compute + disk/indexes + backups + traffic + fallback + operator work`
versus measured managed fees avoided. All local node full-chain resource inputs
are **unmeasured**, so this qualification assigns no invented monthly node price,
full-index forecast or break-even date. With a zero selected provider bill, there
is no demonstrated provider-spend saving to offset an additional node. Compare
freshness, outage recovery and quorum/throughput needs as well as cost.

If an operator later chooses Flexible, the
[current rate card](https://demeter.run/pricing) publishes USD0.30/100,000 units
for Ogmios messages and Kupo/UTxO RPC requests with no minimum. For example, one
million **billable units** is USD3, before other costs. Resolve stream/reconnect
metering coefficients and actual account limits first; a request count does not
establish message/event charges. Paid 5-connection/20-request limits are not the
selected Free limits, and a public price is not spend authorization.

Production remains deferred until a later explicit proposal supplies supported
roles, independent reference-provider parity on required evidence and transaction
failure/success cases, a bounded fork/restart/corruption/upgrade soak with measured
recovery, complete node/companion cost measurements, and an approved fallback.
This decision leaves no mainnet date and creates no launch dependency. Local
unverified positive-signing, process-fork and production-parity cases above stay
explicit gaps; source tests cannot close them.
