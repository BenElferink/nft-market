# SQL maintenance ownership

The fresh baseline retains a durable maintenance fence for explicit schema and
business repair work. It is separate from worker/source leases and does not stop
application writers. Restore or replay orchestration must separately quiesce and
verify every relevant writer.

`operations.platform_change_fence` stores a nonexpiring kind, unpredictable
owner, monotonic token and start time. Advisory key `1095191378` serializes
admission and recovery. A crash releases the physical session lock but does not
clear the durable row. There is no age-based takeover.

The explicit `backend operator` entrypoint requires trading disabled, the actual
PG18 database owner and a one-connection pool. Continuous services reject that
identity. It is temporary operator authority, not a sixth runtime role. See
[operator capabilities](operator-capabilities.md) for supported operations.

Mutating loyalty operations and applied accepted-datum manifests claim a
`repair` owner. Argument validation happens before admission. After admission,
provider/proof/business errors, cancellation, crashes or a failed release retain
the owner. A successful business commit followed by lost release acknowledgement
requires inspection; never blindly repeat the mutation.

`maintenance.Run` returns its short acquisition connection before business or
provider work, carrying the exact fence in the operation context. Fixed SQL
repair functions lock and recheck that owner/token in their transaction. Stale,
released or recovered tokens cannot authorize later writes. The functions use
schema-qualified objects and fixed search paths.

## Abandoned-owner recovery

1. Stop new operator work and inspect the exact database target and fence with
   `backend operator maintenance-status`.
2. Prove the original process and SQL work ended. Inspect ambiguous commits and
   resulting business/schema state. Elapsed time and a closed local connection
   alone are insufficient proof.
3. Retain a reviewed external receipt identifying the target, kind, owner, token,
   physical termination evidence and resulting state. Supply its real lowercase
   SHA-256 digest to
   `backend operator maintenance-recover KIND OWNER TOKEN RECEIPT_SHA256`.
4. Read the fence and atomic recovery record, then explicitly decide whether to
   resume the original work. New owners receive later tokens.

Do not clear fence tables manually or give continuous runtime roles recovery
access. A read-only replay check does not itself protect an external restore or
stop writers. [Backup recovery](render-backups.md) and
[Render operations](render-runtime.md) retain separate named-target acceptance.

## Media reference backfill (#252)

`backend operator media-ref-backfill [--dry-run|--apply] [--inverse]
[--batch-size N] [--scan-rows N] [--sleep DURATION]` converts stored Pinata gateway media URLs to
the `ipfs://` content reference the indexer writes since #251 (see
[media delivery](media-delivery.md#stored-form)). It is a repair, not a forward
upgrade: `--apply` claims a `repair` owner like the loyalty commands, and
`baseline/forward.go` is untouched. The default is a dry run, which only reads and
claims no fence.

**What converts.** A literal prefix swap, not `indexer.CanonicalMediaRef`, which
re-escapes paths and drops fragments and so is not lossless. Forward: a value that
starts with `https://gateway.pinata.cloud/ipfs/` becomes `ipfs://` plus the rest,
byte for byte (spaces, non-ASCII, parentheses, `#frag`, `%zz`, `?filename=a+b` all
survive). Inverse: a value that starts with `ipfs://` becomes the gateway prefix
plus the rest. Every other value (other hosts, `http`, uppercase host, other
gateways, Arweave, `/media/`, `data:`) is left unchanged in both directions. The
tests assert that forward then inverse is byte identical.

**Fields converted** (the only places our writers put a media string):

| Table | Columns and JSON paths |
| --- | --- |
| `catalogue.assets` | `image`, `body.image`, `body.files[].src` |
| `catalogue.listings` | `body.image`, `body.files[].src` (copied from the asset at index time) |
| `catalogue.offers` | `body.image`, `body.files[].src` (no current writer sets them; included for legacy rows) |
| `catalogue.sales`, `catalogue.activity` | `body.image` (copied from the listing or event) |
| `catalogue.collections` | `logo`, `banner`, `body.logo`, `body.banner`, `body.latestMintImage` |

Each is merged key by key, so `body.metadata` (the raw on-chain tree), `socials`
and every other key keep their stored bytes. Per table the dry-run JSON gives
`gatewayRows` and `ipfsRows` for each column and path, `eligibleRows` (rows the
current direction would change) and `bodyGatewayOutsideMetadata` (rows whose body,
minus `body.metadata`, still contains `gateway.pinata.cloud/ipfs/` anywhere),
`nonObjectBodyRows` (bodies that are not JSON objects: their text columns convert,
the body is left alone) and `gatewayBodyKeys`, the top-level body keys other than
`metadata` that still hold a gateway URL, by name with a row count (for example
`traits`), so residue in untargeted keys is reviewed by name. `body.metadata` is
raw on-chain evidence and is never rewritten or listed. All counts are read in one
read-only transaction.

**Deliberately not converted.**

- `operations.home_rollups` holds derived copies of collection and sale bodies and
  is rebuilt from the converted tables on every market pass (`RefreshHome`).
- `application.media` has no URL columns (bucket, key, version, hash, size).
- `catalogue.chain_history_*`, `body.metadata` and datum bytes are raw on-chain
  evidence; never rewrite them.
- `collectionLogo` and the `/api` media fields are computed at read time from
  `collections.logo`.
- `catalogue.activity_members`, `sale_members`, `market_order_members` and
  `market_volume_totals` carry no media.

**Triggers and guards.** `evidence_archive_write_guard` is a statement trigger on
`catalogue.listings` and `catalogue.offers`. It takes `evidence_archive_guard`
row 1 `FOR SHARE`, so it never forbids the update but waits while an archive
window holds that row exclusive. Each batch sets `lock_timeout` 5s and retries lock
timeouts and deadlocks up to five times, then fails; a failure retains the fence
owner as for every repair (inspect with `maintenance-status`, recover per the
section above, rerun). The row triggers on `listings`, `offers`, `sales` and
`activity` (`maintain_*`) delete and reinsert member rows for each updated row
without changing them, and the sales volume trigger sees a zero delta, so the
member and volume tables are identical afterwards (tested). Keep the default
200 ms pause so their writes and WAL stay bounded.

**Live services.** The run does not suspend any service. A live broker worker and
the API are tolerated: each batch takes row locks only, the fence recheck serializes
against other maintenance, and every commit by a #251 indexer writes `ipfs://`,
so its fresh writes cannot undo the conversion. History reprojection and
window syncs also write `ipfs://` since #289 (they used to copy the gateway form
retained in `chain_history_assets.metadata` back over converted rows), so a
nonzero `eligibleRows` after policy windows have run now means a stale copy, not
reprojection. Since the second #289 fix, the listing, offer, sale and activity
writers also convert the gateway form before writing, so a listing snapshot or
event taken before the run cannot write it back either. Both the broker and API
images that carry that fix must be live before `--apply`; an older writer can
re-dirty rows the apply just converted. A CMS save keeps the stored bytes
when the echoed value is the same media (#251), so a form opened before the run
does not. The mandatory second pass below catches the rest, and `--apply` may be
rerun as often as needed.

**Preconditions.**

- #251 is deployed everywhere (readers accept both forms and the indexer writes
  `ipfs://`), and the API and storefront releases that read both forms are live.
- Indexer queue check (read-only). The queue need not be empty on a live indexer,
  but there should be no large backlog or stuck work before starting, and the same
  query is the check before any rollback:

  ```sql
  SELECT queue, count(*) AS unfinished, count(*) FILTER (WHERE locked_until > now()) AS leased
  FROM operations.indexer_jobs WHERE finished_at IS NULL AND attempts < max_attempts
  GROUP BY queue ORDER BY queue;
  SELECT count(*) AS unresolved_failures FROM operations.queue_failures WHERE resolved_at IS NULL;
  ```

  Also confirm `backend operator maintenance-status` shows no owner, and that no
  evidence archive window is running.
- Disk headroom. Every eligible row writes a new tuple, including the TOASTed
  `body` on assets and listings, and the jsonb expression indexes on listings,
  offers and activity prevent HOT updates, so indexes grow too. Dead tuples are
  only reclaimed by vacuum afterwards. Record the sizes before the run:

  ```sql
  SELECT c.oid::regclass AS "table", pg_total_relation_size(c.oid) AS bytes,
         pg_size_pretty(pg_total_relation_size(c.oid)) AS size
  FROM pg_class c
  WHERE c.oid IN ('catalogue.assets'::regclass, 'catalogue.listings'::regclass,
                  'catalogue.offers'::regclass, 'catalogue.sales'::regclass,
                  'catalogue.activity'::regclass, 'catalogue.collections'::regclass)
  ORDER BY 2 DESC;
  SELECT pg_size_pretty(pg_database_size(current_database())) AS database_size;
  ```

  Confirm free database disk of at least about 1.5 times the summed table sizes,
  plus WAL and point-in-time-recovery headroom (Render's disk and backup metrics),
  before applying. If it is short, grow the disk first or run with a smaller
  `--batch-size` and vacuum between tables (the run is resumable).
- Trading is disabled: the entrypoint refuses `MARKET_IS_LIVE=true`. This command
  neither signs nor submits anything.
- A recent database backup exists. The inverse restores the old form but is not a
  substitute for a backup.

**Running it in production.** Use a dedicated temporary operator workload inside
the private Render network, as for the other owner commands ([Render
operations](render-runtime.md)): a one-off job or operator shell on the exact image
digest that contains this command, Docker command
`/app/entrypoint operator media-ref-backfill ARGS`. Configure it like the other
operator workloads: `RUNTIME_PLATFORM`, `DATABASE_CONNECTION_MODE` and
`DATABASE_SSL_SERVERNAME` as on the services, `DATABASE_MAX_CONNECTIONS=1`,
`MARKET_IS_LIVE=false`, and the temporary database-owner connection string in
`DATABASE_URL`. `DATABASE_OWNER_URL_FILE` must be unset (it is reserved for the
fixed upgrade commands) and no runtime service ever receives the owner URL. The
operator supplies the secret; nobody pastes or prints it, and its removal after the
run is part of the procedure. The run has a six-hour bound. A shell disconnect or
timeout stops it safely: recover the retained fence (see above), then rerun to
continue. Lock timeouts, deadlocks and fence advisory-lock contention
("maintenance owner is unavailable") are retried up to five times per batch.

**Procedure.**

1. Dry run: `... operator media-ref-backfill`. Record the JSON. Review each table's
   `eligibleRows`, `nonObjectBodyRows` and `gatewayBodyKeys`, and compare
   `gatewayRows` per field with `eligibleRows`.
2. Apply: `... operator media-ref-backfill --apply` (tune `--batch-size`, up to
   5000, `--scan-rows`, up to 50000, and `--sleep`; defaults 1000 rows, 5000 keys
   and 200 ms). Each table is walked by primary key in windows of `--scan-rows`
   keys, one short transaction per window with row locks only, converting at most
   `--batch-size` eligible rows of that window (a full batch continues in the same
   window). Every statement is a primary-key range read bounded by the window, so
   its time does not depend on how far away the next eligible row is; before #289
   the batch that reached the end of the eligible rows scanned the rest of the table
   and hit the 120 s statement timeout on production `assets`. Each
   transaction first rechecks the exact repair owner and token. Progress goes to
   stderr; the final JSON has `changedRows`, `batches` and `after`. Watch disk while
   it runs, every few minutes:

   ```sql
   SELECT pg_size_pretty(pg_database_size(current_database())) AS database_size;
   SELECT relname, n_live_tup, n_dead_tup, last_autovacuum
   FROM pg_stat_user_tables
   WHERE schemaname = 'catalogue' AND relname IN ('assets','listings','offers','sales','activity','collections');
   ```

   Together with the disk metric, stop the job (it is resumable) if free space
   falls below about 20 percent or the growth projects past the recorded headroom,
   vacuum, add space, and continue.
3. Second pass (mandatory): run the dry run again. Every table must show
   `eligibleRows` 0 before the run is accepted. If a table does not (a stale
   in-memory copy wrote the gateway form back), run `--apply` again and repeat the
   dry run until it is 0.
4. Acceptance check, recorded for all six tables. Each query must return 0:

   ```sql
   SELECT 'assets' AS t, count(*) FROM catalogue.assets
     WHERE image LIKE 'https://gateway.pinata.cloud/ipfs/%'
        OR (CASE WHEN jsonb_typeof(body)='object' THEN body-'metadata' ELSE body END)::text LIKE '%gateway.pinata.cloud/ipfs/%'
   UNION ALL SELECT 'listings', count(*) FROM catalogue.listings
     WHERE (CASE WHEN jsonb_typeof(body)='object' THEN body-'metadata' ELSE body END)::text LIKE '%gateway.pinata.cloud/ipfs/%'
   UNION ALL SELECT 'offers', count(*) FROM catalogue.offers
     WHERE (CASE WHEN jsonb_typeof(body)='object' THEN body-'metadata' ELSE body END)::text LIKE '%gateway.pinata.cloud/ipfs/%'
   UNION ALL SELECT 'sales', count(*) FROM catalogue.sales
     WHERE (CASE WHEN jsonb_typeof(body)='object' THEN body-'metadata' ELSE body END)::text LIKE '%gateway.pinata.cloud/ipfs/%'
   UNION ALL SELECT 'activity', count(*) FROM catalogue.activity
     WHERE (CASE WHEN jsonb_typeof(body)='object' THEN body-'metadata' ELSE body END)::text LIKE '%gateway.pinata.cloud/ipfs/%'
   UNION ALL SELECT 'collections', count(*) FROM catalogue.collections
     WHERE logo LIKE 'https://gateway.pinata.cloud/ipfs/%' OR banner LIKE 'https://gateway.pinata.cloud/ipfs/%'
        OR (CASE WHEN jsonb_typeof(body)='object' THEN body-'metadata' ELSE body END)::text LIKE '%gateway.pinata.cloud/ipfs/%';
   ```

   `body.metadata` is raw on-chain evidence and is never rewritten, so it is
   excluded; the check is "no gateway URL anywhere outside `metadata`". A nonzero
   count means a value that lacks the exact prefix or sits in an untargeted key;
   the dry-run `gatewayBodyKeys` names those keys. Review them by name (for
   example `traits`) before accepting; do not widen the command without a ticket.
5. Reclaim space: run `VACUUM (ANALYZE)` outside a transaction (for example from
   psql) on each of the six tables:

   ```sql
   VACUUM (ANALYZE) catalogue.assets;
   VACUUM (ANALYZE) catalogue.listings;
   VACUUM (ANALYZE) catalogue.offers;
   VACUUM (ANALYZE) catalogue.sales;
   VACUUM (ANALYZE) catalogue.activity;
   VACUUM (ANALYZE) catalogue.collections;
   ```

   Re-record the step 1 size query. Plain vacuum makes space reusable but does not
   shrink files; do not run `VACUUM FULL` without a separate decision.
6. Refresh derived copies: `backend operator queue-kick market` makes the next market
   pass call `RefreshHome`, which rebuilds `operations.home_rollups` from the
   converted tables. The public API read cache is in process with a 5 s or 60 s TTL
   and needs no flush. Collection pages read `collections.body` directly. Until the
   rebuild the home page serves the old form, which every reader accepts.
7. Remove the temporary owner URL and operator workload, then record the dry-run,
   apply, second-pass and acceptance output on the ticket.

**Rollback.** The inverse only makes sense once #251's indexer is no longer
running: otherwise it writes `ipfs://` again. In order:

1. Roll back the #251 release of the Render roles (broker indexer and API) and
   confirm the old version is serving. The storefront stays as it is: it reads both
   forms. Never roll it back with `vercel rollback`; fix it forward if needed. Until
   the inverse finishes, the pre-#251 API matches files by exact string, so
   converted rows briefly miss on the files route.
2. Wait until the queue check above shows no leased work from the #251 version.
3. Dry run: `... operator media-ref-backfill --inverse`.
4. Apply: `... operator media-ref-backfill --apply --inverse`.
5. Second pass: the inverse dry run must show `eligibleRows` 0 for every table, then
   `queue-kick market` and vacuum as above.

The inverse converts every `ipfs://` value on the same fields, including ones the
indexer wrote after #251, so it restores the gateway form on all rows, not only
backfilled ones. Backfill then inverse on rows that were all gateway-form is byte
identical (tested); a backup restore is the fallback for anything else.

## Collection title refresh (archived NFT-440)

`backend operator collection-title-refresh [--dry-run|--apply] [--inverse
MANIFEST] [--batch-size N] [--sleep DURATION]` recomputes `collections.title`
and `body.title` for every collection with `store.DeriveCollectionTitle`, the Go
form of the rules the collection-refresh job applies in SQL (a test compares the
two on fixture policies). The job recomputes a title only when a policy's assets change, so
dormant collections keep titles derived before the archived NFT-440 fix until this runs.
Re-enqueuing every policy is not an option: it reruns the whole aggregation and
leaves no diff or undo.

**What changes.** Only the title, in both columns. A collection is skipped when
`title_owner_set` is true (the owner's title is never overwritten), when it has
no non-reference assets, or when the derived title already equals the stored one.
Assets and their stored stems are untouched. The derivation reads the same
inputs as the job: CIP-68 reference tokens (`000643b0`) excluded, the minimum and
maximum stored `collection_stem` in C collation.

**Output.** Every proposed change is one JSON line on stdout,
`{"policy":"…","old":"…","new":"…"}`. The last line is a summary object whose
`summary` key holds the counters (`scanned`, `ownerSet`, `noAssets`,
`unchanged`, `unsafeSkipped`, `planned`, `applied`, `skippedChanged`).
`unsafeSkipped` counts changes the inverse could not restore (a policy that is
not 56 hex characters, or a title over 1000 bytes); they are not written. Progress goes to stderr. Save stdout: it is the manifest the
inverse needs. The default is a dry run: it reads in read-only transactions and
claims no fence.

**Apply.** `--apply` claims a `repair` fence like `media-ref-backfill`
(same workload configuration and six-hour bound, see
[Media reference backfill](#media-reference-backfill-nft-409)). It walks
collections by `policy_id` in keyset batches (default 200, up to 2000). Each
batch is one short transaction that rechecks the exact fence, locks the batch's
collection rows with the lock the refresh job takes, then reads their stems in a
second statement (so the snapshot is taken after the lock and cannot predate a
refresh that held it), and runs
`UPDATE … SET title=$new, body=body||{'title':$new} WHERE policy_id=$1 AND
title_owner_set IS NOT TRUE AND title=$old`. A title that changed in the
meantime no longer matches `$old`, so a concurrent refresh is never overwritten
and a rerun is a no-op. Lock timeouts and deadlocks are retried as in the media
backfill. Manifest lines are written after the batch's updates, just before the
commit, and only for rows that updated, so a retried batch never leaves a stale
or conflicting line.

**Batch size.** A batch holds one row lock per collection while it aggregates
those collections' assets, and a single policy can have 164k assets. For the
production apply, pass a small `--batch-size` (start at 10-25): large batches
keep many collection rows locked, blocking the refresh job and asset ingestion
on them, for as long as the biggest policy in the batch takes to aggregate. A
dry run takes no row locks and can use the default.

**Procedure.**

1. Dry run, saving stdout: `... operator collection-title-refresh >titles.jsonl`.
   Review the summary and the changes. Attach the summary to the ticket.
2. Apply, after approval: `... operator collection-title-refresh --apply
   --batch-size 25 >titles-applied.jsonl`.
3. A second dry run must plan 0 changes. Run `... operator queue-kick market`
   so the home page's top-collections rollup picks up the new titles.

**Rollback.** `... operator collection-title-refresh --inverse titles-applied.jsonl`
is a dry run that counts the rows it would restore; add `--apply` to restore each
old title where the title still equals the manifest's new one. A title changed
since (by a refresh or an owner) is left alone and counted as `skippedChanged`.
Run `queue-kick market` afterwards, as above. The inverse lasts only while the
archived NFT-440 derivation is rolled back too: the next asset change of a policy
re-derives the new title. The manifest is validated first: 56-hex policies, a non-empty new title, titles up to 1000
bytes (an old title may be empty), no unknown fields, no policy repeated with different titles.

## Collection trait facets (archived NFT-445)

`backend operator collection-trait-facets-backfill [--dry-run|--apply]
[--refreshed-before RFC3339] [--sleep DURATION]` fills the
[trait facet tables](render-database-baseline.md#collection-trait-facets-upgrade).
It selects collections that have no computed set and, with `--refreshed-before`,
also those whose set is older than that instant. The default is a dry run that
only counts `collections` and `pending`.

`--apply` claims a `repair` fence, like the media backfill (same workload
configuration and six-hour bound). Do not run it alongside that backfill or the
title refresh: only one can own the fence. For each selected collection it opens
one transaction, rechecks the fence, takes the collection row lock the refresh
job takes, and runs only the facet statement, bounded to 120 seconds. It changes
no collection row, so `updated_at` and the sitemap do not move. The default pause
between collections is 50 ms. Re-enqueueing the refresh was not used: it repeats
the whole aggregation, and thousands of jobs on the single policy worker would
delay every live refresh behind them.

A lock timeout or deadlock gets five attempts. A collection that still fails
that way, or exceeds the statement bound, is listed in `failed` and left. The run
finishes the others, releases its fence, prints the result and exits nonzero.
Any other error stops the run, names the policy and retains the fence (recover
it as above). In both cases **rerun the same command, with the same instant**: it
selects only what is still pending, so it resumes.

**Before starting.** Record the database's free storage (autoscaling is off) and,
for a small collection, its current `view=all` `facets` for comparison in step
5. Locally a stored pair took about 140 bytes including the index, and a set is
bounded at 250,000 pairs. Watch
`pg_total_relation_size('catalogue.collection_trait_facets')` during the run and
stop it if free storage runs low.

**Release order.** It needs per-service image deploys by digest. The GitHub
delivery workflow cannot be used for this release: it publishes and deploys in
one run, and step 1 needs the published image before either deploy.

1. Publish the image. From it, run `operator install-collection-trait-facets-v1`
   as a fixed owner command, then run it again and expect `applied:false`. The
   running images ignore the new tables. The API and active broker of this image
   do not start without them.
2. Deploy the broker and wait until the previous instance is gone.
3. Deploy the API. Until the backfill reaches it, a collection over 25,000 rows
   shows no filters; smaller ones are aggregated per request. The API goes first
   because its image carries the backfill command, and its deploy would end an
   operator shell.
4. Note the UTC time as T, no earlier than the end of step 2: during that overlap
   the previous broker can change a collection whose set the new one already
   wrote. Run the backfill dry run with `--refreshed-before T`, then
   `--apply --refreshed-before T`. Expect an empty `failed`. `after.pending` is
   0, apart from collections created during the run, which their first refresh
   computes.
5. Load `/collections/cardano/<policy>/desk?view=all` for the recorded small
   collection: its facets match, apart from changes since. A large collection
   has a non-zero row count in `catalogue.collection_trait_facets`.

**Rollback.** Roll back the API, the broker or both to the previous image. It
needs no schema change: those images ignore the tables. A previous broker stops
maintaining the facets, so a current API beside it serves aging sets. When the
broker moves forward again, repeat step 4 with a new T. Do not drop the
tables while a current API or active broker is deployed, because neither starts
without them.

## API login capacity (#373)

`backend operator raise-api-login-capacity-v1` raises the API login's
connection cap from 4 to 32, so the API can run eight pool connections on each
of two instances through an overlapping deploy. It takes no arguments and needs
the temporary owner connection string in `DATABASE_URL` (same workload
configuration as the index installs, `MARKET_IS_LIVE=false`). It changes only
that role's `CONNECTION LIMIT`. The output is `login`, `connectionLimit`,
`applied`, `baseIdentity` and `tradingEnabled:false`. A rerun reports
`applied:false`. Any cap other than 4 or 32 is refused for inspection.

Order:
1. Deploy an API image that accepts either cap, still with the default pool
   of two. An older image verifies the cap exactly, so running the command
   first would refuse that image's new connections.
2. Run the command and confirm `applied:true`, then rerun it and confirm
   `applied:false`.
3. Set `DATABASE_MAX_CONNECTIONS=8` on the API service and raise it to two
   instances. A pool above two refuses to start while the cap is still 4.

Rollback: set `DATABASE_MAX_CONNECTIONS` back to 2 (or unset it) first, then
the cap can return to 4 with `ALTER ROLE aggro_render_api_login CONNECTION LIMIT 4`
as the owner.

## Collection desk keyset index (#267)

`backend operator install-assets-desk-name-index-v1` builds the
[assets desk name index](render-database-baseline.md#assets-desk-name-index)
that the desk's keyset pages read. It takes no arguments. Run it like the media
backfill (same workload configuration, `MARKET_IS_LIVE=false`, the temporary
owner connection string in `DATABASE_URL`, `DATABASE_OWNER_URL_FILE` unset).
The bound is two hours: an exception to the 30-minute deadline of the fixed owner
commands, because a concurrent build over every asset outlasts it. The same bound
is set as the session's `statement_timeout` (less 30 seconds), so a build that
runs out stops on the server and releases its locks, leaving an INVALID index
(see **Failure**). The output is `index`, `applied`, `baseIdentity` and
`tradingEnabled:false`.

**Before starting.**

- Record the database's free storage (autoscaling is off). The index is about
  the size of `assets_policy_fetched`: locally 49 MB beside 54 MB for 300,000
  assets. Read the live size with
  `SELECT pg_size_pretty(pg_relation_size('catalogue.assets_policy_fetched'))`.
- Run two read-only data checks and attach the counts to the ticket:
  `SELECT count(*) FROM catalogue.assets WHERE chain='cardano' AND name IS DISTINCT FROM body->>'name'`
  and `SELECT count(*) FROM catalogue.listings WHERE NOT (body ? 'marketOrder') AND collection_policy_id<>left(unit,56)`.
  Both are expected to be 0. A non-zero first count shifts only the visible
  order of the affected NFTs. A non-zero second count shows those NFTs as
  unlisted in their collection, never twice and never missing.

- Pick the window. Not between 03:00 and 03:45 UTC: the nightly backup holds a
  repeatable-read snapshot for at least 16 minutes, and the build's wait phases
  block on it. Not while a broker release is in progress, nor overlapping one.
- Record the history pull's `discover` commit time per KB (`commit_ms` over the
  batch size) for the 6 hours before the build. Every new asset row now writes
  one more index entry on a 1-vCPU database whose history commit paces the chain
  walk.

**Release order.** The API image works with or without the index, so the order is
free. The usual order is:

1. Deploy the API. Without the index it pages the same rows with whole-collection
   sorts, as before, and logs that the index is missing.
2. Off-peak, run the command once and expect `applied:true`. Run it again and
   expect `applied:false`. The build holds no lock that blocks the API or the
   broker, but it adds load to a CPU-bound database for its duration.
3. Deploy the storefront, which reads `nextAssetCursor`. It also works against an
   API without cursors, by offset.
4. Record the same `discover` commit time per KB for the 6 hours after the build,
   and put both on #267 with the live desk timings.

**Failure.** A cancelled or failed build (shell disconnect, bound, a lock or
deadlock in its final phase) can leave `catalogue.assets_desk_name` INVALID.
The command then refuses to continue, and the API keeps warning. Inspect it with
`SELECT indisvalid FROM pg_index WHERE indexrelid='catalogue.assets_desk_name'::regclass`.
The command never drops an index. The owner drops it with
`DROP INDEX CONCURRENTLY catalogue.assets_desk_name`, then reruns the command,
in a window chosen as above. Nothing else depends on the index.

**Rollback.** Roll the API or the storefront back to the previous image. Neither
needs a schema change. The previous images ignore the index, and an index left
in place only costs storage and write overhead. Drop it as above only to reclaim
that.

## Asset latest image index (#257)

`backend operator install-asset-latest-image-index-v1` builds the
[asset latest image index](render-database-baseline.md#asset-latest-image-index).
The latest-mint media lookup that collection refreshes and discovery run under
the history lock reads it newest first: the newest imaged NFT, and only when
there is none, the newest imaged row of any kind. Without the index the lookup
returns the same row: a policy with an NFT is read once, as before, and one
without is read twice.
Run it exactly like the [desk index](#collection-desk-keyset-index-267): no
arguments, the same workload configuration, `MARKET_IS_LIVE=false`, the temporary
owner connection string in `DATABASE_URL`, `DATABASE_OWNER_URL_FILE` unset, and a
two-hour bound that is also the session's `statement_timeout` (less 30 seconds).
The output is `index`, `applied`, `baseIdentity` and `tradingEnabled:false`.

**Before starting.**

- Record free storage (autoscaling is off). The index is a little smaller than
  `assets_policy_fetched`: locally 304 MB beside 352 MB for 2.64 million assets.
- Record the `WITH mint AS` statements in the Postgres slow-statement log (count,
  total, p50 and p95) and the history pull's `discover` commit time per KB
  (`commit_ms` over the batch size) for the 6 hours before the build.
- Pick the window: not between 03:00 and 03:45 UTC (the nightly backup holds a
  snapshot the build's wait phases block on), and not during or overlapping a
  broker or API release.

**Run.** The image with the new lookup and the build can come in either
order. Run the command once and expect `applied:true`, then again and
expect `applied:false`. The build holds no lock that blocks the API or the
broker, but adds load to the database while it runs.

**After.** Record the same slow-statement figures and `discover` commit time
per KB for the 6 hours after the build, once ingestion runs, and put both on
#257.

**Failure.** A cancelled or failed build can leave
`catalogue.assets_policy_latest_image` INVALID; the command then refuses to
continue. Inspect it with
`SELECT indisvalid FROM pg_index WHERE indexrelid='catalogue.assets_policy_latest_image'::regclass`.
The command never drops an index. The owner drops it with
`DROP INDEX CONCURRENTLY catalogue.assets_policy_latest_image`, then reruns the
command in a window chosen as above.

**Rollback.** No image needs the index, and the previous images ignore it. Drop
it as above only to reclaim storage and write overhead.
