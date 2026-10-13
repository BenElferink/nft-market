# Go indexing pipelines

Implementation lives in `backend/internal/indexer`, `backend/internal/queue` and `backend/internal/store`. The fresh schema is `backend/migrations/001_init.sql`. Chain and market processes are separate Deployments in `cardano`, with durable PostgreSQL queues and independent progress.

## Startup and scheduling

Both workers verify any installed release script hashes/addresses, Ogmios network magic and authenticate a bounded Kupo checkpoint against the current chain before enqueueing work. A pruned Kupo port may prove recent bounded matches from known JPG v3/v2 addresses; current v3 addresses receive priority. For quiet venues, it can use that same address's unspent outputs created through the stable tip. At most three known addresses and two queries per address are used, each bounded by 8 MB, 20,000 matches and the caller's deadline. Wrong-network and unverifiable providers fail closed. An Aggro release is optional for external venues/catalog backfill; installing a valid release adds Ask/Bid/registry addresses to watched venues.

When supplied, the paired `X-Most-Recent-Checkpoint`/`ETag` headers on a valid bounded match response provide a checkpoint candidate even if the result is empty. The candidate still requires an exact Ogmios slot/hash intersection. Malformed, ambiguous or unverifiable headers never establish provider identity. Diagnostics report only transport/error categories, without provider URLs or credentials.

Each process kicks its pipeline on startup. Durable `chain-start` and `market-start` follow-ups keep work moving; `backend queue-kick chain|market` provides an explicit additional kick. There is no Vercel cron or request-side worker. Scaling a process to zero leaves queued work durable.

| Queue | Concurrent workers per process | Claim visibility |
| --- | --- | --- |
| `chain-indexer-discover` | 1 | 180 seconds |
| `chain-indexer-policy` | 2 | 180 seconds |
| `chain-indexer-asset` | 4 | 90 seconds |
| `market-indexer` | 2 | 180 seconds |
| `market-indexer-item` | 4 | 90 seconds |

The stable boundary is `tip - 2160` slots. Policy windows narrow on upstream failures to the existing 16000-slot floor. Market windows distinguish response/row overflow from outages, subdivide dense history down to a one-slot span, and park irreducible coverage with an explicit retryable failure and 30-minute cooldown. Neither advances merely because an upstream call failed. The base policy span is 1000000 slots; market spans are capped at 8000000. Four policy shards retain the existing concurrency/backpressure pattern. Retryable unresolved failures can pause discovery while repair work catches up.

## Catalog chain discovery

`chain-start` selects shard work and queues `chain-discover`. A fresh `block_cursors` row starts at height -1; discovery intersects origin and walks contiguous blocks rather than jumping to tip. Forward blocks must match height/slot ordering. An unexpected rollback fails for operator review instead of silently rewriting collected history.

Byron epoch-boundary headers omit slots and transactions in Ogmios and repeat the previous block's consensus difficulty. Discovery verifies their height and ancestor linkage, but persists only ordinary block points. It never invents a boundary slot; a pull ending at a boundary resumes from the preceding ordinary block and consumes that header again.

Mint quantities, including burns, identify changed policies/units. Each block's cursor update, policy epoch change, durable mint window and item deliveries share a database transaction. `policy-window` queries bounded Kupo history and enqueues `sync-asset` items. Supply changes preserve burned assets at quantity zero. Metadata supports CIP-25 and CIP-68, mixed hex/text asset keys, fragmented text/media and absent/malformed metadata. Quantity and large monetary values retain decimal precision.

Finalization waits for every durable item, prunes vanished live assets, derives collection count/title/media/mint dates/stats and updates known native-policy lock state at the stable tip. Unknown or malformed policy scripts leave lock status unknown. CMS title/art/social fields remain protected from chain-derived refreshes. Collection identity counts normalize CIP-68 reference/user/fungible siblings while NFT eligibility excludes labels 100 and 333.

## Market discovery and reconciliation

`market-start` claims bounded created/spent streams for each watched address. `market-window` persists window membership and queues `scan-output` or deduplicated `spend-tx` work. `scan-output` decodes supported Aggro and external venue datums with bounded CBOR and writes listings/offers/activity. Registry outputs authenticate the collection token and refresh on-chain owner/royalty fields.

Spent windows reconcile every spent listing/bid and relevant new output. Book reconciliation uses bounded Kupo output/spent history without requiring Blockfrost. Dense spent-slot hydration subdivides creation ranges and retains only the target transaction, with bounded aggregate memory and explicit retryable gaps. Aggro sale/accept accounting requires the native confirmed `spent_at.redeemer`, exact installed script address, and per-input tagged payout/NFT/service evidence. Historical royalty changes do not alter a confirmed old split; validator payout minima permit overpayment and unused tags. Supported external Buy branches also require a pinned address, seller payment and NFT delivery. Unknown/shared redeemers and missing historical proof still reconcile the book as unlisting/cancellation, but do not contribute sale prices, volume or rankings. Kupo 2.10+ introduced optional spent redeemers; older migrated rows can remain null until the provider reindexes ([upstream changelog](https://github.com/CardanoSolutions/kupo/blob/master/CHANGELOG.md#2100---2025-01-03)). All affected book deletions/inserts, tombstones, activity/sales, per-item completion and window progress commit atomically. A historically spent successor cannot be resurrected by an older created-window delivery. Stable cursors only advance after all items finish.

Rollups recompute home/rankings, floor/volume/sales and top-sold windows from committed data. Listing/offer joins preserve ownership, venue capabilities, stable pagination/order and empty states. Mainnet slot timestamps are chain-derived, rather than wall-clock indexing time.

## Fencing, duplicates and recovery

`indexer_jobs` uses `FOR UPDATE SKIP LOCKED`, bounded attempts and active idempotency keys. Every claim increments a token. Workers renew every 30 seconds; renewal failure cancels their network work. `Queue.Commit` locks the job, checks token/expiry before work and checks expiry again before commit. A late or replaced worker cannot persist item writes or progress.

`work_windows` and `window_completions` provide durable per-item completion. Duplicate deliveries cannot decrement pending twice. Completing the final item and handing off the cursor/next window occur in the same transaction as that item's writes. A dedicated signed-market resync generation is independent of catalog epochs advanced by mint discovery. Every policy market commit locks and rechecks that generation after provider reads; superseded workers cannot write current book, diagnostics, receipts or progress.

Failures retain bounded messages and retry state. Exhausted final claims become durable queue failures even when the process crashes without calling Fail. A bounded cooldown requeues them; gap repairs retain policy/address/window identity. A successful repair resolves its failure record. Failed/abandoned windows do not report completion.

Owner-signed resync captures distinct catalog and market generations and enqueues both with generation-specific keys atomically. Market initialization resets historical cursors once per generation, retires its obsolete lifecycle diagnostics and covers both created/spent streams through a frozen stable target. Detached datum retries remain independent. The public busy state lasts until both catalog and market work finish. The proof includes the resync domain, chain, policy and timestamp; current ownership and durable replay receipts prevent stale authority or duplicate accepted resyncs.

## Operations and verification

Use [GKE deployment](gke.md) for migration, backup/restore gating, private TLS and image rollout. [Pause/resume](indexer-pause.md) changes only workload replica counts. Inspect current cursor/window/pending/failure state before attempting repair; never delete progress tables to clear a stall.

Go tests include real PostgreSQL claim races, expired/duplicate workers, crash/retry, stale epochs, atomic spend/repost reconciliation, metadata/venue/query parity and rollups. Set an isolated loopback `TEST_DATABASE_URL` named `aggro_go_ci` to execute these tests. Fixture parity and read-only provider proof do not establish a completed mainnet backfill or successful ledger settlement.
