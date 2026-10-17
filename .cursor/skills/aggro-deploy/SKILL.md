---
name: aggro-deploy
description: >-
  Deploy the Next.js storefront on Vercel and the Go API/indexers on GKE.
  Use for images, literal backend secrets, migrations, backups, verified
  cluster context, rollback, contract releases and production launch gates.
---

# Aggro deployment

Canonical runbooks: [GKE](../../../docs/gke.md), [launch](../../../docs/deploy.md).

Vercel hosts `apps/web`. Its only user-managed variables are
`NEXT_PUBLIC_NETWORK=mainnet` and `NEXT_PUBLIC_API_URL=https://api.aggro.pro`.
Canonical storefront origin is versioned in `apps/web/src/lib/site.ts`.
Provider, database/TLS, media-bucket and optional Blockfrost credentials belong
exclusively to GKE. Storefront reads/writes use the generated `@aggro/api` client.

One `backend/Dockerfile` builds separate `public-api`, `cardano-chain-indexer`
and `cardano-market-indexer` images from a shared Go module. The API image also
provides migrations, queue kicks and read-only chain/release checks. API runs in `public`,
indexers in `cardano`, PostgreSQL/pooler/migrations/backups in `postgres`, and the
owner console in `console` after `deploy-console`.
Private GCS media and backups use separate Workload Identities. Media bytes are
served through `/media/{id}` with approved object generations in PostgreSQL.

Use the Makefile interfaces. Buildx supports amd64 and arm64; publishing an
explicit version resolves all three immutable digests into an ignored, secret-free
release record. An optional `admin-console` digest may sit beside those three.
`make release` does not build it. `make deploy-console` rolls that digest alone.
`console.aggro.pro` shares the API Gateway address and stays offline until DNS,
certificates, secrets, and that rollout are explicitly applied. Runbook:
[owner console](../../../docs/console.md). Infrastructure provisioning is separate from application rollout.
Every privileged cluster action verifies the selected GKE context, endpoint and
CA. Parse `deploy/gke/.env.local` literally; never source it or print its values.
Secret updates are namespace/service scoped and roll affected workloads.

Run migrations before workers, complete a backup and isolated restore before
backfill, and retain compatible image rollback without reversing SQL or deleting
collected data. The applied baseline is immutable; use additive migrations.

The browser lazy-loads Evolution's public builder, verifies the approved release
and live context, builds unsigned CBOR, obtains Go intent/body/payout validation,
then requests CIP-30 signing. Go rechecks current inputs, merges key witnesses
only and submits the unchanged body. Provider authentication stays in GKE.

The registry seed is a one-shot contract parameter retained in the immutable
public release manifest, alongside applied script bytes/hashes/addresses.
Normal deployment has no registry-seed env variables. Until an approved release
and authenticated root exist, Aggro trading stays unavailable while external
venue/catalog indexing proceeds. Foreign-venue spending remains disabled.

Complete race/real PostgreSQL tests, browser-to-Go transaction checks, Aiken
regressions, responsive/keyboard/outage QA, image/HTTPS/CORS/secret/restore/rollback
checks and security review before the single storefront launch. Read-only
mainnet checks and unsigned evaluation do not prove ledger settlement. Use the
operator wallet for reviewed lifecycle signatures; never request signing keys.
Remove obsolete linked Vercel variables only after cutover validation.
