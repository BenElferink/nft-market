# Indexer architecture

The Go chain and market Deployments share a PostgreSQL persistence/queue module but have separate claim loops and cursors. Each coordinator fetches a bounded provider window, persists its item membership and fans out durable item jobs. Network work occurs outside SQL transactions. Item writes, fenced completion and cursor handoff occur together inside one transaction.

```mermaid
flowchart LR
  CH[Chain indexer] --> Q[(PostgreSQL queues and windows)]
  MK[Market indexer] --> Q
  CH --> P[Kupo / verified Ogmios / optional history]
  MK --> P
  Q --> DB[(Catalog / book / activity / rollups)]
  API[Go public API] --> DB
  WEB[Next.js storefront] --> API
```

Claims use monotonic fencing tokens and expiring leases; duplicate deliveries use durable per-item completion records. A replaced/expired worker cannot mutate data or advance a cursor. Stable scans remain 2160 slots behind tip. Four policy shards and separate created/spent venue streams keep progress independent. Early external/catalog indexing works with no Aggro release installed.

See [pipeline behavior, concurrency and recovery](indexer-pipelines.md), [deployment/backup sequencing](gke.md) and [pause/resume](indexer-pause.md). The former Node backend and direct Vercel database boundary have been removed.
