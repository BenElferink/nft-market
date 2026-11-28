# Go indexing pipelines

Implementation lives in `backend/internal/indexer`, `backend/internal/queue` and `backend/internal/store`. The fresh PostgreSQL 18 schema is `backend/baseline/schema.sql`; baseline installation is a separate reviewed operation. Chain and market pipelines have durable PostgreSQL queues and independent progress. The [`backend broker` supervisor](continuous-worker.md) runs separate engines in one continuous allocation. Target deployment remains a separate release operation.

## Startup and scheduling

Both workers verify any installed release script hashes/addresses before enqueueing work. Qualified `HISTORY_SOURCE=adder` pipelines use `VerifyNativeStartup`: an admitted, typed Ogmios genesis/network-magic query whose total bound allows the configured SQL queue wait plus one session hold (20 seconds by default, at most 23). The granted lease still limits dialing and proof to at most eight seconds, shortened by the caller; the non-admitted HTTP path retains an eight-second total bound. A continuous worker that cannot get Ogmios admission for this proof stays unready and retries every 30 seconds or more; it logs `startup proof waiting for provider admission` (pipeline, attempt, `error_class`, `retry_after_ms`) on the first failed attempt and every tenth after, and `startup proof succeeded after retry` when it passes (#334). This proves the node network only, does not contact Kupo or populate the generic identity cache, and applies to both chain and market engines even though the market engine has no chain-source instance. The Adder source still authenticates the exact durable checkpoint, validates native original bytes, and independently proves candidate endpoint stability before any durable cursor/projection commit. History-backed policy/market windows read retained SQL; optional external metadata/datum operations retain their existing failure handling. Other source modes keep the generic startup proof: Ogmios network magic plus a bounded Kupo checkpoint authenticated against the current chain. A pruned Kupo port may prove recent bounded matches from known JPG v3/v2 addresses; current v3 addresses receive priority. For quiet venues, it can use that same address's unspent outputs created through the stable tip. At most three known addresses and two queries per address are used, each bounded by 8 MB, 20,000 matches and the caller's deadline. Wrong-network and unverifiable providers fail closed. An Aggro release is optional for external venues/catalog backfill; installing a valid release adds Ask/Bid/registry addresses to watched venues.

When supplied, the paired `X-Most-Recent-Checkpoint`/`ETag` headers on a valid bounded match response provide a checkpoint candidate even if the result is empty. The candidate still requires an exact Ogmios slot/hash intersection. Malformed, ambiguous or unverifiable headers never establish provider identity. Diagnostics report only transport/error categories, without provider URLs or credentials.

Each engine kicks its pipeline on startup. Durable `chain-start` and `market-start` follow-ups keep work moving; `backend queue-kick chain|market` provides an explicit additional kick. There is no Vercel cron or request-side worker. Indexing remains continuous without visitors; queued work survives process restarts. The combined-worker profile stays at one or two instances, with one fenced source leader.

| Queue | Combined worker | Standalone command | Claim visibility |
| --- | --- | --- | --- |
| `chain-indexer-discover` | 1 | 1 | 180 seconds |
| `chain-indexer-policy` | 1 | 2 | 180 seconds |
| `chain-indexer-asset` | 1 | 4 | 90 seconds |
| `market-indexer` | 1 | 2 | 180 seconds |
| `market-indexer-item` | half the shared pool (2 of 4) | 4 | 90 seconds |

`chain-indexer-policy` also carries the debounced `collection-refresh` job, which recomputes one policy's whole-collection aggregates and trait facets without the global history lock (see `ogmios-history.md`).

Only the source lease holder claims `chain-indexer-discover`, including metadata
repair/root jobs. Other queues can progress on both processes using independent
job fences. Idle polling backs off to two seconds and resets after fresh work;
periodic root kicks continue every minute. Source ownership, shutdown and private
capacity metrics are specified in the linked continuous-worker reference.

The stable boundary remains `Ogmios tip - 2160` slots; durable market/catalog windows also stop at a freshly authenticated Kupo checkpoint. Each response must prove coverage through its requested end. Policy windows narrow only on bounded-response overflow, to the existing 16000-slot floor. Market windows distinguish response/row overflow from outages, subdivide dense history down to a one-slot span, and park irreducible coverage with an explicit retryable failure and 30-minute cooldown. Neither advances merely because an upstream call failed. The base policy span is 1000000 slots; market spans are capped at 8000000. Four policy shards retain the existing concurrency/backpressure pattern. Unresolved entity failures keep affected collections incomplete without pausing unrelated chain discovery. A discovery pull that ends at its block/unit/time budget enqueues its successor atomically; it stops self-chaining at the stable tip. Global market windows similarly hand off fair address scheduling immediately, with delayed wakeups at the tip. Periodic kicks retain the home-rollup cadence; continuations skip that expensive rollup.

## Protocol rollup

The full broker also runs `indexer.RunProtocolRollup`, a read-mostly loop that
keeps `operations.home_rollups` scope `protocol:cardano` (versioned JSON: network,
validated node head `{slot, blockHash, observedAt}`, covered slot, last-good
per-venue liquidity with `computedAt`) current for the anonymous `GET /protocol`.
Every 15 seconds it republishes the node head the chain-source worker already
publishes (live `chain-source:<network>` lease, valid `chainTip`, heartbeat at
most 45 s old) and the history cursor's covered slot; it opens no provider
session. In the same locked write it appends a chain-tip history sample
`{at, coveredSlot, tipSlot}` (slots null when unknown; `tipSlot` is recorded only while the head was observed within 2 minutes, like the live `ok` status) to the row's optional
`history` array when the newest sample is at least 5 minutes old or none
exists; it keeps at most 288 samples, drops any older than 24 hours before the
new sample or more than 5 minutes after it (a fast broker clock), and never reorders or duplicates when a broker clock is skewed.
Rows without `history` read as empty. Every writer takes a transaction advisory lock and merges, so an older
observation never replaces a newer one. The per-venue listing and 1d/7d/30d
sales aggregates are recomputed at most once every 10 minutes cluster-wide (a try-only
advisory lock plus a `computedAt` re-check; a `computedAt` ahead of the local
clock counts as fresh), each query with its own 30 s bound; a failure keeps the
last good aggregate. The listings-by-venue count filters on an unindexed body
key and reads every listing, hence the 10 minute cadence; a venue index is a
tracked follow-up that would allow a shorter one. The API treats an aggregate
older than 30 minutes as unknown. An unhealthy source leaves the stored
head to age into `stale` on the read side. The standby and request-only brokers
do not run it.

## Queue maintenance and local measurement

Each queue worker checks recovery and detail retention on startup and between
job iterations, at most once per worker every 30 seconds. A running job can delay
its next maintenance check; this is not a separate timer or a global owner.
Standalone worker multiplicity and managed instance/revision overlap can repeat
same-queue scans. Recovery, job claims, archive maintenance and source ownership
remain separate operations. The recovery cooldown, job visibility/renewal and
retention batch limits below are unchanged.

Repeated maintenance calls are not necessarily redundant: concurrent retention
passes use row locks and per-row markers to drain distinct eligible detail.
One pass keeps the bounds of 500 jobs, 500 resolved failures and eight closed
windows; serializing all workers behind one global cadence of 30 seconds would
also change backlog drain capacity. A scheduling change needs evidence about both no-op scans and useful
work, plus interruption, ownership and recovery behavior.

The opt-in `TestQueueMaintenanceMeasurement` fixture runs the real SQL methods
against a newly provisioned disposable loopback PostgreSQL database. It resets
that database's application schemas through the shared integration-test helper;
never point it at an existing developer or production database. The helper
requires database `aggro_go_ci`, an unmodified loopback URL and an exclusive
integration lock. Supply only the reviewed disposable fixture URL:

```sh
TEST_DATABASE_URL="$REVIEWED_DISPOSABLE_QUEUE_DB_URL" QUEUE_MAINTENANCE_MEASURE=1 GOTOOLCHAIN=local GOPROXY=off go -C backend test ./internal/queue -run '^TestQueueMaintenanceMeasurement$' -count=1 -timeout=3m -v
```

Without the explicit measurement flag the fixture skips. The measurement pool
is limited to 16 connections, with separate integration-helper connections. It
uses 1/4/16 concurrent participants, five compressed no-op rounds
and one eligible-backlog round per participant count. Fixtures cover empty
queues, 20,000 already pruned jobs, 2,000 protected resync-kind jobs and a backlog of
1,200 jobs, 1,200 resolved failures and 24 closed windows with durable receipts. A
row-blocked recovery is interrupted and then resumed to check atomic failure
handling. No provider, indexer stream, production queue or cloud resource is used.

Output separates client statement counts, affected rows, wall latency and
summed overlapping client statement durations. These timings include local
client/connection/planning effects and are not database CPU, native capacity or
billed savings. The compressed rounds do not establish real-time recovery or
production throughput. The fixture checks identity fingerprints and receipt
counts before and after each case. Run the ordinary queue recovery/retention
tests when evaluating a change.

## Catalog chain discovery

`chain-start` selects shard work and queues `chain-discover`. A fresh `block_cursors` row starts at height -1. Mainnet verifies the last Allegra checkpoint and starts native-asset discovery at Mary; existing pre-Mary cursors can skip only the empty native-asset prefix. Later mainnet cursors resume normally, while preview/preprod intersect origin. Discovery walks contiguous blocks rather than jumping to tip. Forward blocks must match height/slot ordering. An unexpected rollback fails for operator review instead of silently rewriting collected history.

Byron epoch-boundary headers omit slots and transactions in Ogmios and repeat the previous block's consensus difficulty. Discovery verifies their height and ancestor linkage, but persists only ordinary block points. It never invents a boundary slot; a pull ending at a boundary resumes from the preceding ordinary block and consumes that header again.

Mint quantities, including burns, identify changed policies/units. Each block's cursor update, policy epoch change, durable mint window and item deliveries share a database transaction. `policy-window` queries bounded Kupo history and enqueues `sync-asset` items. Supply changes preserve burned assets at quantity zero. Metadata supports CIP-25 exact v1 text/v2 byte asset identities, CIP-68, fragmented text/media and absent/malformed metadata. Quantity and large monetary values retain decimal precision.


The normalized asset `metadata` object retains the complete selected semantic
metadata tree, including custom fields, nested objects, arrays, nulls and exact
JSON numbers. It is a SQL-safe display view; original CBOR and chain identity
remain authoritative. Publisher keys stay inside this object and cannot replace
unit, policy, quantity, chain or ownership fields. NUL/invalid UTF-8 display text
is replaced with U+FFFD. The semantic tree is bounded to 100,000 serialized JSON
bytes, 32 container levels and 4,096 entries per container; invalid values or
colliding converted keys fail interpretation explicitly.

Existing name, description and media projections support multipart text. Trait
values are never implicitly joined: `{"type":"Alien","traits":["Hat","Jet"]}`
yields `type=Alien`, `traits=Hat`, and `traits=Jet`. Existing named attribute rows
remain supported. Custom scalar leaves produce sorted, duplicate-free traits;
nested map paths use dots, with literal dots, brackets and backslashes escaped
by a backslash. Scalar lists share their facet path; object list entries include
their index. Derived traits have the same 100,000-byte and 4,096-row envelope;
overflow retains the semantic tree but marks interpretation incomplete without
publishing partial facets. Known empty trees/trait arrays remain empty. Source
fallback merges maps with current-source precedence and treats arrays/nulls
atomically; newer mint snapshots replace their previous semantic tree and traits.
Previously discarded custom metadata requires authenticated historical replay;
normalizer deployment alone cannot reconstruct it.

Finalization waits for every durable item and checks the original epoch, cursor and absence of an active window under the collection lock after provider I/O. Destructive pruning requires one exact Kupo slot/hash across all live-set partitions: a moving checkpoint retries instead of combining snapshots. Reaching a lagging Kupo ceiling cannot prune or mark a catalog complete. Catalog aggregates refresh at window completion (or a standalone repair), while market writes update their book/volume fields without rescanning asset metadata. Finalization derives collection count/title/media/mint dates/stats and preserves policy display evidence learned independently of catalogue completion. Native Adder/Ogmios mint witnesses supply hash-verified native scripts; a bounded `policy-status` queue also refreshes existing collections through the configured optional Koios endpoint. Each request contains at most 16 hashes (under its public 1 KB body limit), successful batches yield for one second, unknown results cool down for one day, and upstream outages defer the same job for five minutes without creating catalogue failure receipts. Koios JSON is accepted only if its reconstructed CBOR hashes to the exact policy ID. Unsupported, malformed or unverifiable scripts remain unknown. The full native Boolean/threshold script determines permanent expiry: an `after` condition alone is not a permanent lock, and an unrestricted alternative prevents expiry. `policyLocked` is evaluated at read time from immutable expiry facts; `policyExpiresAt` exposes a finite UTC deadline and `policyCheckedAt` records the evidence check. Open does not prove possession of signing keys or satisfaction of other mint conditions. These display-only updates never advance supply, cursors or completeness gates. CMS title/art/social fields remain protected from chain-derived refreshes. Collection identity counts normalize CIP-68 reference/user/fungible siblings while NFT eligibility excludes labels 100 and 333.

## Market discovery and reconciliation

`market-start` claims bounded created/spent streams for each watched address. `market-window` persists window membership and queues `scan-output` or deduplicated `spend-tx` work. `scan-output` decodes supported Aggro and external venue datums with bounded CBOR and writes listings/offers/activity. Registry outputs authenticate the collection token and refresh on-chain owner/royalty fields.

Aggro Ask and Bid datums must match their configured release script roles.
Advertised bids additionally require an inline datum and exact ADA-only escrow.
Unsupported outputs complete with diagnostics; reprocessing removes a previously
admitted invalid book row and refreshes its collection quotes atomically.
Policy resync identifies ADA-only bids by their datum target, with bounded child
hydration when that datum is unavailable. A revealed target outside the requested
policy completes without writing another collection. Confirmed consumption still
removes an output even when its datum is unsupported; structural refund parsing
remains independent so malformed owned outputs can be cancelled.

The same existing policy window hydrates ADA-only outputs from authenticated
foreign offer/swap profiles before applying the decoded target-policy filter.
This covers JPG V2 exact/collection offers, legacy JPG offers and JOB offers;
unknown script roles and opaque datums do not acquire another discovery path.
It does not widen the window or perform an all-history offer scan.

Spent windows reconcile every spent listing/bid and relevant new output. An unpublished datum on a produced output becomes an independent durable repair; it cannot block confirmed input consumption. Book removal uses the confirmed outref and canonical venue/offer IDs, even for unsupported outputs. Provider transport failures and incomplete settlement evidence remain retryable. Book reconciliation uses bounded Kupo output/spent history without requiring Blockfrost. Dense spent-slot hydration subdivides creation ranges and retains only the target transaction, with bounded aggregate memory and explicit retryable gaps. Aggro sale/accept accounting requires the native confirmed `spent_at.redeemer`, exact installed script address, and per-input tagged payout/NFT evidence and one unique transaction-wide service marker. Historical royalty changes do not alter a confirmed old split; validator payout minima permit overpayment and unused tags. Supported external Buy branches also require a pinned address, seller payment and NFT delivery. Unknown/shared redeemers and missing historical proof still reconcile the book as unlisting/cancellation, but do not contribute sale prices, volume or rankings. Kupo 2.10+ introduced optional spent redeemers; older migrated rows can remain null until the provider reindexes ([upstream changelog](https://github.com/CardanoSolutions/kupo/blob/master/CHANGELOG.md#2100---2025-01-03)). All affected book deletions/inserts, tombstones, activity/sales, per-item completion and window progress commit atomically. A historically spent successor cannot be resurrected by an older created-window delivery. Stable cursors only advance after all items finish.

Composed purchases retain each order's own source outref, payout tags, ordered
output offset and fee evidence. An Aggro service marker cannot satisfy a foreign
fee, and an indexed JPG V3/Wayup fee tag cannot satisfy another source outref.
Sales and volume use each order's proven price, excluding Aggro buyer service
fees and returned listing deposits. JPG V3's existing gross-price model includes
its datum payouts and mandatory venue fee. Duplicate produced outrefs reject the
whole projection. Duplicate delivery and projection failure retain the same
transaction-wide atomicity as individual purchases.

JPG V2 listed-offer acceptance requires retained canonical body metadata and both
exact source orders, with C1 redeemers and one required signer equal to the ask
owner. The offer buyer receives the requested NFT; distinct ordinary outputs to
the ask datum's full seller address carry the exact offer residual and complete
source ADA refund. Fixed offer payouts use separate remaining outputs. The
accepted offer contributes one sale at its escrow price. The consumed source ask
is removed without a second advertised-price sale or unlisting event. An
incomplete pair cannot fall back to the normal ask-price recognizer, even when
offer proceeds happen to cover the advertised ask payouts.
Seller residuals normalized upward to a current minimum output remain unproven
by this exact-residual recognizer. The listed-pair builder rejects such forms;
wallet-held historical fills with top-ups remain a separate accounting gap.

Migration `025_canonical_spending_inputs.sql` adds nullable canonical spending
references and the complete spending-redeemer index map to retained transaction
history. New successful bodies write both atomically; explicit empty sets remain
empty, while phase-2 failures and older rows have unavailable evidence. An exact
lookup resolves at most 256 retained input outrefs. Every indexed Plutus input
must resolve to an authenticated JPG V2 source with its matching C1 redeemer, and
the reviewed form allows at most two such inputs. The successful pinned JPG V2
program excludes other script hashes. Inputs absent from the complete redeemer
map may remain unresolved funding; the indexer does not infer their addresses.
Direct wallet fills additionally require an exact retained NFT source controlled
by the sole body actor, rather than inferring a seller from wallet change.

This migration is forward-only metadata retention, not a historical backfill.
Ordinary wallet outputs are still retained only by the existing watched/CIP-68
rules; there is no creator-transaction fallback or broad wallet-output capture.
Older rows without canonical references/redeemers/actor evidence, missing script
peers, and wallet fills whose exact NFT source was never retained remain
unclassified for sale accounting while confirmed books reconcile. A signed
market resync cannot manufacture these missing canonical sources. Establishing
historical coverage requires the reviewed isolated canonical replay workflow and
explicit source-retention evidence; current UTxOs or provider-only payouts are
insufficient substitutes.

Rollups recompute home/rankings, floor/volume/sales and top-sold windows from committed data. Listing/offer joins preserve ownership, venue capabilities, stable pagination/order and empty states. Mainnet slot timestamps are chain-derived, rather than wall-clock indexing time.

## Fencing, duplicates and recovery

`indexer_jobs` uses `FOR UPDATE SKIP LOCKED`, bounded attempts and active idempotency keys. Every claim increments a token. Workers renew every 30 seconds; renewal failure cancels their network work. Normal `Process` completion also cancels the job context: cancellation of an in-flight renewal during that cleanup is not a renewal failure. Actual renewal errors still cancel work. `Queue.Commit` locks the job, checks token/expiry before work and checks expiry again before commit. A late or replaced worker cannot persist item writes or progress.

`work_windows` and `window_completions` provide durable per-item completion. Duplicate deliveries cannot decrement pending twice. Completing the final item and handing off the cursor/next window occur in the same transaction as that item's writes. A dedicated signed-market resync generation is independent of catalog epochs advanced by mint discovery. Every policy market commit locks and rechecks that generation after provider reads; superseded workers cannot write current book, diagnostics, receipts or progress.

Failures retain bounded messages and retry state. Exhausted final claims become durable queue failures even when the process crashes without calling Fail. Recovery runs on a 30-second worker maintenance cadence, independently of 250 ms claim polling. A 30-minute cooldown allows at most three recovery generations; terminal failures retain `parked_at` and remain unresolved for operator attention, outside the eligible-retry index. Entity gap repairs stop automatic retries at 24 recorded attempts, keeping their unresolved/incomplete state. Gap repairs retain policy/address/window identity. A successful repair resolves its failure record. Failed/abandoned windows do not report completion.

Owner-signed resync captures distinct catalog and market generations and enqueues both with generation-specific keys atomically. Market initialization resets historical cursors once per generation, retires its obsolete lifecycle diagnostics and covers both created/spent streams through a frozen stable target. Detached datum retries remain independent. The public busy state lasts until both catalog and market work finish. The proof includes the resync domain, chain, policy and timestamp; current ownership and durable replay receipts prevent stale authority or duplicate accepted resyncs.

## Operations and verification

Use [Render operations](render-runtime.md) for baseline, backup/restore gating, private TLS and image rollout. [Pause/resume](indexer-pause.md) describes the broker and provider availability boundary. Inspect current cursor/window/pending/failure state before attempting repair; never delete progress tables to clear a stall.

Go tests include real PostgreSQL claim races, expired/duplicate workers, crash/retry, stale epochs, atomic spend/repost reconciliation, metadata/venue/query parity and rollups. Set an isolated loopback `TEST_DATABASE_URL` named `aggro_go_ci` to execute these tests. Fixture parity and read-only provider proof do not establish a completed mainnet backfill or successful ledger settlement.

## Operational limits and recovery

The retained 2160-slot delay is not a promise of immunity to Cardano rollbacks.
Unexpected rollbacks discard the entire uncommitted pull and fail for operator
review. Pause indexers, preserve cursor/window/failure evidence and verify provider
chain points before resuming. If the saved point no longer intersects, use the
[verified isolated replay and operator cutover](indexer-recovery.md) workflow to
rebuild books, sales, activity, tombstones and collection aggregates together.
Rewinding only `block_cursors` leaves derived history inconsistent.
Never erase production progress to make a worker green.

Inspect unresolved `queue_failures` (including `parked_at`) and
`index_sync_failures` regularly. Diagnose provider availability or malformed work
before an explicit signed resync or reviewed queue retry. Automatic caps do not
mean successful completion. Completed operational detail retains 14 days of
history. Maintenance trims bulky match/metadata detail from at most 500 jobs and
500 resolved failures, and diagnostic/debug detail from eight closed windows per
pass. Durable job IDs, claim tokens, idempotency keys, completion receipts, window
and resync/cursor state remain in SQL. Active, unresolved, parked, dormant and
signed-resync work, chain data and consumption tombstones remain protected.
See [selective evidence archives](evidence-archive.md) for the separate default-off
raw-payload eviction protocol. Deep-reorg recovery requires a verified isolated replay
and explicit operator cutover; it never performs automatic undo in production.
The authenticated Mary bootstrap is never used to rewind a fork.
