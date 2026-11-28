# Historical indexing with the retained managed ports

This describes `HISTORY_SOURCE=ogmios`, the generic Go configuration default.
Render uses `HISTORY_SOURCE=adder`; both sources share the retained-history
reducer and metadata projection rules below. Kupo
remains a live-query provider; its pruned MiniKupo responses never establish
historical creation/spending coverage or catalog completeness. `HISTORY_SOURCE=kupo`
retains the existing full-history Kupo implementation and its strict response-bound
checkpoint checks for installations with a compatible full-history service.

Indexer datum lookup first uses retained Ogmios evidence in PostgreSQL, then Kupo,
then Koios. Blockfrost is reserved for an operator-opened emergency window;
configuring `BLOCKFROST_PROJECT_ID` alone does not enable it. A future RFC3339
`BLOCKFROST_FALLBACK_UNTIL` may open the fallback for at most one hour. All
workloads share a PostgreSQL budget of 10 attempts per minute and 1,000 per
UTC day. Each attempted request consumes budget, and HTTP 429 has no automatic
retry. See [private broker configuration](private-chain-broker.md) for activation and scoping.

Remote datum probes share a durable three-minute per-hash lease; the complete
remote lookup is limited to two minutes, including transport retries. Confirmed absence backs off
for 30 minutes, 2 hours, 6 hours, then 24 hours, with deterministic ±10% jitter.
Local retained evidence is rechecked every 30 minutes, independently of that
cooldown. Provider outages remain distinct and defer probes for five minutes.
Expected missing/outage work reschedules its fenced market item without consuming
the generic queue failure budget; spend and registry windows retain their pending
receipts. Old unresolved repairs are adopted in bounded batches without deleting
failure history. New preimages are hash-verified and retained. A later otherwise
unrelated transaction revealing a watched output's datum also retains it and
wakes waiting repairs in the same history commit. CIP-32 inline datums also supply
exact-byte hash preimages: retained inline outputs seed the shared datum store,
and later inline reveals can wake existing hash-only repairs even when the reveal
output itself is outside the watch set. Unreferenced outputs are not archived.
Unresolved datums remain visible;
they do not establish sale or payment evidence.

An operator can explicitly record an accepted-unavailable cohort using
`datum-accept-unavailable` (see [the operator procedure](operator-capabilities.md)).
The disposition matches a recorded output **and** its datum hash, not every use
of that hash. Its detached repair stays durable and unresolved but is excluded
from ordinary claims, failure recovery and remote lookup. A new output with the
same hash, an unrecorded missing datum or a new provider outage still follows the
normal retry policy above. Archive misses never automatically create this state.
Spent-input dependencies remain gated; unrelated output windows can finish.

Natural witness/inline reveals authenticate the original CBOR at the retained
cache boundary before waking work. Direct provider matches for recorded entries
also require exact hash-matching CBOR; object-shaped datum interpretations are
insufficient. Retained bytes release only matching dependencies; dormant jobs
use no repeated timer checks or far-future retry timestamp. New recorded repairs
are immediately eligible once bytes exist, including a reveal racing enqueue.
Acceptance records survive job/receipt retention and ordinary resync. A rollback
does not invalidate content-addressed bytes; if cached evidence is removed, the
exact recorded entry becomes dormant again rather than resuming remote probes.


The chain indexer authenticates the last Allegra mainnet point, then follows every
successive block through the existing stability delay. An independent
`chain_history_cursor` records the height, slot, block hash and configured venue
fingerprint. An older `block_cursors` discovery point cannot initialize it. SQL005
is additive: existing discovery data and owner/media records are retained, with
catalog completeness cleared until independently verified.

Each lease-fenced commit records exact mint/burn totals, CIP-25 metadata, live and
spent CIP-68 reference outputs, watched venue outputs, datum witnesses and complete
produced outputs for transactions touching those retained outputs. It then advances
the history cursor in that same transaction. Ordinary wallet outputs outside the
watched transactions/reference NFTs are not retained as a second general-purpose
UTxO index. Quantities remain decimal strings at the API boundary. Retained
datum/redeemer
CBOR has strict hex/byte bounds and witness hash checks; NFT shape limits apply
when interpreting individual assets and venue outputs, rather than when ingesting
unrelated ledger transactions. Unsupported CIP-25 or CIP-68 interpretation keeps
the affected assets incomplete and cannot fabricate market evidence. Display
text replaces PostgreSQL-incompatible U+0000 with U+FFFD; media URLs containing
U+0000 are omitted. Exact asset identity, quantities and raw CBOR stay unchanged.
Ogmios 7 omits `outputs` for an empty list; history treats that absence as zero
outputs while rejecting present null or malformed values. A retained transaction
with zero outputs can prove consumption and remove a spent book entry without
inventing a sale. Missing transaction evidence still stops reconciliation, and an
empty Kupo response cannot establish this proof. This follows the
[Ogmios 7 serialization contract](https://github.com/CardanoSolutions/ogmios/releases/tag/v7.0.0).
Failed phase-2
transactions consume collateral only and cannot produce ordinary listings or mint
supply; collateral-return indices retain their actual ledger positions.

Migration SQL024 also retains successful transaction reference outrefs, body
required-signers and each transaction's ordinal within its block. Body actors
come from [Ogmios requiredExtraSignatories](https://ogmios.dev/typescript/api/interfaces/_cardano_ogmios_schema.Transaction.html),
separately from actual signature witnesses. Watched/configuration output creation
and consumption carry the same ordinal. Token Riot configuration outputs are
retained by their pinned address or configuration NFT even outside the order
watch set, so malformed configuration evidence remains distinguishable from
missing evidence. Configuration lookup uses only the buy's retained references,
validates the original datum hash/address/NFT quantity, and requires creation
before the buy and consumption after it at `(slot, ordinal)` granularity. Its
repeatable-read lookup is bounded and cannot substitute a live configuration.

Old rows have no authenticated ordinal/reference evidence. The
`historical-references-and-body-signers-v2` watch fingerprint intentionally invalidates that old
coverage. Installing this indexer requires the reviewed isolated replay/cutover
procedure in [indexer recovery](indexer-recovery.md), including configuration
creation history; changing only the cursor hash cannot establish coverage. Do
not reset an installed database in place. The original Token Riot vectors'
configuration was created at slot `106195598`.

Loyalty accounting shares this stable history commit. Validated, wallet-signed
submission candidates are persisted before provider dispatch; ingestion matches
all transaction hashes before selective output retention. A successful matching
transaction earns at most one credit for its verified actor and configured
network/program, including fee-paying registry actions with no retained output.
Collateral-only failures and unverified identities earn no credit. No transaction
before the explicit program activation point is imported into the counter.
Quote issuance requires a freshly authenticated history cursor, a healthy program
watermark updated within five minutes, and a watermark at most 300 slots behind
the 2,160-slot stability ceiling. An unexpected rollback suspends quotes until
reviewed operator recovery. Accounting rows and the history cursor advance or
roll back together; transaction retries and replay cannot duplicate credits.

Within each block, ingestion decodes every transaction and fetches referenced
retained outputs in one ordered, locked read. Blocks without inputs skip that
read. A block-local map follows transaction order, adding retained outputs as
they are created and marking them spent, including same-block continuations.
Repeated consumption still rejects the entire commit. A reference input that is
also spent by the same transaction is accepted, and its availability is checked
before that transaction's own spends. There is no cross-block
cache; transaction outputs, witness datums and canonical redeemer indices keep
their existing evidence rules. This reduces database round-trips without changing
the pull bounds, provider concurrency, queue leases or atomic cursor fences.

Discovery commits collect changed policies and finish each once per pull,
inside the same fenced transaction, after the final block. Ledger persistence
and asset projection still follow every block in order. Collection row locks and
the latest-mint artwork statement (which also sets `assets_complete=false`) run
on the first touch of a policy in each pull. A later block is additive for a
policy when every changed unit is a newly inserted, non-reference (`000643b0`),
non-`/media/` asset row; additive blocks skip the statement because the
candidate set only grows. A policy with skipped blocks is pending and is
evaluated before any non-additive block (update, burn, reference change or
`/media/` image) mutates assets, so artwork is retained even if its asset burns
later in that commit, and once more at the end of the pull.

The artwork statement sets logo, banner, `latestMintImage` and `latestMintUnit`
together from the same latest-mint row, so those fields are exact when the
commit lands. The statement returns that row, so `logoUnit` and `bannerUnit`
reuse it when it is an NFT carrying either stored form of the artwork; only other
IPFS artwork costs a further policy lookup, one per distinct value.
Whole-collection aggregation (`asset_count`, `nft_count`,
`on_chain_asset_count`, title, `metadata_standard`, mint dates and trait facets) is
not part of the discovery commit: it takes seconds for a large policy and would extend the
global history lock. The commit instead enqueues a `collection-refresh` job on
`chain-indexer-policy` (idempotency key `collection-refresh:<policy>`, 15 second
delay). Those fields therefore lag the commit by the 15 second debounce plus the
`chain-indexer-policy` backlog, which one worker drains first in, first out by
`run_at` (about 25 minutes at the backlog observed when this landed). The lag
also applies to a new collection's visibility in browse, search and the sitemap,
which filter on `nft_count>0`. Floor, best bid and volume do not lag: market
writes keep them current through `RefreshMarketCollection`. Artwork is
synchronous on all four paths that used to aggregate: discovery (multi- and
single-block pulls), datum-metadata repair and retained per-asset catalog
receipts. The last two refresh artwork in their own commit without changing
`assets_complete`, which they never touched. Pulls inside the delay share one
pending job, and a pull after it finished queues another. The job locks only its
collection row (no advisory lock), so it serializes with discovery per policy
and cannot deadlock with it, and it logs `collection refresh` with `policy`,
`delay_ms` and `aggregate_ms`. It recomputes the same media expression, so the
end state equals per-block commits and owner-selected or uploaded media is never
replaced. The catalog window completion and metadata-repair page still
aggregate inline, except trait facets: they hold the global history lock, so
they enqueue this job for those.

The market indexer keeps its existing concurrency, leases, bounded created/spent
windows, durable child completion, venue decoders, settlement checks and atomic
sales/book reconciliation. Its historical queries read local committed output and
transaction evidence. Before selecting a window or reconciling a spend, it checks
that the saved history block still intersects Ogmios. A verified next block above
the stability ceiling also proves empty slots through that ceiling; this coverage
is recorded separately from the last actual block slot. Neither an empty MiniKupo
response nor its `/health` response can advance this watermark.

### Legacy CNFT.io buys

A v1/v2 buy of one NFT is proven by its own source, redeemer, payouts and NFT
delivery. It needs no required signer or retained buyer inputs; the buyer is the
key receiving the NFT, and exact payouts are matched by payment key in any output
order. Multi-asset sources keep the complete-Value proof.

After startup the broker makes one pass over retained spent v1/v2 outputs and
turns a proven buy recorded as `unlist` into its sale. It reads no chain
provider, skips what it cannot prove and is safe to rerun. The pass ends with the
log line `cnft sale repair finished`.

### JPG V2 ordinary buys

When the complete-Value proof cannot be made, a V2 ask still records a sale for
one NFT sold for ADA: Accept redeemer, one script input in the canonical spending
map, empty mint, every datum payout paid, and the NFT delivered to a key that is
neither the maker nor a payee. It needs no buyer inputs and does not require the
listing's own ADA to return to the seller; mainnet buys send it to the buyer.

### Legacy JPG BuySell settlement

The pinned Plutus V1 BuySell script
`4a59ebd93ea53d1bbf7f82232c7b012700a0cf4bb78d879dabb1a20a`
uses a separate adapter. Its six-field datum contains the seller payment key,
gross price, policy ID, asset name, royalty payment key and royalty rate per
thousand. The royalty key is not a seller stake credential. Buy is constructor
zero; Close is constructor one and can also withdraw or relist an asset.
Other supported scripts retain their own settlement rules.

A sale requires the exact retained Buy redeemer, valid datum, matching NFT and
movement to a distinct wallet. Retained outputs must cover the seller,
marketplace and royalty payments. Marketplace fees are at least one ADA or two
percent of the gross price; positive royalties use the datum's per-thousand
rate with a one ADA minimum. Fractional lovelace minima round upward. Required
payments sharing a payment credential are combined before comparing actual
outputs, so one payment cannot satisfy independent obligations twice. The
adapter conservatively requires the complete gross price even when the old
validator permits a smaller seller payment for a zero royalty rate.

The ABI is anchored to the [published legacy program and types](https://github.com/jpg-store/contracts-v1/tree/2113993ee7bca2c73551a092724c39fd647f1872).
The pinned validator differs from that repository's text-envelope artifact only
in its applied marketplace payment-key parameter. A venue label or another
deployment address alone is insufficient to select this adapter. Missing or
inconsistent evidence produces no sale; it never authorizes guessed payments,
provider fallbacks, history resets or synthetic production records.

The Genesis v2/v3 adapters use their authenticated six/eight-field hash datums
and exact `C0[]` purchase branch. Flipr v1/v2 also use their respective
authenticated six/ten-field datums and `C0[]`. Flipr settlement aggregates every
actual fee recipient, including the separate v2 datum recipient, and requires
one confirmed NFT output at a distinct buyer payment key. The v2 validator does
not establish a buyer signer; confirmed NFT delivery supplies recipient
evidence without fabricating a historical signature. Flipr sale price is the
authenticated nominal datum price, excluding payout rounding, minimum-ADA
funding, returned escrow and arbitrary overpayment. Missing, ambiguous or
self-directed NFT delivery cannot establish a sale.

For Flipr sources with incidental native quantities, canonical recognition also
requires every retained funding input and authenticated empty native mint or
the exact source-bound fee receipt. It proves net acquisition of the datum NFT,
returns every incidental unit to its maker, and adds the maker's price to its
refund when the same unit is used for both. The refund cannot satisfy its own
native-price obligation. Only the named traded unit becomes a sale member;
source extras and receipt assets do not acquire volume. Missing funding/mint
context remains unknown. Native consideration stays in raw `priceAssets` with
zero ADA volume, and ADA asks retain the original nominal datum price.
The legacy JPG Offers adapter uses its original hash
datum and `C1[]`, preserves complete payout addresses/ExpectedValue maps, and
distinguishes an ADA ask from an existing exact/collection offer. Repeated payout
recipients are aggregated. Offer acceptance requires the matching NFT at the
offeror's full address and the remaining escrow paid to a distinct seller,
without reusing ADA already required by the datum. The seller is the exact sole
body actor retained with the successful canonical source spend and ordinal;
missing or inconsistent actor evidence cannot be inferred from wallet change.
Native Aggro authorization
receipts may accompany delivered NFTs but never count as another sold NFT or
become a requirement for genuine older purchases. Missing proof, cancellation
and self-transfer produce no sale or volume. See [venue protocols](third-party-venues.md)
for builder/signing rules; local proofs do not activate production trading.

History-dependent workers wait for the first committed cursor before claiming
jobs, preserving their bounded retry attempts during initial startup. Each
indexer process reuses one serialized, dedicated intersection connection; every
query still reads and authenticates its exact current slot, hash and watch set.
No successful query intersection is cached; native discovery's single immutable-checkpoint reuse is defined in [Adder source](adder-source.md). A failed connection or intersection is
discarded; five seconds of idle time releases the proof socket, and shutdown
closes it. A later query opens a fresh socket and proves its exact point again.
Discovery and metadata repair share a cancellation-aware capacity gate with
these proofs. Before opening a bounded pull, they retire the retained proof
socket and prevent another proof from opening until that pull closes. Thus a
single Engine does not overlap its proof and replay sockets. The socket and
gate are released after the final authenticated response, before database
commit or projection waits. Completed sessions close the transport immediately;
a peer's close acknowledgement is not part of a chain proof. Operator replay
verification also closes its checkpoint proof before checking database state.
These bounds are per process, not an account-wide provider connection limit.
Rejected WebSocket handshakes report the HTTP status code. HTTP 429
also includes a fixed category for explicit connection, rate or quota rejection
wording only when the body has a known, complete content length below 1024 bytes.
Unknown-length, ambiguous, negated or incomplete responses stay `unspecified`.
Only one numeric `Retry-After` value between 0 and 3600 seconds is reported;
malformed or repeated values produce zero. These diagnostics neither establish
a provider cap nor change retry scheduling. Upstream bodies, URLs, credentials
and raw header values are never reported; classification reads at most 1024 bytes.
An HTTP 429 upgrade starts a bounded 30-second cooldown shared by that provider
client. Upgrade attempts are serialized and waiters recheck the cooldown before
dialing, so one rejection prevents queued callers from retrying together. This
gate serializes handshakes, not established sessions; it does not infer the
provider's cap or coordinate separate Pods. Waiting work can cancel.
Public operations retain their eight-operation
admission bound while waiting, and canceled waits spend no upstream call quota.
Internal network-identity verification (including startup and `chain-check`)
allows at most three WebSocket admission attempts on HTTP429, using that same
cooldown and the caller's deadline. Public verification keeps one attempt.
Other upgrade failures and invalid chain identity proofs are never retried or
cached as successful. Exhausted admission remains a visible provider failure.
Recurring kicks reuse any active discovery
job. Cursor commits and successor scheduling share the same advisory lock,
so previously duplicated discovery chains drain through fenced processing
instead of creating another successor for every root. The "already active"
probes for discovery and metadata repair run under that lock, so they walk only
the queue's unfinished jobs, in `indexer_jobs_ready` order (`ORDER BY run_at,id
OFFSET 0` inside `EXISTS`). Without both clauses their cost grows with finished
discovery jobs or with every queue's backlog.

Catalog supply and metadata come from the same ledger prefix. Resync batches use
unit keys, including dense single-slot mints, and do not consult current Koios or
Blockfrost supply. CIP-68 reference moves/updates refresh the associated user NFTs
even when no mint occurs. Missing, nonunique or unsupported reference data remains
incomplete. An active
signed resync stays busy until both catalog and market work complete; ordinary
incomplete discovery does not prevent the first signed resync. Optional bounded
native-policy script evidence refreshes the public lock flag and finite expiry
without supplying catalog quantities or history coverage. Native witness scripts
flow directly through ingestion, with original-byte hash verification using Blink
gOuroboros. Existing collections use the independent bounded policy-status refresh
described in [indexer pipelines](indexer-pipelines.md); unsupported or missing
evidence remains unknown, and no history cursor is rewound for this display repair.
Only a caught-up prefix can prune retained older provider assets or mark a catalog
complete. Signed market resync still targets the stable node tip and waits until
the local history covers that target.

A changed watched-address/release set cannot silently reuse the old coverage
proof. It requires a reviewed isolated replay, including the operator cutover and
restore gates in [the recovery runbook](indexer-recovery.md). Unexpected rollbacks
or missing intersections stop progress; they do not rewind one cursor against old
sales/books. Contract release installation remains separately operator controlled.

A discovery pull retains at most 8 MB of encoded Ogmios responses, alongside
existing block, unit and time limits. When the next response would exceed that
budget, the verified prefix commits and the next pull resumes its exact last
block. The 8 MB per-response transport bound still applies independently.

## Rollout and verification

Publish a new immutable release containing SQL005, migrate before starting its
indexers, and verify a new backup restore after migration. An older four-migration
image is not a compatible rollback target after SQL005. Do not reverse SQL or
remove indexed data to make an old image pass compatibility checks.

The history prefix begins again at the verified native-asset boundary; this does
not mean it is caught up. Check `chain_history_cursor` against the node stable tip,
venue created/spent cursors, catalog completeness and unresolved/parked failures.
Existing failure records stay visible until their specific work is actually
repaired; the source change is not permission to clear errors in bulk. No mainnet
seed, registry initialization or wallet signature is needed for external indexing.

Old market windows parked on provider timeout, generic transport or response-read
failures receive one bounded durable handoff to the verified local source, as do
old checkpoint failures. Only jobs created before history initialization qualify;
new-source failures retain ordinary retry and recovery limits.

Legacy global created-window hash-only items parked on HTTP 402 also qualify for
a separate bounded datum handoff when their watched output is retained within
verified history coverage. The handoff records a detached repair and completes
the original item atomically, only while the parent window is still current.
Existing canonical repairs, signed resyncs and unrelated failures are left intact.
The original failure is resolved in the same transaction as the replacement job, and that
handoff does not claim the replacement has finished.

Track implementation status, audit findings, rollout evidence and backfill progress
in GitHub Issues (formerly archived Linear issue YUL-6).
Verify those results for the exact deployed source; earlier discovery progress
does not establish complete catalog or market history.

## Metadata representation and prefix repair

Metadata labels can contain raw CBOR, ordinary JSON or Ogmios detailed-schema
constructors (`map`, `list`, `string`, `bytes`, `int`). Raw CBOR takes precedence
when both encodings are present. JSON is converted to ledger metadatum before
crossing the same 100 KB, 32-container, 4096-item interpreter limits. Exact integer
and byte types are retained; ambiguous normalized keys or unsupported shapes keep
interpretation incomplete without altering ledger supply. Empty byte strings and
CIP-25 v2 byte asset names are valid. Byte asset keys use exact token bytes, so
textual display aliases cannot select a different token's metadata.

CIP-25 text names use exact UTF-8 matching. Hexadecimal text is not a substitute
for a v1 asset name; explicit v2 policy and asset names require byte keys. Matching
does not remove CIP-67 labels, change
case, ignore `#`, or substitute the only unrelated entry in a policy map. Label-0
legacy metadata retains exact hexadecimal-text compatibility as a separate
display fallback.

CIP-68 constructor-0 direct metadata (versions 1–3) and nested metadata (version
4) share the same projection in native Adder and Ogmios ingestion. Nested metadata
selects `[bytes("721")][policy bytes][asset-name bytes without the CIP-67 label]`
before converting display values, including non-UTF-8 and empty asset names. The
reference NFT and each 222/333/444 user token therefore select the same exact
identity. The retained legacy bare-map and two-field constructor-0 forms remain
readable. Unsupported constructors/versions, missing paths and unresolved hashed
datums leave the asset incomplete; a later authenticated preimage can repair it.
Current unspent reference metadata takes display precedence over mint metadata.
Original datum CBOR and witness hashes remain unchanged. These rules follow
[CIP-25](https://cips.cardano.org/cip/CIP-0025) and
[CIP-68](https://cips.cardano.org/cip/CIP-0068); local synthetic fixtures establish
parser/projection behavior, not production CIP-68 acceptance.

The retained metadata repair logic reinterprets an authenticated existing prefix
with the deployed parser, including metadata previously reduced to display fields. The fresh baseline does not import
an old prefix or run historical migration scripts. Any separately reviewed repair
must stop old writers, bind the exact history height/slot/hash/watch set in
`chain_metadata_repair`, and clear only the corresponding projected completeness.
A fresh database without a history cursor needs no prefix repair. Recovery and
writer fencing follow [Render operations](render-runtime.md).

The repair shares the discovery worker queue and its 5000-block, 8 MB pull
bounds. With `HISTORY_SOURCE=ogmios`, it retains the bounded sequential Ogmios
pull (at most 90 seconds, shortened before admission expiry). With
`HISTORY_SOURCE=adder`, it uses the already-qualified native source and the
existing six-second native pull/checked provider lifecycle. A missing or failed
Adder source does not silently select JSON replay.
Ogmios and legacy discovery stops after a block reaches 48 distinct minted units,
bounding the Ogmios session hold and the per-unit `sync-asset` burst. Native
(`HISTORY_SOURCE=adder`) discovery uses 250, because its per-unit commit work is
SQL only and the fixed per-pull proofs dominate (archived NFT-375); the commit
must stay well under the 10 s source-lease renewal window (archived NFT-404); see
[the Adder source](adder-source.md) for the measured fit and its limits. Metadata-only repair also uses 250 to
amortize authenticated connections through dense mint segments without
increasing concurrency. Every threshold finishes the whole block, so the last
block can cross the unit threshold within the byte bounds.
Each discovery pull logs one INFO line, `history pull`, whether it succeeds
or fails: `source` (`native` or `ogmios`; a native outage that falls back to
Ogmios logs both), `stop_reason`, `blocks`, `bytes`, `minted_units`,
`from_height`/`from_slot`, `to_height`/`to_slot`, and millisecond durations
`open_ms` (checkpoint proof plus process/session setup), `session_wait_ms`
(the part of the open spent waiting for the shared native session slot; 0 on
Ogmios), `stream_ms`,
`stability_ms` (native only), `decode_ms`, `commit_ms`, `ack_ms` and
`total_ms`, plus `media_queries`, the number of latest-mint artwork statements
the multi-block commit ran. It counts only those evaluations: single-block pulls
report 0 even though `RefreshLockedCollectionMedia` runs the media expression, and the
final aggregate is not counted. Stop reasons: `unit_bound` (48 minted units on Ogmios, 250 on native), `byte_bound`,
`block_bound` (5000), `response_bound` (10000), `stream_budget` (the 6 s native
or 90 s Ogmios time budget), `tip` (stable-tip cutoff), `provider_yield`
(source ended after buffering blocks), `yield` (no new block; logged at
DEBUG and not kept as the last pull), `target`
(metadata repair; not logged) and `error`. Failures add a fixed `error_class`
and never the raw error text: `context`, `rollback`, `evidence`, `unavailable`,
`throttled` (bridge resource-exhausted), `admission` (a capacity or session
wait ran out), `admission_unavailable` (shared admission SQL failed),
`lease_lost` and `other`. A failed native open also adds `error_phase`: `proof`,
`spawn`, `request_rate`, `bridge_verify`, `session` or `bridge_open`. Native
lines also carry `stream_sql_ms`, the admission SQL time inside `stream_ms` (an
ownership check and frame accounting per frame), and the
[prefetch](adder-source.md#successor-prefetch) fields: `prefetch` (`used`, or
`discarded:<reason>`, only when a prefetch was parked), `prefetch_error` (the
fixed error class of a `discarded:error`), `prefetch_wait_ms` and
`prefetch_next` (`started` or `skipped:<reason>`). On a `used` pull, `stream_ms`
is the prefetch's own background stream and `open_ms` covers only the wait for
it. Compare `total_ms` against `stream_ms` to see
fixed per-pull overhead; the last pull is also in the worker snapshot
([capacity snapshots](continuous-worker.md#private-capacity-snapshots)).

`commit_ms` includes any wait for the history lock as well as the hold. Where
PostgreSQL has `log_lock_waits` on (off by default; it logs waits longer than
`deadlock_timeout`, one second by default), tell them apart by joining its
`Process holding the lock` lines to pull lines by time; pull lines carry no
backend PID. A slow statement's `duration:` line alone names the waiter, because
it is written when the wait ends.

Each batch authenticates the frozen
target and its own exact resume point on one Ogmios connection, validates complete
ancestry, and commits metadata plus its separate checkpoint under the queue lease.
The native checkpoint is the repair resume height/point, its own covered slot,
and the current queue claim fence; it never inherits the later primary history
coverage. Target and resume are proved on Ogmios before releasing that socket
and proof gate for native Open, which retains its full qualification and network
proof. Native original bytes and ancestry pass the existing decoder; the frozen
target stops the pull exactly. After physical native close, the existing
independent node endpoint/head proof selects only confirmed blocks. SQL remains
metadata-only: decoded originals do not create archive records or replay ledger
effects. The closed stream is acknowledged once, only after a successful fenced
commit, using the actual committed repair point and slot. A failed ACK leaves
that durable row authoritative; the ordinary queue worker cannot reopen a
finished claim or manufacture another set of repair effects. Projection-only
pages prove the frozen target without opening an unused native stream.

Invalid bytes, deep rollbacks, accounting failures, wrong intersections, changed
targets and failed commits are not acknowledged. The Ogmios path still aborts
on rollbacks, caller cancellation, admission loss or invalid responses. Its
deliberate pull deadline, at most 90 seconds and 500 ms before an admitted session expires, may commit only whole blocks
already validated before that deadline; a failed or unverified response never
advances the repair checkpoint. Unfinished repair takes priority over new and
retained forward-discovery receipts, including a pull that races repair arming.
The primary history cursor stays fixed until repair completes, then normal
discovery resumes automatically. An unresolved or parked repair failure blocks recurring repair kicks; only the queue's bounded
30-minute recovery handoff can create the next retry generation. A recurring kick
cannot reset exhausted work to generation zero. Per-field
slot/transaction positions let older replay fill missing images while preserving
newer names, partial updates and unsupported verdicts. Only authenticated repair
may reinterpret an equal slot/transaction position; ordinary ingestion remains
idempotent there. Nested `metadata` and derived `traits` are whole snapshots,
including empty objects/arrays that remove old semantic keys or traits. Strictly
newer positions still win. Burns and absent metadata do not change positions.

History-backed catalog pages and retained asset receipts acquire the same
transaction advisory fence as discovery and repair, before cursor or collection
row locks. This keeps their canonical metadata reads, completeness checks and
asset writes on one side of each repair commit; a stale catalog read cannot
overwrite the final repaired display while reporting completeness.

Repair updates existing asset display/semantic fields and refreshes derived
collection presentation once per affected policy in each bounded page, under
existing collection locks acquired before asset updates. It never replays supply,
creates/deletes assets, rewrites output/spend evidence or changes owners, media,
CMS content, books, sales or market rollups. Source interpretation verdicts remain separate
from the temporary completeness gate. After authenticating the exact final block,
state changes from `scanning` to `projecting`; bounded unit-key pages rehydrate
all retained history assets, including assets with no CIP-25 metadata and current
CIP-68 references. Only then is state `complete` with `completed_at` populated.
Catalog completeness still requires ordinary stable-tip coverage and failure/window
checks. Monitor both repair and primary cursors; a finished repair does not mean
the full mainnet history or catalog is caught up. Do not rewind either cursor or
clear job failures to manufacture completion.

## Local performance checks

Use the Go version pinned in `backend/go.mod` and an isolated loopback PostgreSQL
16 database named `aggro_go_ci`, supplied through `TEST_DATABASE_URL`. Database
fixtures reset that schema; never point them at an application database. From
`backend`, run the comparisons separately so competing fixtures do not distort
timings:

```bash
go test ./internal/indexer -run '^$' -bench '^BenchmarkHistoryCollection(Pull|DistinctPolicies)$' -benchtime=3x -count=3 -benchmem
go test ./internal/indexer -run '^$' -bench '^BenchmarkHistoryPullWindows$' -benchtime=3x -count=3 -benchmem
go test ./internal/indexer -run '^$' -bench '^BenchmarkHistoryDiscoveryPhases$' -benchtime=3x -count=3 -benchmem
```

The collection comparison replays identical seeded data through per-block and
coalesced aggregation. The transport comparison uses synthetic loopback responses
and configurable fixture delays; its experimental 96-unit window does not change
the production Ogmios 48-unit limit. It reports connection count, encoded buffering and
proof-gate waits; process heap growth includes the fixture server. The complete
discovery profiler separates SQL begin, fence, cursor, ledger, claim, successor
and commit calls from stream and Go work. These are local workload measurements,
not provider-account limits, production speedups, cost savings or completion ETAs.

### JPG V2 complete-Value groups

The configured two-source `C1[]`/`C0[]` groups require complete retained original
source datums, canonical redeemer/input positions, every ordinary funding input
and an authenticated empty native mint. Recipient prices and source ADA refunds
add across the whole group before output matching; net buyer acquisition then
subtracts retained wallet holdings and credits the independently proved native
consideration. One order price and its actual raw offered members are persisted
per source outref, with atomic rollback and replay deduplication. Repeated units
across sources remain raw quantities, without per-NFT allocation of basket prices.

Native wildcard names are attributed to an order only when recipient residuals
uniquely establish the selected quantities. Shared recipient/policy wildcards
across sources with multiple residual names remain unattributed. Missing funding,
mint, source identity or actor context also produces no sale. Owner `C0[]` returns
require the retained actual ledger fee and complete owner net return; cancellation
never creates volume. No missing evidence is reconstructed from current outputs
or live source state.

For JPG Value-offer fills, complete authenticated source consumption, new native
acquisition, full original recipient obligations and ADA conservation establish
an accept activity independently of financial price attribution. When retained
evidence cannot distinguish minimum-output funding from economic seller
proceeds, the activity keeps the original source manifests and raw members,
omits `amountLovelace`, and displays an unavailable price. It cannot create a
sale or volume; a paired ask is suppressed rather than emitted as a cancellation.
The legacy source-bound 2 ADA marker qualifies only under its strict original
recognizer and the current net proof; it never credits recipient-output padding
as a fee or price. Missing source, funding, mint or delivery proof does not qualify
for this accept activity.

Strict singleton JPG V2 ADA asks and wallet-held exact/collection offers use the
same complete retained-Value proofs as the general forms. They retain canonical
profile/outref order identity and raw members before event projection; older
gross-payout recognition cannot be decorated with those identities afterward.
Native/mixed singleton asks also attach their source-derived member only after
their exact consideration, source refund and net-delivery proof succeeds.

ADA-only offer payouts may alias the taker payment authority at their original
full addresses. Financial proof adds all such obligations to residual proceeds
and any paired source ADA. Native requested recipients and the maker remain
excluded takers. An exact full-Value paired source refund takes precedence over
unrestricted larger seller/change outputs; without an exact refund, only one
unambiguous normalized refund can qualify. These role checks never credit
native-output minimum padding as an economic payment.

### Late datum metadata repair prerequisite

Before enabling full historical backfill with late CIP-68 datum repair, the owner
must run `backend operator install-metadata-datum-index-v1` using the same fixed,
time-limited owner URL file and disabled-trading admission as the provider upgrade
command. This installs only the static additive concurrent
`catalogue.chain_history_datum_metadata_page` index; immutable baseline and forward
upgrade receipts remain unchanged. The repair worker verifies its exact valid
index definition before processing. Existing mismatched or invalid indexes are
refused for operator inspection, never automatically dropped or replaced. A
canceled concurrent build may leave an invalid index requiring that review.

Discovery retains authenticated datum bytes and durably schedules hash-scoped
metadata work without scanning its dependent outputs. Existing asset workers page
one output and at most32 unit entries (at most128 reference/user projections) per
lease-fenced commit, retaining an outref/array-offset cursor in each continuation.
Projection and continuation either commit together or roll back. Jobs resume after
restart, read current unspent references, and preserve burns and owner-controlled
collection fields. Before taking the global history lock that discovery commits
wait on, each output step checks whether any output after its cursor is still
unspent and holds a CIP-68 reference unit; almost every revealed datum belongs to
market or dependency outputs with none, and that job then finishes without the
lock and without a continuation (#335). Discovery projects a reference output it
adds itself; only the venue backfill, which projects no metadata, adds outputs
the job could otherwise have waited for. This is eventual local repair; the source cursor does not wait
for the complete dependency cohort. Tests use only disposable local PostgreSQL; production index installation and
backfill remain separate operator actions.

Deploying these parser/repair changes does not rewrite an already indexed prefix.
Authenticated prefix repair can replace emitted same-position fields and whole
semantic snapshots. It does not delete legacy display fields when the strict
parser selects no asset metadata at all, or reconstruct older fallback fields
after removing an invalid attribution. Any demonstrated old identity
misattribution still requires a separately reviewed canonical correction or
rebuild from an authenticated prefix. No such live row is inferred from synthetic regressions.
An existing CIP-68 reference whose preimage was retained before this repair was
installed also does not automatically emit a new witness job: the existing
history-backed policy catalogue resync can reproject it from the current retained
reference. Collection-derived naming updates on its next collection refresh.
