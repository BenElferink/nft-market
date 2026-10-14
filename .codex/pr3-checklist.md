# PR #3 follow-through

Source: [merged PR #3](https://github.com/BenElferink/nft-market/pull/3), main `f8d432a` (2026-10-14). The exact imported description is in `pr3-checklist-source.md`.

## Operating boundary

Keep `MARKET_IS_LIVE = false`. Keep mainnet contract manifests null. Do not choose/fund/freeze a seed, initialize contracts, sign or submit wallet transactions. Local synthetic release fixtures and unsigned evaluation are allowed. Preserve the applied 001 baseline and indexed data; only additive SQL.

## Evidence and tracking rules

Check an item only after implementation and its relevant verification pass. Record commit/commands/live evidence here. Imported audit candidates require confirmation; a corrected claim is not automatically a fixed defect. Mainnet settlement and owner-authorized writes stay operator-deferred.

## Coverage map / implementation work

Checked implementation groups below mean the scoped code and local checks
passed. Final repository audit and deployed proof remain separate open gates.

- [x] Sync main and preserve PR source. Main is `f8d432a`; clean starting tree. User confirms merged CI green and two Vercel app variables configured.
- [x] Backend API/provider/media hardening: API-4 provider weighted miss/fanout quotas and batching; API-5 Unicode/search bounds and indexed query; API-6 bounded media delivery/private storage; API-7 set-based batch resolution; API-8 offer-order index; API-9 HTTP drain. API/store/provider/media race+real PostgreSQL tests and provider-failure/budget controls passed; deployed proof remains below.
- [x] Contracts/release: SC-1 seller royalty bound/on-chain cap; SC-2 CIP68 collection-bid eligibility including444; SC-3 creation fillability; SC-4 non-mainnet service address; SC-5 installed release rederivation; SC-6 measured cart execution. Aiken/TS/Go datum and blueprint parity, browser-Go integrations passed. Mainnet seed excluded.
- [x] Browser transactions: TX-1 multi-address funding budgets; TX-2 authoritative validity; TX-3 collateral; TX-4 datum resolution; TX-5 NFT deposit disclosure; WEB-4 pending submit recovery; WEB-6 offer eligibility; PR-8 signed-message vectors; PR-9 witness encodings. Mock-wallet build→Go validation→sign→submit and rejection paths passed; no ledger settlement claimed.
- [x] Storefront: WEB-8 signal compatibility; WEB-10 persisted wallet restoration (without bypassing market latch); PR-5 sitemap pagination; WEB-11 image cost controls; WEB-12 CSP. Sibling surfaces, keyboard, 320/768/1440, outage states, lint/types/build with two variables verified locally.
- [ ] Indexer operations: IDX-13 coherent deep-reorg recovery; IDX-11 bounded historical receipts retention; IDX-9 safe discovery tuning; IDX-8 per-policy volume scaling. Verify crash/retry/concurrency and no cursor-only recovery.
- [x] Run focused/regression suites, deliberate bug hunt and independent security candidate review; correct confirmed issues and rerun affected verification. Checkpoints two through eight record the actual evidence; live operations remain separate.
- [x] Final exact-revision Codex Security repository audit (PR-2): full scan at e762c49, one medium conditional finding remediated in d3cbfb0. Later tooling/UI changes have focused regression and manual security review; the sealed scan does not claim to cover later commits.

## Backend rollout (no contract seed)

- [x] Publish fresh immutable three-image dual-architecture release v0.1.6 from d3cbfb0 backend sources. Each published digest independently contains amd64 and arm64; secret-free record includes SQL001–004 checksums. Rollout verification remains below.
- [ ] Backup/isolated restore proof; run additive002–004+concurrent indexes before rolling new images; never edit001. Verify identity, Gateway/HTTPS/CORS, schema, freshness and reconciliation.
- [ ] Verify queue/parked failure metrics, representative mainnet catalog/history/count/order/metadata and continuing backfill. Backfill completion is not assumed.
- [ ] Verify schema-compatible rollback using explicit new compatibility evidence; no SQL reversal/data deletion.
- [ ] Review obsolete restore-test resources and remove only named recovery-test resources after replacement evidence; retain primary/backups.
- [ ] Recheck effective private GCS permissions; bounded synthetic media tests. Actual owner-authorized live upload/settings/resync remains deferred until contract release/ownership exists.
- [ ] Verify deployed Vercel configuration/read-only storefront; retain market lock. Remove obsolete user-managed envs after validation, retaining only two app variables.

## Explicit operator-deferred gates (excluded from this run)

- [ ] Choose/fund a fresh mainnet seed outref, freeze/rederive/install identical Go/browser manifest.
- [ ] Review and sign initialization/lifecycle wallet transactions; confirm actual ledger outputs and indexed reconciliation. Evaluation alone is not settlement.
- [ ] Live owner-authorized settings/resync/upload and tamper/stale-ownership checks.
- [ ] Enable market/wallet connection and final trading storefront launch only after the above gates and audit pass.

## Execution log

- Initial remote sync: PR3 merged to main; current-context `gke_ben-gcloud_us-central1_aggro`. Existing Go and auth plugin were outside PATH; located under `/private/tmp/nft-market-go-toolchain/go/bin` and `/opt/homebrew/share/google-cloud-sdk/bin`. No secrets printed. No workloads changed yet.

- Progress PR: [draft #5](https://github.com/BenElferink/nft-market/pull/5), branch `codex/pr3-followthrough`. First pushed checkpoint `5c99115`: API transport cancellation compatibility; 18 focused tests and API type check passed. Pre-push lint and production build also passed against the current working tree (Node 26 was inadvertently used by that hook; final verification must use pinned Node 22).
- In-progress changes beyond that commit are not yet a verified release. Backend/provider/media hardening, contract royalty/eligibility/fillability/release checks, transaction recovery and bounded queue retention are under implementation. Required integration/regression checks and independent review remain open.
- Cart target stays ten. A typed Aiken context test includes fixture construction and does not prove ledger limits; removed the proposed three-item cap/check. Current work adds actual browser CBOR evaluation against applied validators and a captured mainnet cost-model snapshot. No live initialization, wallet signing or submission performed.

### Second checkpoint verification (2026-10-14)

Implemented candidate: API/provider weighted quotas, coalesced bounded lookups and address batching; indexed bounded Unicode search; set-based asset resolution and offer order; media delivery admission/deadlines; Gateway drain intervals; royalty ceilings/cap, NFT labels, creation and price-update fillability, release derivation/pinning; authoritative transaction time, token collateral, funding datums and deposit disclosure; signed pending recovery/retry; nonce CSP and direct catalog media; bounded queue history retention. These are checkpoint changes, not a completed launch checklist.

- Go full race suite passed with isolated PostgreSQL (`nft-market-followthrough-go7.log`), including transactional/concurrent migrations, all indexers, provider snapshot recovery, queues and media. Queue retention tests specifically protect active/parked work and tombstones and verify 500-record passes.
- Node 22: 742 unit tests passed; all 21 cross-language integration cases passed. Type checks and zero-warning ESLint passed. Aiken: 85 checks passed; fresh blueprint and all private/non-null installed release parity passed.
- Production build passed with dotenv files temporarily preserved/restored and only the two app variables; API deliberately unavailable at 127.0.0.1:9.
- Actual compiled ten-item unsigned carts: same-policy 12,798,310 memory; ten-policy 14,988,100 memory against captured mainnet 16,500,000; CPU under 5.4B/10B; largest body 11,508/16,384 bytes. 32-byte names, ten sellers, royalties, collateral, final-body reevaluation and independent Go validation/test-only witnesses covered. Five-percent fixture memory reserve; live parameters/evaluation remain mandatory. No mainnet signing/submission.
- Independent read-only candidate review completed. Confirmed three issues and corrected them: nested PayTag size (added shared actual SDK serialization vectors and exact boundary checks); price-update fillability (browser+Go regressions); undelivered signed submission recovery (single acquired ledger snapshot after TTL with all spending inputs unspent, plus exact-body retry). Focused review-fix checks passed; no second review cycle claimed.
- Chromium responsive/full-flow fixture suite passed all 107 cases. Final exact-revision repository security audit, remaining indexer scaling/reorg work, sitemap pagination, shared signed-message/witness coverage and live rollout/restore/rollback verification remain open. No GKE workloads, secrets or installed manifests changed in this run.

### Third checkpoint verification (2026-10-14)

- Persisted wallet cookies now hint lazy runtime restoration during SSR without opening the connect drawer; the disabled-market latch prevents restoration. Focused restoration/runtime regressions: six passed. Node 22 type checks and targeted zero-warning lint passed.
- Passed the request nonce into next-themes. Production Chromium checks passed hydration, theme persistence, client navigation during an API outage, blocked parser-inserted untrusted script, fresh per-request nonce and disabled arbitrary remote image optimization. Checked overflow at 320/768/1440 and visually inspected narrow/wide captures.
- CI for checkpoint `8f8c3e3` passed Go race/PostgreSQL, browser-Go/Aiken integration, 742 unit tests, 107 fixture browser checks, both image architectures, operations, contract parity and offline production build. The Go-backed browser job exposed an outdated private provider fixture: the new batched holdings query needs an Ogmios array response. Updated that fixture to model empty enterprise holdings and reject unsupported methods; production behavior is unchanged. All 12 Go-backed browser cases then passed locally with real isolated PostgreSQL, including wallet unlisted holdings at all three widths (`nft-market-go-browser-followup.log`).

### Fourth checkpoint verification (2026-10-14)

- PR-5: replaced the capped recent-feed sitemap with a request-time index and bounded Go/OpenAPI key-range pages over eligible catalog NFTs, uncataloged active NFT listings and nonempty collections. Four-second SQL deadlines, one concurrent index generation, API rate limits, 5,000-entry initial ranges, 50,000-entry page ceiling and explicit retryable errors. Canonical-origin XML escaping and static URLs remain available without the API; no build-time discovery. Removed obsolete sitemap cap helpers; updated deployment guide.
- Real PostgreSQL race regressions passed for 10,001 assets/501 collections, page-boundary deletion, NFT exclusions, burns, uncataloged listings, authoritative supply and explicit page overflow. Four web unit cases passed; all 13 Go-backed and all 108 fixture-backed Chromium cases passed. Production build plus both production browser cases passed with unavailable API, including retryable sitemap failure. Node 22 type checks and lint passed before the last test-only additions; hook checks and final targeted checks cover those additions.
- PR-8: seven shared settings/resync/upload payload vectors cover empty fields, maximum safe revision, Unicode, combining characters, multiline delimiter-like content and exact UTF-8 wallet payload hex. Browser assertions passed; Go payload parity and actual synthetic enterprise/reward-owner COSE signature verification/tamper rejection passed.
- PR-9: bare and tag-258 wallet witness sets preserve exact body bytes; unsupported tags and wallet/original bootstrap witnesses fail. A distinct collateral owner absent from body required_signers is still required by resolved inputs: omission rejects before provider submission, both signatures submit the unchanged body through the private test provider. Focused Go race cases passed. No real wallet signing/submission or installed release change.

### Fifth checkpoint verification (2026-10-14)

- IDX-8: additive migration 004 seeds and transactionally maintains exact per-policy volume totals for all sales writers, including old images. Catalog/book refreshes use one indexed lookup instead of summing historical sales per item. PostgreSQL tests passed existing-data backfill, idempotent/concurrent migration, duplicate deliveries, price/policy corrections, concurrent writes, rollback and connection death; a 20,000-sale/2,000-policy fixture verifies indexed lookup and exact public total. The full Go race suite passed (`nft-market-checkpoint5-go.log`). The migration has not run on GKE.
- API-6 verification: focused real-PostgreSQL media race tests passed late-truncation transfer abort, storage deadlines/cancellation/closure, and sixteen concurrent slow deliveries rejecting the seventeenth before storage, then releasing every slot (`nft-market-media-stream-qa2.log`). Existing upload/GCS-error/DB-cleanup and immutable-generation cases remain passing in the full suite.
- `make doctor` passed with all tooling found. Read-only verified-cluster status: API2/2, both indexers1/1, primary and isolated old restore healthy, Gateway programmed. Latest daily backup completed; an older failed daily attempt remains in history.
- Live read-only metrics (before any new rollout): only 001 applied; chain height157131/slot157162 is still in the pre-native-token era; catalog count0. Chain discover2 unfinished/1 active, market21 unfinished/2 active/1 final-attempt job. No unresolved index_sync_failures returned. This is not a complete catalog or evidence of the new fixes running. Diagnose the final-attempt market job and optimize safe empty-era discovery before retry/rollout; never rewind a cursor as recovery.
- Progress PR checkpoints now pushed through `9e65131`; CI on preceding `fe9ea7c` passed every check, including both browser jobs and both image architectures.

### Sixth checkpoint verification (2026-10-14)

- IDX-9: authenticated mainnet last-Allegra bootstrap skips only the pre-native-token eras. Later saved points and testnet origin starts are unchanged. Worker counts, stability and mint-refresh limits are unchanged. PostgreSQL race regressions passed correct/wrong intersections, post-Mary resume, mint/burn/remint/all CIP-68 label refreshes and atomic rollback rejection. Full Go race suite passed (`nft-market-checkpoint6-go.log`).
- Read-only mainnet Ogmios proof passed genesis magic, historical intersection and first Mary successor: height5406747 / slot23068800 / hash `a650a3f398ba4a9427ec8c293e9f7156d81fd2f7ca849014d8d2c1156c359b3a` (`nft-market-mainnet-mint-start-proof.log`). This is unrelated to contract seeding; no release, database or wallet transaction changed.
- The earlier final-attempt market job no longer appeared in the subsequent read-only exhausted-job query. No manual retry was issued. Production remains at the old image/baseline pending audited rollout.

### Seventh checkpoint verification (2026-10-14)

- Completed Codex Security repository scan `85c8defa-e4a4-41bd-9469-ee17fd9d2594` at exact revision `e762c49adbb138f4925697b204df66974def7fd1`: all 568 tracked files reconciled, one medium conditional finding. Aggro bid datums could advertise unsupported/unfunded escrow after legitimate release activation. Current null releases prevent exposure. Source-backed review rejected the proposed tombstone concurrency vulnerability: live-snapshot timing and the 2160-slot delay leave no demonstrated attacker schedule. Development-only tar metadata was retained as an advisory follow-up, not a source-proven runtime finding.
- Remediation passes trusted release context through every market decoder caller, enforces Ask/Bid roles and exact inline ADA-only bids, rejects permanently invalid Bid hash forms before hydration, removes formerly admitted invalid book rows and repairs quotes. Cancellation/refund datum parsing remains separate. One fresh boundary investigation and one independent candidate-review cycle ran; the review found cross-venue rejection attribution and ADA-only policy-resync gaps, both corrected with actual ingestion/scheduled-resync PostgreSQL regressions.
- Focused decoder and race/PostgreSQL ingestion checks passed, including valid asset/collection bids, enterprise/base owners, under/overfunding, stray assets, wrong scripts/network/missing release, malformed amounts, old-row cleanup, cross-venue produced outputs and policy-target isolation. The final full Go race suite passed with real isolated PostgreSQL (`nft-market-checkpoint7-final-go.log`), including all existing transaction/refund and provider/queue regressions. No installed release, mainnet signing or GKE workload changed.
- Latest hosted checkpoint exposed a formatting-only failure in `internal/store/volume_test.go`; corrected with pinned gofmt. All other hosted checks passed at `e762c49`. A fresh full dependency audit includes development tooling and returned advisories; these are being addressed in a separate checkpoint, without claiming the production-only audit covered development dependencies.

### Eighth checkpoint verification (2026-10-14)

- Hosted CI is entirely green at d3cbfb0, including Go race/real PostgreSQL, both image architectures, both browser integrations, contracts and offline build.
- Updated Vitest to4.1.11 and lint-staged to17.6.0, requiring Node22.22.1+. Removed the unused workspace Vercel CLI and its vulnerable dependency tree; added explicit Node types and DOM iterable contracts. Production audit has no exceptions. The full tooling audit has one explicit CI-only exclusion for the unfixed, lint-only CVE-2026-93687; trust-path evidence and removal criteria are in docs/dependency-advisories.md. No global audit exclusion remains.
- Corrected metadata trait filters named __proto__, constructor or toString. Real browser keyboard QA exposed a shared portalled-menu focus conflict with the filter drawer; nested Radix FocusScope now preserves menu focus and restores the parent scope. Reviewed all shared callers/listener cleanup and visually inspected settled320/1440 screenshots. Keyboard filter/clear and no-overflow checks passed at320/768/1440.
- Node22.23.3:756 unit tests,21 cross-language integration tests, workspace type checks and zero-warning lint passed. Full fixture browser suite111 passed. Two-variable production build succeeded with API unavailable; both production CSP/hydration/navigation/image/sitemap checks passed after narrowing the test-only HTML interceptor and waiting for its completion. The focused three-width menu run also passed.
- Vercel connector returned403; existing CLI credentials successfully confirmed exactly NEXT_PUBLIC_NETWORK and NEXT_PUBLIC_API_URL for Preview/Production. No environment mutation or storefront promotion performed.
- SSD quota is now1000GB. Fresh backup operator-backup-1791994006 restored into isolated100Gi aggro-restore-1791994054; PostgreSQL16/schema/count verification passed. Primary data size37MB before rollout. Old recovery clone is retained until explicit replacement review. v0.1.6 rollout with additive migrations has started; do not infer rollout success from this entry. Installed contract release remains absent.
