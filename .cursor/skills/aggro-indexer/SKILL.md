---
name: aggro-indexer
description: >-
  Go chain/market indexers in separate GKE Deployments with durable PostgreSQL
  queues. Use for discovery, metadata, resync, leases, retries, window progress,
  atomic book/sales reconciliation and operational pause/resume.
---

# Aggro indexing

Read [pipelines](../../../docs/indexer-pipelines.md) and [GKE](../../../docs/gke.md).
Implementation: `backend/internal/indexer`, `queue` and `store`.

| Entry | Trigger | Implementation |
| --- | --- | --- |
| Chain indexer | Deployment startup and durable scheduling | `backend chain-indexer` |
| Market indexer | Deployment startup and durable scheduling | `backend market-indexer` |
| Additional kick | Explicit operator command | `backend queue-kick chain|market` |
| Owner resync | Go `POST /collections/{chain}/{policy}/resync` | Signed owner proof, replay receipt, durable catalog/market work |

Vercel does not run indexer jobs, crons, database reads or authenticated provider
factories. Both Go processes run in `cardano`; internal PostgreSQL and pooler
run in `postgres`. GCS stores private media bytes; PostgreSQL stores catalog,
CMS, approved media metadata and job state.

Retain 2160-slot stability and current concurrency/shard defaults. Verify provider
network/chain points before work. An Aggro manifest is optional for early external
venue/catalog backfill. Do not invent a fake seed or enable foreign spending.

Every affected lifecycle must cover producer, persisted payload, claim token,
lease renewal/expiry, provider decoding, atomic writes, per-item receipt,
cursor/next-window handoff, retry/failure state and API consumers. Unsupported
immutable outputs complete with bounded diagnostics; provider outages retry.
Unavailable hash datums transfer to independent durable retries without holding
valid siblings. Dense market ranges subdivide and irreducible coverage parks
without advancing. Only confirmed branch/settlement evidence contributes sales
and volume; missing proof still reconciles the book.

Prefer in-pipeline repairs and signed UI resync. Pause by scaling the named Go
Deployments as documented; never reset production progress to hide a stall.
Keep `.monitor` output and secrets untracked. Existing applied SQL is immutable;
new schema changes are additive. Verify duplicate deliveries, crashes, stale
claims/epochs, transient/terminal failures and legitimate book/metadata behavior
with the guarded real loopback `aggro_go_ci` fixture and Go race tests.
