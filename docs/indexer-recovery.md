# Verified isolated replay

For the local PostgreSQL logical rehearsal and separately gated Cloud SQL recovery/cutover, see [Migration and evidence recovery](migration-recovery.md).

Use this workflow after a confirmed deep rollback or unrecoverable derived-state
defect. It is deliberately an operator action. Ordinary retries, signed resyncs
and the last-Allegra bootstrap do not rewind a saved chain point.

Recovery rebuilds the entire chain/catalog and market database from the fresh
baseline in a separate CloudNativePG cluster. It does not copy old books, sales,
activity, consumption tombstones, cursors or volume totals. The original database
remains intact. This workflow requires a backend image containing `replay-check`;
v0.1.6 and earlier do not contain that operator command.

Starting recovery fences new production database connections and stops the API
and both production indexers. The storefront shows its unavailable state during
this maintenance window, potentially for the duration of a historical replay.
There is no automatic cutover or trading enablement. Do not start a replay as a
routine health check on a healthy production system.

## Start and inspect

Choose a fresh identifier and an immutable release record whose SQL matches
production. Verify the GKE context, latest backup/restore proof and regional SSD
quota first. `DB_SIZE` below sizes the separate replay/recovery test volume; it
does not resize the primary. Account for extra compute and disk charges.

```bash
make status
make replay-start VERSION=v0.1.7 REPLAY_ID=oct14recovery DB_SIZE=100Gi
make replay-status VERSION=v0.1.7 REPLAY_ID=oct14recovery
```

The replay cluster has its own storage and CA, no public route and no GCS
identity. Workers use the existing scoped indexer database role, direct private
TLS and the same provider, concurrency and stability configuration. They run in
`cardano` with distinct names/selectors and separate durable queues in the replay
database. The source API and workers remain stopped; normal rollout, rollback
and secret targets refuse to run while recovery is active.

`postgres/replay-active` is a secret-free journal bound to the source cluster
UID, original database OID, replay cluster UID and complete immutable release
record hash. Compare-and-swap resource versions serialize operator transitions.
Successful prior recovery journals are archived as immutable ConfigMaps when a
new run starts. Keep the release record and recovery evidence with operator logs.

## Verify before cutover

Choose a minimum coverage slot from a reviewed, stable point on the verified
mainnet chain. It is a coverage floor, not a claim that every table is an exact
as-of snapshot of that slot. Replayed state may be newer.

```bash
make replay-verify VERSION=v0.1.7 REPLAY_ID=oct14recovery REPLAY_SLOT=180000000
```

Verification stops replay workers, fences their database, checks schema digests
and runs the image's private `replay-check` command. It verifies provider network
identity and the exact saved chain intersection, chain coverage, every configured
venue's created/spent coverage, complete catalog coverage, unresolved failures,
unfinished historical windows, spent outputs still in books and exact sales
volume totals. It records counts and the authenticated chain point. No HTTP
endpoint accepts recovery commands or synthetic UTxOs.

An incomplete replay stays paused and cannot cut over. Inspect its retained
jobs/windows/failures, fix the cause, then continue explicitly:

```bash
make replay-resume VERSION=v0.1.7 REPLAY_ID=oct14recovery
make replay-verify VERSION=v0.1.7 REPLAY_ID=oct14recovery REPLAY_SLOT=180000000
```

Resuming invalidates the prior proof. When the strict checks pass, review the
reported point/counts and representative catalog, market and activity rows via
private database access. Compare known mainnet outrefs, metadata, ordering and
sales to provider evidence before invoking cutover. Local fixture evaluation
does not establish ledger settlement.

## Explicit cutover

```bash
make replay-cutover VERSION=v0.1.7 REPLAY_ID=oct14recovery DB_SIZE=100Gi
```

The command verifies that every production/replay writer is stopped and both
databases remain fenced. It transfers owner-authored collection settings and CMS
revisions, approved immutable media metadata/generations and signed-write
receipts from the source. Ownership, royalties, supply, quotes and cursor fields
are kept from replay. A missing owner-edited policy cannot silently pass catalog
verification. Media object bytes remain private and unchanged in GCS.

It reauthenticates the frozen chain point before transfer, immediately before the
database swap and again after restore before reopening access. It checks
disk headroom, streams a native PostgreSQL dump into a new staging database on
the primary, verifies SQL digests and exact row counts for every table, and
terminates old pooled sessions. One PostgreSQL transaction renames `aggro` to
`aggro_archive_<id>` and the imported database to `aggro`, with OID preconditions
and an advisory lock. Both originals are retained: the archival database and the
separate replay cluster. No SQL or progress table is reset.

Before resuming workloads, it takes a new backup and verifies an isolated restore
of the replacement database. It then restores the original connection limit,
rolls the recorded API/indexer digests and verifies public HTTPS configuration.
Only that successful sequence marks recovery completed. It never changes the
contract release, signs a transaction or bypasses the market latch.

## Failures and retained evidence

Any failed preparation, verification, transfer, SQL swap or restore fails closed.
Do not manually un-fence the original database merely to turn readiness green.
Production data and intermediate clusters/databases remain available for review.
Native import is transactional; the two-name swap is also transactional. A crash
between renames rolls back both. OID checks reject replaced or substituted
databases; normal application commands cannot bypass the recovery journal.

Restore failure leaves workloads stopped. After restore and checkpoint checks
pass, workloads start; a subsequent rollout, HTTPS readiness or final journal
write failure can therefore leave them running while recovery remains unfinished.
If the swap committed and restore/readiness or the journal update was
interrupted, this command verifies both OIDs, repeats the fresh restore and
finishes the rollout:

```bash
make replay-finish VERSION=v0.1.7 REPLAY_ID=oct14recovery DB_SIZE=100Gi
```

If preparation or import failed before the swap, inspect the recorded phase,
source OID and retained replay/staging resources with an operator before retrying
or starting a replacement run. `replay-finish` refuses an uncommitted swap. There
is intentionally no command that discards this evidence or resumes a known
forked source automatically. Preserve the secret-free journal before any manual
repair. Never remove a database, cluster or PVC based only on a name prefix.

Recovery resources incur cost after completion. Remove only individually reviewed
replay/recovery test resources after the replacement has passed operational
checks; retain the archival database and backups for the agreed recovery period.
Ordinary image rollback keeps the replacement data and requires matching SQL
checksums. Reverting a database after new writes needs another reviewed recovery;
an image rollback does not reverse the data cutover.

## Verification evidence

Deployment tests mock all cloud operations and exercise phase/CAS/fencing/input
boundaries. Explicit isolated PostgreSQL tests verify owner/media/receipt merging,
OID-bound atomic database swaps and rollback after an injected failure between
renames. Go race/PostgreSQL tests cover the coverage gates, network mismatch and
forked saved checkpoints. A real production replay/cutover is not a routine test
and is not claimed by those local results.
