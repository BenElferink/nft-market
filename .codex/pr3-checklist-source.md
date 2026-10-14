# PR #3 checklist source

Synced from https://github.com/BenElferink/nft-market/pull/3 after merge to main.
Merge revision: `f8d432a1d965601df6aa3dece0a0bd86c1767dea`. Preserved source; current status is in `pr3-checklist.md`.

Moves server-side catalog, indexing, signed collection writes, media and transaction validation/submission from Node/Next.js to Go on GKE. Next.js retains SSR/SEO, browser transaction construction and CIP-30 signing, using generated REST contracts and exactly two user-managed Vercel application variables:

```dotenv
NEXT_PUBLIC_NETWORK=mainnet
NEXT_PUBLIC_API_URL=https://api.aggro.pro
```

Includes merged [PR #4](https://github.com/BenElferink/nft-market/pull/4): split CI, confirmed audit blockers and live-indexer fixes, and restored browser coverage. **This PR does not establish production trading readiness.** Contract manifests remain unset, seed selection and initialization are deferred, and no mainnet initialization transaction was prepared, signed or submitted. Backend rollout and the final storefront launch remain separate gates.

## Architecture and behavior

- Adds one Go module with REST/OpenAPI-generated TypeScript contracts, catalog and wallet reads, signed collection settings/resync/media, public chain queries, transaction evaluation/validation/submission, and separate chain/market indexers. Removes replaced Node backend code and Next business API handlers.
- Keeps request-time SSR/SEO, versioned canonical storefront origin, fetch deadlines, explicit collection caching and unavailable states. Public feeds coalesce for five seconds with hard expiry; wallet/transaction reads remain live. Builds succeed while the API is unavailable. Stock artwork is static.
- Lazily loads Evolution's public browser builder. Go checks resolved chain inputs, transaction intent, exact payouts and body hash before wallet signing, then rechecks freshness and key witnesses before submitting the unchanged body. Foreign-venue spending remains disabled; additional trading-safety findings below must be resolved before launch.
- Replaces repeated registry-seed environment settings with immutable public contract-release manifests and Aiken release tooling. External-venue/catalog backfill can run before an Aggro release exists; Aggro trading stays unavailable until release installation and verified initialization.
- Separates GKE workloads into `public` (HTTPS API), `cardano` (chain and market indexers), and `postgres` (PostgreSQL 16, internal pooler, migrations and backups). Uses verified database TLS, scoped database roles and Workload Identity, NetworkPolicies, unprivileged containers, private immutable GCS media objects and approved object-generation metadata.
- Builds separate `public-api`, `cardano-chain-indexer` and `cardano-market-indexer` images under `us-central1-docker.pkg.dev/ben-gcloud/nft-market`, for amd64 and arm64. Make targets separate infrastructure from rollout, verify cluster context, parse local secrets as literal data, and deploy immutable digests through secret-free release records.

## Audit remediation and CI included from PR #4

- Authenticates fresh Kupo checkpoints with Ogmios, bounds actual responses, and requires identical slot/hash snapshots before catalog pruning. Rechecks cursor/epoch/window state under lock after provider I/O to reject stale responses.
- Removes global discovery starvation, detaches missing produced-datum repairs while preserving confirmed consumed-output reconciliation, and adds immediate bounded backfill/market continuation. Transport failures cannot trigger recursive live-set fanout or partial pruning.
- Separates market rollups from catalog metadata aggregation, moves maintenance off the claim hot path, caps automatic recovery and parks terminal failures. Adds transactional `002_queue_recovery.sql` and concurrent indexes for sparse activity, open work, retryable failures and limiter expiry. Applied `001_init.sql` is unchanged.
- Adds bounded local read admission and independently reserved write capacity before SQL; writes retain durable cross-replica limits. Fixes thumbnail optimizer width/fallback behavior and restores all 107 fixture browser cases alongside 12 Go/PostgreSQL browser cases.
- Splits CI into backend, contracts, Docker, storefront, integration, deployment-tool and dependency-audit workflows. Fixes clean-runner dependencies, route type generation, database test guards/advisory locking and workflow path coverage. Preserves the warning-theme, wallet-runtime and search styling changes.

Resolved findings: **API-1–3; IDX-1–6, IDX-8, IDX-10–12; WEB-1; PR-4.** PR #4 retains the detailed outcomes and all 44 audit dispositions. Deferred candidates were not all independently reproduced in that remediation pass.

## Verification evidence and its limits

PR #4's final source revision, `33d7bf0bb3103ad1e0454dafb559ae6ddf81276b`, passed all 13 hosted checks, including:

- Go race tests against real PostgreSQL 16.13, migration/concurrency/crash/retry/reconciliation regressions, and provider/decoder/query fixtures.
- Code generation, lint, typechecks and 710 TypeScript tests across 119 files; production build with only the two application variables and an unavailable API.
- 107 fixture-API Chromium cases and 12 real Go API/PostgreSQL browser cases, including 320/768/1440 widths, keyboard interaction and outage states.
- Aiken checks/blueprint drift, applied release parity, and 19 browser/Go/Aiken integration cases; 69 GKE tooling tests; all three image targets for both architectures; production dependency audit and Vercel preview checks.

The merge is now `e2a482d463d262e0aa22604f5af46c87b9cea3c5`; its hosted checks are rerunning. The passing pre-merge evidence above is not a claim that those reruns are complete.

Local `govulncheck` found no reachable or imported-package vulnerabilities. Module-only advisory GO-2026-5932 concerns unused `x/crypto/openpgp`, with no published fix. Independent candidate review found four issues subsequently corrected and tested; no second independent review is implied.

Earlier GKE verification at `v0.1.5` covered mainnet provider identity/protocol checks, HTTPS/CORS, credential rotation, backup restoration and a compatible image rollback with SQL checksums/progress preserved. **PR #4's runtime changes have not been deployed or verified on mainnet.** Historical backfill completion and successful ledger settlement are not established.

The earlier full Codex Security repository snapshot covered 471 paths and produced three findings later remediated. The zero-reportable 40-file follow-up through `a0017ec` was a diff scan, not clearance of the final refactor. A new exact-revision repository audit remains required (PR-2).

## Open backend rollout and operations work

- [x] Obtain green checks on the merged PR #3 revision and finish review before merging to `main`; do not couple merge to an unreviewed production storefront launch.
- [ ] Publish a fresh immutable three-image release from the reviewed source. Run **additive migration 002 and concurrent indexes before rolling out the new images**, then verify deployed health, HTTPS/CORS, fresh authenticated Kupo progress, catalog/history/order/metadata and atomic reconciliation against representative mainnet data.
- [ ] Inspect queue/failure/parked-work metrics and diagnose parked failures before reviewed retry or resync. Verify backfill progress; do not label an incomplete catalog complete.
- [ ] Verify older-image compatibility after additive SQL and record it explicitly before rollback. Preserve immutable release records, applied SQL and indexed data; rollback must not reverse SQL or delete collected data.
- [ ] Complete operational recovery/retention work: unexpected rollback currently fails atomically and stops for operator review; automatic coherent undo across books, sales, activity, tombstones and aggregates remains open (IDX-13). Safe bounded historical job/receipt retention remains open (IDX-11). Never recover by rewinding only a cursor.
- [ ] Revisit discovery tuning without breaking multi-network defaults or CIP-68/burn/remint refresh (IDX-9), and measure remaining per-policy sales-volume aggregation at scale (IDX-8).
- [ ] Recheck backups/restore evidence for the rollout and remove only obsolete recovery-test resources once safe; preserve the primary database and backup retention.

## Open contract and transaction gates — before enabling trading

- [ ] Bind royalty mutation/caps to seller intent (SC-1); enforce collection-bid NFT eligibility and consistent CIP-68 label-444 exclusion (SC-2); address royalty/minimum-UTxO and missing-registry creation fillability (SC-3).
- [ ] Correct non-mainnet release service-address construction (SC-4), rederive every installed non-null manifest from the reviewed blueprint/seed/service parameters (SC-5), and measure ten-item cart execution budgets (SC-6).
- [ ] Address multi-address wallet funding/query budgets (TX-1), authoritative validity intervals (TX-2), collateral selection/return compatibility (TX-3), unnecessary datum preimage resolution (TX-4), and seller NFT-deposit confirmation when accepting offers (TX-5).
- [ ] Complete signed-submit timeout/pending/status recovery (WEB-4), separate offer-creation eligibility from holder-input spending constraints (WEB-6), add shared signed-message vectors (PR-8), and cover required witnesses/bootstrap/set encodings (PR-9).
- [ ] When the operator is ready, prepare a fresh service-wallet UTxO, select and recheck its public outref, freeze a new release, and install/version the same verified manifest in Go and the storefront. **No seed is selected here; wallet signing requires later explicit operator review.**
- [ ] Build and evaluate concrete unsigned initialization/lifecycle transactions, review exact outputs/fees/collateral in the wallet, then explicitly sign agreed mainnet smoke checks. Verify confirmed ledger outputs and indexed reconciliation; evaluation alone does not establish settlement.

## Open storefront cutover and security gates

- [ ] Bound provider quota amplification/fanout and misses (API-4), search scan costs and Unicode truncation (API-5), media streaming/concurrency and private storage access (API-6), batch favorites/cart resolution (API-7), offer-order/index alignment (API-8), and Gateway keep-alive/graceful draining (API-9).
- [ ] Verify `AbortSignal.any` compatibility (WEB-8) and persisted-wallet restoration across full reload (WEB-10); complete sitemap pagination (PR-5), image optimizer/gateway cost controls (WEB-11), and application CSP (WEB-12).
- [ ] Verify actual owner-authorized live settings/resync/media upload and serving, including stale ownership, replay/tampering and storage failures. Earlier effective GCS IAM checks do not establish a successful live owner-authorized upload.
- [ ] Resolve the deferred findings, run a final exact-revision Codex Security repository audit across Go/browser/Aiken/deployment boundaries, and rerun affected verification. Retain the reviewed snapshot, coverage and unresolved findings.
- [ ] After deployed cutover validation, remove obsolete linked Vercel database/TLS, Kupo/Ogmios, Blockfrost, registry-seed, media-origin and quote-override variables. Keep only the two user-managed storefront application variables and release the storefront once after the gates pass.

The database already has `001_init` applied and has begun backfill. All subsequent schema changes must be additive. Operator guidance: [GKE runbook](docs/gke.md), [storefront cutover](docs/deploy.md), [contract release and initialization](packages/contracts/README.md). The detailed imported audit dispositions remain available in [merged PR #4](https://github.com/BenElferink/nft-market/pull/4).
