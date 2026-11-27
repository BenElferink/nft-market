# Explicit operator capabilities

`backend operator OPERATION ...` uses a separately supplied, temporary PG18
database-owner connection with pool size one. Startup checks actual ownership,
baseline identity and trading disabled. The five restricted runtime groups are
never accepted as this owner. No continuous service receives owner credentials.
The entrypoint has a five-minute operation bound and no signing or submission
operation.

| Operation | Behavior |
| --- | --- |
| `maintenance-status` | Reads the exact durable fence |
| `maintenance-recover KIND OWNER TOKEN RECEIPT_SHA256` | Reviewed exact compare-and-clear with atomic recovery evidence |
| `queue-kick chain` or `queue-kick market` | Fixed idempotent ordinary discovery enqueue |
| `chain-check` | Provider network, protocol and tip proof through the private broker |
| `replay-check SLOT` | Exact chain/venue/catalogue coverage, queue and economic checks; caller must stop writers |
| `loyalty-activate` or `loyalty-rewind` | Existing validated arguments, authenticated history proof and fenced repair |
| `datum-accept-unavailable MANIFEST.json [--apply]` | Exact bounded manifest validation; dry-run by default, fenced mutation only with `--apply` |
| `media-ref-backfill [--dry-run|--apply] [--inverse] [--batch-size N] [--scan-rows N] [--sleep D]` | Fenced `repair` rewrite of Pinata gateway media URLs to `ipfs://` references (and back); dry-run by default. See [operator maintenance](operator-maintenance.md#media-reference-backfill-nft-409) |
| `venue-history-backfill spacebudz --min-sales N --max-sales N --min-ada N --max-ada N` | Arms the bounded, resumable re-read of gated SpaceBudz.io history (#338) at the current cursor. The broker pages through it; the walk yields until it ends. It activates the gated watch fingerprint only when the observed Buy/Sell candidates fall inside the bounds. One chain read; no dry run. See [third-party venues](third-party-venues.md#spacebudzio-marketplace-indexing-only) |
| `venue-history-backfill spacebudz --resume --min-sales N --max-sales N --min-ada N --max-ada N` | Re-arms a halted SpaceBudz.io re-read from its last committed page, keeping that page's counts so the bounds apply to the whole run, with the current cursor as the new target. It refuses while a backfill is live, when no page was committed, when that run finished (held), or when the watch set or the stage's gated addresses changed since. It supersedes the halted run's recorded failures so the queue doesn't recover them. Its output names the job it continued and that job's last error. A page whose native source is unavailable waits 45 s and retries without spending an attempt, so an outage never ends the run |
| `collection-title-refresh [--dry-run|--apply] [--inverse MANIFEST] [--batch-size N] [--sleep D]` | Recomputes collection titles with the collection-refresh job's derivation; dry-run by default, fenced `repair` with `--apply`, conditional restore with `--inverse`. See [operator maintenance](operator-maintenance.md#collection-title-refresh-nft-440) |
| `collection-trait-facets-backfill [--dry-run|--apply] [--refreshed-before RFC3339] [--sleep D]` | Fills the trait facet tables one collection per transaction; dry-run by default, fenced `repair` with `--apply`. See [operator maintenance](operator-maintenance.md#collection-trait-facets-nft-445) |
| `install-assets-desk-name-index-v1` | Builds the desk's keyset index with `CREATE INDEX CONCURRENTLY` under an idle fence, two-hour bound; verifies an existing one and never drops it. See [operator maintenance](operator-maintenance.md#collection-desk-keyset-index-267) |
| `install-asset-latest-image-index-v1` | Builds the latest-mint media index the same way, two-hour bound; verifies an existing one and never drops it. See [operator maintenance](operator-maintenance.md#asset-latest-image-index-257) |

Provider operations use the private broker with the API TLS identity and named
read operations. The operator does not gain provider credentials or arbitrary
RPC/submission authority. Maintenance and queue-kick operations need no provider
client. [Maintenance ownership](operator-maintenance.md) defines failure recovery.

## Evidence and mutation boundaries

Loyalty SQL helpers lock and recheck the exact history cursor and repair token.
Activation imports no historical credit; rewind preserves immutable activation
and rolls back only later network accounting. Datum acceptance rechecks original
output identity, retained failure evidence and existing disposition under the
same repair owner. Bounded global-order claim locking avoids one unfinished-queue
scan per entry. The whole manifest is transactional.

The datum manifest read is bounded to 4 MiB plus one byte for parser rejection.
Its network must match configuration. Original datum CBOR/hash validation stays
in the engine, including evidence restored from a configured private archive.
Dry-run can populate a verified hot cache and hold temporary reader pins; it
never records accepted disposition or rewrites job/receipt state.

Archive reads retain exact network/key, manifest/provenance, immutable object
version, range, digest and original-payload checks. Absent, corrupt, wrong-version
or out-of-scope objects fail as evidence errors. SQL NULL remains unavailable or
archived bytes; empty text is not valid original CBOR. Interrupted reader pins
remain conservative until exact-owner termination is established.

This is a source contract, not proof of native owner provisioning, broker TLS,
AWS permissions, provider coverage or target recovery. Use
[Render operations](render-runtime.md) for release gates and
[accepted datum evidence](ogmios-history.md) for the retained data semantics.
