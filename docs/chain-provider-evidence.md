# Chain provider and original evidence contract

This reference freezes the PR51 compatibility boundary at
`24a47d69cd1db674d57e6e9b444d94ed677cff3f` and defines the internal adapter
contracts used by the gated chain and evidence implementations. The rebuilt Render broker requires Adder ingestion; public OpenAPI and browser
construction retain their existing semantics. Shared provider admission, the Adder bridge, archive
storage/retention and combined worker implement separate parts of this contract;
source availability does not qualify or activate a production target.

See [provider admission](provider-admission.md), [Adder source](adder-source.md),
[selective evidence archive](evidence-archive.md),
[continuous worker](continuous-worker.md) and [local Dingo qualification](dingo-local.md)
for configuration, verification commands, supported limits and recovery behavior.
Cloud hosting and activation remain separately gated.

## Dependency profiles

Keep these **separate Go modules**. Do not combine them with `go.work`, a backend
import, `replace`, vendoring or a local patch to make a failing graph compile.

| Profile | Go declaration / tested runtime | Adder | gOuroboros | Plutigo | UTxO RPC SDK / codegen |
| --- | --- | --- | --- | --- | --- |
| `backend/go.mod` | 1.27.3 / 1.27.3 | absent | 0.210.0 | 0.8.0 | absent / 0.19.2 |
| `backend/compat/adder/go.mod` | 1.27.3 / 1.27.3 | 0.45.0 | 0.204.1 | 0.6.1 | 0.1.0 / 0.19.2 |
| `backend/compat/dingo/go.mod` (local only) | 1.27.3 / 1.27.3 | absent | 0.213.11 | 0.9.10 | absent / 0.19.2 |

The Adder compatibility module pins the released graph and contains the
`cmd/aggro-adder` process bridge. The backend launches that configured executable
through private pipes, retaining a byte boundary between dependency graphs.
The bridge replaces the stock lossy UTxO RPC input with demand-driven original
block delivery and blocking output. Render requires this adapter but refuses unqualified endpoints; it does not
qualify a production provider. Each module's `go.sum` pins its resolved graph.
Adder 0.45.0 is commit `be2e6f75307b50ef31af06ac1ba548056ca0c3d9`, module checksum
`h1:rhV8sZpItTV7gnip8+BGQ56y2ZFzdLHT44rBR5gcf6c=`.
The Dingo 0.87.1 profile has no production caller; its selected local coverage,
upstream runtime, release-binary audit gap and production deferral are documented
in the [local qualification](dingo-local.md).

Upstream [Adder's manifest](https://github.com/blinklabs-io/adder/blob/be2e6f75307b50ef31af06ac1ba548056ca0c3d9/go.mod)
requires Go 1.26.0; its gOuroboros/Plutigo/SDK profiles require Go 1.25.7 and
codegen requires 1.25.0. Backend gOuroboros 0.210.0 requires Go 1.26.5 and
Plutigo 0.8.0. Our 1.27.3 runtime satisfies both separate profiles.

A direct Adder 0.45.0 import with backend gOuroboros 0.210.0/Plutigo 0.8.0
**fails compilation** in `event/governance.go:700`: `epoch` is `uint64` where
Adder expects `uint`. Go minimum-version selection does not prove API
compatibility. The newer inspected Adder commit
`b59d22b7c1cf92b030812017b7b16b29859b4dec` requires gOuroboros 0.213.7 and
Plutigo 0.9.7 plus intervening lifecycle changes. It is not qualified here.
A downstream in-process integration must qualify a coherent upgrade through the
same byte, Plutus and transaction regressions. A separate adapter may instead
pass original bytes through the frozen versioned boundary to the current backend
codec. The isolated module is not a production approval for either approach.

The backend pins `golang.org/x/net` 0.62.0, the first fixed version for
[GO-2026-6866](https://pkg.go.dev/vuln/GO-2026-6866) (`html.Render`) and
[GO-2026-6860](https://pkg.go.dev/vuln/GO-2026-6860) (`html.Parse` and its
variants). Production imports use HTTP header validation/IDNA; the local console
fixture uses the bounded HTML tokenizer, not those affected functions. Keep the
patch even though the affected functions are not called by the current backend.

`golang.org/x/crypto` 0.58.0 remains required for supported cryptographic
packages, including BLAKE2b, Argon2 and PBKDF2. Its
[GO-2026-5932](https://pkg.go.dev/vuln/GO-2026-5932) advisory applies to the
unmaintained `openpgp` package family and has no fixed version. The backend's
resolved production and test import graph contains none of those packages;
Go 1.27.3 with `govulncheck -test -show verbose ./...` reports no affected
symbols or imported packages, while retaining this module-level finding.
This is a non-imported dependency disposition, not a fixed-library or clean
module-inventory claim. Recheck it whenever imports or dependencies change.
These backend results do not cover the separate Adder graph or override the
Dingo release-binary audit limitation documented in its local qualification.

## Producer and consumer map

| Boundary | Current producer / retained state | Consumers and limits |
| --- | --- | --- |
| Authoritative history | `provider.Session` → `indexer.pullHistoryBlocks` → `ParseBlock`/`decodeHistoryTransaction` | `decodeHistoryBlock` and `reduceHistoryBlock`, catalog, loyalty, market settlement; source network/intersection, stable prefix and job fence are required |
| Fresh ledger | `provider.Client.Resolve`, `ResolveAddresses`, `Protocol`, `Tip` | API chain/ownership routes, `transactions.Service`, fee authorizer and historical-source live-outref checks; archive/index availability never substitutes for a live ledger check |
| Evaluation | `Client.Evaluate` via Ogmios | API and private transaction validator; purpose/index and exact unsigned CBOR remain bound to the transaction |
| Submission | `Client.Submit` | Private validator after wallet-witness/fresh-ledger checks; durable candidate and body hash survive an ambiguous response; no automatic re-signing |
| Datum preimage | `Client.Datum` validates exact hash-bound bytes from existing providers; `chain_history_datums.cbor` | Cardano decoders, indexer repair, APIs and transaction continuations; current `ReadEvidence` supports only this existing datum capability |
| Retained settlement | `chain_history_outputs.body`, `chain_history_transactions`, raw member tables | `cnft_settlement`, `tokenriot_settlement`, JPG/venue Value settlement, store views/volume; unavailable evidence cannot authenticate a sale |
| Required Render native source | `provider.ChainSource`/`ChainStream` with the isolated Adder bridge | Original NativeBytes, exact point, bounded pull and commit acknowledgement; target capability and provider gates apply |
| Original retrieval | `evidence.Reader`, `Payload`, `Locator`, selective SQL outbox and private archive | Only authenticated captured originals are available; absent block/transaction originals remain `ErrUnavailable`, never reconstructed bytes |

`transactions.Provider` composes `LedgerQueries`, `DatumReader`, `Evaluator` and
`Submitter` plus its existing `ByUnit` discovery method. Its method set is
unchanged. `ByUnit` is candidate discovery; consumers still resolve the exact
outref against the live ledger before signing. API/indexer/authorizer retain
concrete clients where they require configuration, admission and legacy methods.

## Byte identity and completeness

`evidence.Payload` schema 1 carries a network/kind/hash key, bounded original
CBOR, SHA-256 and provenance. Hash means block-header hash for blocks, datum hash
for datums and transaction **body** hash for transaction/component payloads.
Capture copies bytes and validates shape/integrity; it does not establish source
trust, chain membership, body/header authentication or expected provenance.
Readers must compare the requested key and trusted manifest digest/provenance,
then use the pinned codec to authenticate ledger identity before use. Recomputing
a checksum from attacker-controlled bytes and metadata is not authentication.

Nil/missing evidence remains unknown; a successful empty payload is invalid.
Bytes are never rebuilt from JSON, semantic Plutus values, current configuration
or UTxO RPC protobuf. JSON/base64 can transport already captured bytes only.
Payloads are bounded at 8,000,000 bytes (the existing history-pull budget); datum
lookup retains its existing 100,000-byte limit. Transport adapters must reject
oversize input before decode/allocation, account for total buffered bytes and
bound decompression. These bounds do not raise public request limits.

Block CBOR generally stores separate transaction-body, witness and auxiliary
arrays. gOuroboros `block.Transactions()[i].Cbor()` may assemble a standalone
transaction envelope even when all component CBOR is retained. Preserve the
original block plus exact component slices/offsets and original transaction
ordinal. A synthesized envelope is not an original `transaction` payload.
Only a separately observed original standalone wire envelope qualifies for that
kind. Missing auxiliary data and a known CBOR `null` auxiliary item are distinct.
Never infer phase-2 success from the reconstructed container; use the block's
invalid-transaction indices/outcome.

### PR51 fields that adapters must preserve

| Evidence | Frozen meaning / unknown behavior |
| --- | --- |
| Original datum bytes/hash | Hash original preimage, including nonminimal integer/general-constructor/indefinite encodings; semantic decoding never replaces it |
| Source outref and complete Value | Exact transaction hash/index, address, ADA and every native unit/quantity; retain large integers as decimal strings/`json.Number`, never float64; incidental assets/refunds are not traded members |
| Spending inputs | Complete canonical ledger order: transaction hash then numeric output index; spend redeemer index binds to that list, including non-script funding; SQL NULL means unavailable, `[]` means known empty |
| Reference inputs | Preserve the supplied retained list and full source identities; PR51's Ogmios decoder does not sort that list. A native adapter must derive the ledger reference-set order from original CBOR/ledger rules for script contexts, never from map iteration or filtered outputs. NULL is not `[]` |
| Body signers | Exact required-extra-signatory hashes, distinct from all vkey witnesses; missing historical signers remain NULL, known empty is `[]` |
| Redeemers | Purpose plus numeric index: spend pointers refer to the canonical spending list, mint pointers to sorted mint-policy IDs; retain original CBOR. Spend and mint index zero are different pointers. NULL differs from `{}` |
| Mint/burn | Every unit and signed ledger quantity, including negative burns; no current aggregate-supply substitution. NULL differs from `{}` |
| Validity | Ledger Word64 slots, lower inclusive/upper exclusive; known `{}` means unbounded, SQL NULL means unavailable. No wall-time reconstruction or rounding |
| Configuration creation | Original reference-output Value, datum and creation slot/transaction ordinal; later spend ordinal; same-block creation precedes use and use precedes spend. Never substitute current configuration |
| Ledger position | Slot, header hash, block height and original transaction ordinal; excerpts retain provenance and must not claim full-block coverage |
| Raw order memberships | Canonical source order plus offered/requested/policy wildcard quantities in `market_order_members`, `sale_members`, `activity_members`; representative display NFT is not the whole order or proof of global NFT supply |
| Actual ledger fee | Canonical successful transaction's bounded Word64 fee; missing fee is NULL. Input-minus-output may contain deposits/withdrawals and cannot establish this fee |

Successful canonical Ogmios bodies may omit known-empty protocol fields under
that producer's existing wire contract; old SQL NULLs and incomplete external
observations have no such inference. Failed phase-2 transactions consume only
collateral/return; ordinary mint, signers, references and settlement evidence do
not become successful action proof. A provider replacement must satisfy these
existing distinctions, not normalize every missing field to an empty container.

Basket and native prices remain order-scoped. They cannot become singleton ADA
floors, sales or volume. Complete refunds, protocol/royalty/service obligations,
minimum-output funding and actual fee stay separate; missing evidence suppresses
price/accounting recognition. The exact deployment/action/composition restrictions
in [third-party venues](third-party-venues.md) remain authoritative. All new
listings/offers remain Aggro-only; Tokhun/Crashr remain disabled.

## Cursor, fence and rollback handoff

`provider.Checkpoint` carries network, existing watch hash, contract schema,
ordinary block point/height, covered slot and the durable job ID/claim token.
Origin is `Point=nil, Height=-1`.
On a new claim, load the durable resume point but attach the new current fence;
never reuse a previous leader's persisted claim token as ownership. `CoveredSlot` can advance over a stable empty
interval; it does not invent a header hash. Keep the current **2160-slot**
confirmation rule, ancestor/height/slot checks and Byron EBB handling. Resume the
last ordinary point across EBBs; a boundary has no invented ordinary slot.

Open/reconnect/failover must prove the configured network and intersect that
exact durable slot/hash, using the same checkpoint on verified Ogmios fallback.
Watch/schema incompatibility is an explicit recovery gate, not permission to
change the production watch fingerprint or trigger replay.

One source leader owns a non-expired durable fence. Under the existing
`queue.Commit`/cursor locking pattern, compare job ID, monotonically increasing
claim token, lease expiry and prior cursor inside the same SQL transaction that
writes all ledger effects, selective evidence, durable queued jobs and checkpoint.
Finish the bounded read before waiting for SQL locks; perform no network I/O
inside the transaction. Current Ogmios pulls close their transport before commit.
A future long-lived adapter must pause reads/release per-pull admission while
waiting for SQL without destroying the logical delivery acknowledgement handle;
logical `ChainStream.Close` is final shutdown, not the per-pull release.
Acknowledge only after commit. A crash or lost acknowledgement resumes/replays
idempotently from SQL;
an expired/stale leader cannot commit or acknowledge. Queue/source implementations
remain owned by NFT-184/188; a fence value alone is not enforcement.

A backward `ChainEvent.RollbackTo` always names the **retained ancestor**, nil for
origin. Rollback of an uncommitted buffered suffix discards that suffix; rollback
crossing committed evidence freezes affected work and preserves the existing
loyalty suspension/operator recovery behavior. Do not silently rewind committed
rows, accept current UTxOs as historical evidence or automatically replay.

Pinned Adder limitations that the authoritative adapter must address:

* FollowTip NativeBytes contains NtC-wrapped original block CBOR. Require it and
  explicitly unwrap/validate the block type. Protobuf fallback and WatchTx Apply
  are incomplete evidence paths and must fail closed for authoritative ingestion.
* UTxO RPC Undo names the **removed block**; Reset names the retained point; Tip
  describes the state after the action. Adder's normalized rollback event merges
  Undo/Reset and loses Tip. Preserve raw action/post-action tip before mapping;
  never install the Undo block header as a resume checkpoint.
* Adder transaction JSON omits ledger/witness objects. Its transaction CBOR may
  be synthesized from block components. Event JSON is not an evidence archive.
* The 2,048-event buffer has no byte bound, commit acknowledgement, durable cursor
  advancement or fence. Reconnect uses configured intersections. Lossy pipeline
  observers and best-effort shutdown cannot carry authoritative writes.

Sources: pinned [mapper](https://github.com/blinklabs-io/adder/blob/be2e6f75307b50ef31af06ac1ba548056ca0c3d9/input/utxorpc/mapper.go),
[stream](https://github.com/blinklabs-io/adder/blob/be2e6f75307b50ef31af06ac1ba548056ca0c3d9/input/utxorpc/utxorpc.go),
[transaction events](https://github.com/blinklabs-io/adder/blob/be2e6f75307b50ef31af06ac1ba548056ca0c3d9/event/tx.go).

## Archive locator and schema ownership

`evidence.Locator` names a private bucket/object and immutable version, one
record's compressed range (`Offset`, `Length`), bounded uncompressed length,
compression, payload SHA-256, manifest SHA-256, schema, key and provenance.
Schema 1 uses individually gzip-compressed records, a maximum 16 MiB uncompressed
pack and the payload limit above. Validate the configured private bucket/object allowlist and immutable version.
Check uint64 range overflow/object bounds,
version, decompression bounds, checksums, network, kind/hash and provenance
before returning bytes. Unknown locators, missing objects, corruption and
unsupported schema/codecs fail closed, preserving unknown evidence. Never follow
an arbitrary URL from a row, log signed URLs or fetch another version.

NFT-186 owns transactional SQL outbox and immutable pack/manifest implementation;
NFT-187 owns verified read-through, dependency pins and retention. Object I/O
stays outside SQL transactions. Eviction requires verified object/manifest,
successful backup covering the manifest, demonstrated restore, and dependency
pins rechecked under lock immediately before the conditional SQL update. Retain
live/unspent orders, configurations and pending/replay/repair dependency closure.
Searchable normalized history, memberships, accounting/loyalty, cursors and
rollback protection remain in SQL. Referenced versions outlive every row and
retained backup; no age-only deletion.

The original freeze added no migration. Transactional 024–026, concurrent
`027_market_order_owner_key.sql`, transactional 028–029 and all existing concurrent
indexes remain byte-identical; `evidence/testdata/pr51.json` pins their SHA-256s.
The later implementation adds 030 for global provider admission, 031–032 for
archive/retention, 033 for worker leases and observations, and 034 for bounded
console stream views plus its concurrent ordered index. The migration
runner's applied-checksum checks and transactional-before-concurrent ordering
remain unchanged. Reinspect current main before allocating another identifier;
never modify an already-applied migration. The linked implementation references
explain additive schema/role contracts and producer/consumer compatibility.
No public API schema change is needed here.

## Local compatibility checks

Use the repository's Go 1.27.3 runtime and a fresh **loopback-only** PostgreSQL 18
`aggro_go_ci` database. Integration fixtures reset their isolated schema. Do not
point them at development or production data.

```sh
go -C backend test -race -count=1 ./internal/evidence ./internal/provider ./internal/cardano ./internal/indexer ./internal/store ./internal/transactions ./internal/queue
go -C backend vet ./...
go -C backend build ./...
go -C backend mod verify
go -C backend/compat/adder test -mod=readonly -count=1 ./... github.com/blinklabs-io/adder/input/utxorpc github.com/blinklabs-io/adder/event
sh scripts/check-go-compat.sh adder
sh scripts/check-go-compat.sh dingo
```

The first command needs `TEST_DATABASE_URL` for SQL cases. Private browser
handshake tests are invoked by the corresponding `packages/tx` integration tests;
standalone Go runs skip those wrappers. Explicit live-provider tests remain opt-in.
For browser-to-Go integration checks, warm the test compiler cache using the
private fixture's bounded process settings before starting parallel suites:

```sh
GOMAXPROCS=2 go -C backend test -p=2 -run '^$' ./internal/transactions
pnpm test:integration
```

Use the same pinned Go executable and module/build caches for both commands.
This separates cold compilation from validation without extending the fixture's
compilation or execution deadlines. Private fixture errors identify the failed
phase and preserve the child error and Go output; a startup failure is not a
transaction-validation result.

Both nested compatibility modules are excluded from `go -C backend test ./...`;
run their separate commands explicitly. No command above dispatches hosted CI.
Local fixtures do not prove deployed
provider original-byte availability, stream metering, live recovery or activation.

Regression anchors:

* `evidence.TestPR51OriginalBlockAndTransactionBytes`: pinned public original block,
  standalone transaction and exact original body slices through decode/transport.
* `provider.TestEvidenceReaderRetainsNoncanonicalDatumAndFailsClosed`: exact
  noncanonical preimage/hash through provider/evidence, cache isolation, wrong
  network/identity rejection and unavailable originals.
* `indexer.TestPR51EvidenceProjectionRoundTrip`: synthetic SQL source Value/datum,
  ordering, purpose/index, signers, mint/burn, validity, configuration creation,
  ledger position, actual fee and known-empty/NULL distinctions.
* Existing `TestHistoryReferenceLedgerOrderAndAtomicity`,
  `TestHistorySpendingInputsRetentionSchemaAndAtomicity`,
  `TestHistoryTransactionValueEvidenceWireBounds` and history-pull/fencing tests
  retain malformed/outage/crash/rollback coverage.
* Existing store scalar-price/raw-membership/native-floor tests and indexer
  basket/native/refund/actual-fee fixtures guard conservative accounting.
* Existing Cardano codec/Plutus and browser → Go transaction fixtures guard exact
  hashes, deployed scripts, network/action/composition restrictions and signing
  intent; the separate Adder module exercises its pinned native-block/event path.

The backend CI definition invokes both compatibility graphs explicitly; the
backend module's `go test ./...` does not traverse nested modules. The Dingo
source checks do not download a platform executable. Its actual-process byte
receipt remains the separately reproduced [local qualification](dingo-local.md).
Hosted CI execution and billing remain separate from these source definitions
and local results.
