# Production launch re-audit closure — 13 October 2026

> Historical pre-refactor baseline. This record preserves the audited changes and evidence from the earlier Node implementation. Current Go/GKE configuration, immutable release manifests and launch gates are documented in [deploy.md](deploy.md) and [gke.md](gke.md); references below to seed environment variables, direct Vercel database access or testnet deployment describe the earlier architecture. A new repository audit is required after this refactor.

The 67 open findings in the supplied re-audit are mapped below. Three parallel agents reviewed and implemented the contract, indexer/database and storefront scopes. The primary agent integrated their changes and performed a separate risk, regression and browser QA pass. This is a scoped engineering closure record, not proof that every possible mainnet transaction is correct.

No mainnet transaction was signed or submitted; no production GKE/Vercel/database configuration was applied. The user confirmed the old scripts have never held mainnet value. Ask and registry schemas are incompatible with the previous blueprint and must be released together with their builders, indexer and frozen parameters.

## Launch gates still open

1. Choose and reserve the one-shot registry seed; freeze the blueprint and parameterized Ask/Bid/Registry bytes, hashes and addresses. Set the same seed on the storefront, indexer and operator tooling before initialization.
2. Provision production Postgres, DML role, certificate CA/DNS identity, restricted storefront egress, backup schedule and a successful restore test. Render the published image digest and real network parameters, then run and await the migration Job before workers. Configure the separate media origin and canonical site origin. Follow [GKE](gke.md) and [storefront deployment](deploy.md).
3. Exercise the complete signed release lifecycle on testnet: initialize, sorted/duplicate publish, royalty update, owner transfer/claim, list/update/buy/unlist, asset and collection offer/accept/cancel/reject, bulk fees, retries, provider failures and dust rejection. Local handler and serialized-builder tests do not replace that ledger lifecycle.
4. With the operator reviewing and signing each concrete transaction, run small mainnet lifecycle smoke tests using the frozen release and verify the actual UTxOs, fee tags, royalties, quantities, network fee/collateral and indexed book after confirmation. Rebuild unsigned transactions immediately before review because their TTL expires.
5. Foreign venue spending stays disabled until each supported script hash has a verified mainnet datum, language and redeemer vector. This is the safe mitigation for M19; those integrations are not claimed complete.

## Registry seed and read-only mainnet evidence

A seed is simply one existing unspent output controlled by the service wallet. Initialization consumes it once to make the registry root impossible to initialize a second time. It is not a private key or recovery phrase.

The supplied service address/stake already match the repository constants. A read-only mainnet lookup found this 5 ADA-only candidate:

`4f609f6fef4b1cb570c8e773ccc1a2fbc7a15d2494e5e2e324d08683222e25b2#5`

It is a candidate, not an on-chain reservation; recheck it remains unspent before freezing and initializing. The unsigned initialization built with this candidate evaluated successfully through the mainnet Blockfrost provider after fixing script CBOR serialization. No signatures were attached. Temporary unsigned artifacts have a five-minute validity interval and are not reusable deployment transactions.

Live Ogmios genesis magic and a Kupo chain intersection were verified. This Kupo port omits `/checkpoints`; the bounded exact seed-output proof was used. The configured Kupmios SDK protocol query failed, so the builder selected the healthy matching Blockfrost provider after identity verification. Worker operation still needs its own live end-to-end provider check.

See [contract schemas and unsigned operator workflow](../packages/contracts/README.md). The registry uses a sorted authenticated linked list rather than the draft's ever-growing root history: publication consumes its adjacent predecessor, which provides uniqueness with constant-size datums. Concurrent publication or owner update requires refreshing the spent predecessor and rebuilding.

## Additional findings closed during implementation

- SDK parameter application returned a double CBOR envelope. Passing it directly as ledger script bytes produced wrong hashes/witnesses and failed live evaluation. The builder now uses the inner serialized script; CI independently applies the same parameters with Aiken and compares both bytes and hashes.
- Queued legacy Kupo match records lost address, value and spend metadata. Queue serialization preserves them; legacy rows hydrate only the exact `outputIndex@transactionHash` match before decoding.
- Blocking migration-lock waiters could deadlock concurrent index creation. Dedicated session locks now use nonblocking acquisition outside SQL transactions, and two real concurrent migration runners were checked.
- The confirmation omitted the ADA carried with the delivered NFT. It now includes 2 ADA per NFT and checks the final tagged outputs. An 88 ADA ask with 500 bps royalty shows seller 83.6, royalty 4.4, service 2 and NFT ADA 2: total 92 ADA plus the wallet's network fee. The seller's existing Ask deposit is returned separately.
- Dependency scanning found production advisories. Next, Sharp, source-map-js and the affected Jayson dependency chain were updated; the final production audit is recorded below.
- URL TLS parameters could override node-postgres's explicit CA/hostname checks. Such overrides are refused before a pool is constructed. Release rendering rejects malformed/public CIDRs, mutable image tags and source-directory overwrites.
- Burned Ask cancellation returns its actual complete locked value; it does not fabricate a zero-quantity NFT output. Top-sold rows now pass the actual asset supply to availability badges.
- Local browser tests now wait for hydration readiness before clicking controls; external gallery loads do not define application readiness.

## Verification

Checks ran on Node 22.17.0. The database checks use an isolated loopback PostgreSQL 16 `aggro_ci` database, never a production database. Browser checks use offline preview fixtures, never wallet funds. Hosted CI and production infrastructure remain separate deployment gates.

| Check | Observed result |
| --- | --- |
| Full Vitest run with two workers | 152 files, 863 tests passed |
| Additional confirmation/cart regressions | 18 focused tests passed, including 3 new tests for reentrant signing and live-price errors; 866 distinct tests are now covered |
| Aiken VM checks | 76 passed, including 50 crafted handler contexts |
| Blueprint reproduction | Fresh `aiken build` matched the saved final `plutus.json` |
| Independent parameter application | Ask/Bid/Registry serialized bytes and hashes matched Aiken CLI |
| Browser regression | 92 of 95 passed in the final full run; the 3 outdated cases were corrected and all 3 passed on focused rerun |
| Manual browser QA | 320px buy drawer showed 92 ADA total with no horizontal overflow; asset flow also checked at 768px/1440px; no captured console errors |
| Production build | Next 16.3.8 compiled, typechecked and generated all 18 static pages with explicit network, seed and canonical origin; no migration tracing warning |
| Local PostgreSQL smoke | Concurrent migrations, 18 worker tables, role timeout, exact numeric floor, atomic settlement/retry/rollback, scoped writes, NFT pages/counts, shared limits and resync idempotency passed |
| Production dependency audit | Zero reported vulnerabilities across all severities |
| Lint and TypeScript | Web ESLint with zero warnings, all affected workspace packages and web TypeScript passed |
| Release render and dependency guards | 2 Node release-render tests passed; no Mesh packages in the lockfile |
| Diff review | No whitespace errors; in-scope trust boundaries and callers manually reviewed |

The first production build correctly refused an unset canonical site origin. CI now supplies an explicit preview origin for its build. Earlier test runs exposed hydration timing and stale test assumptions about default offer amounts, enabled foreign purchases and canonical wallet URLs; those cases were corrected rather than ignored. Resource-heavy compiler work is bounded to two test workers to keep the checks reproducible.

## Finding coverage

“Fixed” describes implementation plus local evidence. A deployment gate means the manifest/runbook is fixed but real infrastructure has not been configured or verified. “Mitigated” means the risky action is disabled while an integration requirement remains open.

| ID | Status | Resolution | Evidence |
| --- | --- | --- | --- |
| R1 | Fixed | Exact settled outputs are decoded and checked after balancing; undersized royalty or bid fails before signing. | `build-tx.test.ts`, `validator_context.test.ak` |
| R2 | Fixed | Ask continuation names its own spent outref and preserves full address/value; listed units cannot be minted or duplicated across inputs. | Ask/Bid handler contexts |
| R3 | Fixed; initialize before use | One-shot seed authenticates a unique root. Strictly sorted linked insertion prevents duplicate collection publication without a growing history datum. | Registry handler contexts, `registry-build.test.ts` |
| R4 | Fixed | Exact settled outputs are decoded and checked after balancing; undersized royalty or bid fails before signing. | `build-tx.test.ts`, `validator_context.test.ak` |
| R5 | Fixed | Explicit accept unit; sole quantity-1 same-policy asset authorizes settlement. Coin selection excludes sibling assets under that policy. | `build-tx.test.ts`, `collection-desk.test.tsx` |
| C5 | Fixed | Explicit accept unit; sole quantity-1 same-policy asset authorizes settlement. Coin selection excludes sibling assets under that policy. | `build-tx.test.ts`, `collection-desk.test.tsx` |
| C6 | Fixed / capability disabled | Strict pinned datum parsing refuses empty asset names and ambiguous or undersized payment legs. Foreign spending is disabled. | Adapter, market-datum and venue capability tests |
| H7 | Fixed | Sale upsert, retry-safe volume reconciliation and book removal share one transaction. Failed deletes roll everything back. | Real PostgreSQL smoke and launch regression tests |
| H8 | Fixed | Sale upsert, retry-safe volume reconciliation and book removal share one transaction. Failed deletes roll everything back. | Real PostgreSQL smoke and launch regression tests |
| H9 | Fixed | Best bid uses the complete ordered book; recent sales/listings/offers are ordered before SQL limits. | Database regression tests |
| H10 | Fixed | Missing spend slots and failed probes remain retryable; no fabricated sale time or caught-up cursor. | Activity, Kupo and market job tests |
| H11 | Fixed | Missing/zero supply is unavailable. Resync prunes absent assets before completeness; counts are SQL aggregates. | Asset/type tests and real PostgreSQL smoke |
| H12 | Fixed / foreign migration disabled | Registry stores royalty owner stake; Ask/Bid payouts preserve it. Enterprise receipts are found through wallet payment keys. Foreign migration awaits verified vectors. | Registry/buy decode and wallet holdings tests |
| R8 | Fixed | Uninitialized cursors start at slot 1; policy resync windows are separate from cron progress and respect stability bounds. | Schedule and launch-window tests |
| R9 | Fixed | Uninitialized cursors start at slot 1; policy resync windows are separate from cron progress and respect stability bounds. | Schedule and launch-window tests |
| H15 | Fixed | Locked writes update only owned columns; CMS cannot overwrite stale floor, volume, royalty or owner values. | Real PostgreSQL smoke and scoped-write tests |
| R10 | Fixed | Collection lists, sitemap and home rollups use projected keyset pages instead of full collection bodies. | Database projection/page regression tests |
| H17 | Code/config fixed; deployment gate | Restricted pooler source ranges, DML storefront role, required CA/server identity and URL TLS-override rejection. | Pool TLS tests, release-render guards; live TLS/role checks remain |
| H18 | Code/runbook fixed; deployment gate | Published image digest is rendered into release manifests; actual Cloud Build account is resolved; migration Job is awaited before workers. | Release-render guards and runbook review |
| H19 | Fixed; production config gate | Explicit network selection and live Ogmios magic plus Kupo intersection proof; action network gates distinguish mainnet from testnet. | Network/provider tests; read-only live mainnet proof |
| H23 | Fixed | Exact settled outputs are decoded and checked after balancing; undersized royalty or bid fails before signing. | `build-tx.test.ts`, `validator_context.test.ak` |
| C2 | Fixed | Each spent Aggro script requires its own outref-tagged 2 ADA service output; bulk fees cannot reuse one tag. | Fee-reuse handler contexts and builder settlement tests |
| H6 | Fixed / capability disabled | Strict pinned datum parsing refuses empty asset names and ambiguous or undersized payment legs. Foreign spending is disabled. | Adapter, market-datum and venue capability tests |
| H16 | Fixed | Collection lists, sitemap and home rollups use projected keyset pages instead of full collection bodies. | Database projection/page regression tests |
| H20 | Fixed | Cart requires every collection royalty response before signing; lookup failures display an error. | Cart regression and browser checks |
| M3 | Fixed | Every known wallet address must be scanned successfully; used-address failure cannot silently shrink the wallet. | Builder and wallet session tests |
| M5 | Fixed; production config gate | Explicit network selection and live Ogmios magic plus Kupo intersection proof; action network gates distinguish mainnet from testnet. | Network/provider tests; read-only live mainnet proof |
| M6 | Fixed; media origin deployment gate | Fresh owner signatures bind content hash/policy/kind. Stream bounds and magic checks precede durable storage; separate HTTPS origin and short cache; no process-wide byte cache. | Upload/body/signature tests |
| M7 | Fixed | Unsigned transactions have finite TTL; every wallet witness signs the unchanged body, required signers are present, and scripts/redeemers cannot be appended. | Witness and decoded transaction tests |
| M8 | Fixed | Address/proxy queries are capped; production uses shared atomic PostgreSQL limits and fails closed without storage. Offline preview has a bounded development-only limiter. | Route, holdings and rate-limit tests; PostgreSQL smoke |
| M9 | Fixed; production role check gate | Migration sets a storefront role timeout. Vercel requires a timeout; each transaction applies it. Worker statements retain their separate policy. | Real PostgreSQL role/default smoke |
| M11 | Fixed | Cached shared collection loader with pages; grid/activity thumbnails use Next image sizes; Weld loads on wallet demand; precise ADA quotes wrap. | Loader/component tests and responsive browser checks |
| M12 | Fixed | Cached shared collection loader with pages; grid/activity thumbnails use Next image sizes; Weld loads on wallet demand; precise ADA quotes wrap. | Loader/component tests and responsive browser checks |
| M13 | Fixed | Missing/zero supply is unavailable. Resync prunes absent assets before completeness; counts are SQL aggregates. | Asset/type tests and real PostgreSQL smoke |
| M15 | Fixed | Missing spend slots and failed probes remain retryable; no fabricated sale time or caught-up cursor. | Activity, Kupo and market job tests |
| M19 | Mitigated; integration remains gated | Flipr/CNFT and all other foreign buy/unlist/migrate actions are disabled until a real mainnet script-hash datum/redeemer vector is verified. Script language/hash come from provider metadata. | Venue capability and adapter tests; verified foreign vectors still required |
| M21 | Fixed | Pending search, failed search/home and unresolved favorites have distinct states; failures cannot masquerade as empty results. | Search/home/favorites component tests |
| M22 | Fixed | Submitted asks are hidden locally; builders re-read the live datum; signing attempts latch before wallet awaits. | Spent-listing/cart/confirm tests |
| M23 | Code/runbook fixed; backup deployment gate | SQL readiness check and backup-before-writes sequencing. Fallback initializes the DML role but remains gated on automated backup/restore evidence. | Worker/runbook review; production restore remains unverified |
| M24 | Fixed; CI execution gate | CI applies SQL to PostgreSQL, exercises transaction rollback/retry, rebuilds and diffs the blueprint, and independently compares Aiken/SDK script bytes and hashes. | Local equivalents passed; hosted CI not run in this task |
| R11 | Fixed / capability disabled | Strict pinned datum parsing refuses empty asset names and ambiguous or undersized payment legs. Foreign spending is disabled. | Adapter, market-datum and venue capability tests |
| R12 | Fixed | Build API rechecks NFT/available offer gates and positive quantities; unlist returns actual full on-chain value, including a burned Ask deposit. | API and builder regression tests |
| R13 | Fixed | Pending search, failed search/home and unresolved favorites have distinct states; failures cannot masquerade as empty results. | Search/home/favorites component tests |
| R14 | Fixed | Pending search, failed search/home and unresolved favorites have distinct states; failures cannot masquerade as empty results. | Search/home/favorites component tests |
| R15 | Fixed | Pending search, failed search/home and unresolved favorites have distinct states; failures cannot masquerade as empty results. | Search/home/favorites component tests |
| R17 | Fixed | Best bid uses the complete ordered book; recent sales/listings/offers are ordered before SQL limits. | Database regression tests |
| R18 | Fixed | Missing/zero supply is unavailable. Resync prunes absent assets before completeness; counts are SQL aggregates. | Asset/type tests and real PostgreSQL smoke |
| R19 | Code/runbook fixed; deployment gate | Published image digest is rendered into release manifests; actual Cloud Build account is resolved; migration Job is awaited before workers. | Release-render guards and runbook review |
| R20 | Fixed | Uninitialized cursors start at slot 1; policy resync windows are separate from cron progress and respect stability bounds. | Schedule and launch-window tests |
| L1 | Fixed | New listings pay an explicit service output and the finished transaction must contain it. | Decoded list builder test |
| L3 | Fixed; canonical origin deployment gate | Production requires canonical site origin; forwarded protocol/host is bounded instead of trusted blindly. | Site and route tests |
| L6 | Fixed | Destructive reset removed from public barrel and guarded by exact loopback development database name. | Reset guard tests |
| L7 | Fixed | Concurrent indexes run after schema commits under one dedicated release lock. Nonblocking advisory acquisition avoids concurrent-migration snapshot deadlock. | Two simultaneous real PostgreSQL migrations and smoke |
| L9 | Fixed | Cached shared collection loader with pages; grid/activity thumbnails use Next image sizes; Weld loads on wallet demand; precise ADA quotes wrap. | Loader/component tests and responsive browser checks |
| L10 | Fixed | Home refresh fingerprint includes changed prices instead of only counts/max timestamps. | Home refresh/store tests |
| R21 | Fixed | Ask continuation names its own spent outref and preserves full address/value; listed units cannot be minted or duplicated across inputs. | Ask/Bid handler contexts |
| R22 | Fixed | Ask continuation names its own spent outref and preserves full address/value; listed units cannot be minted or duplicated across inputs. | Ask/Bid handler contexts |
| R23 | Fixed | Undecoded jpg.store v2/Jamon Bread bid capability is false. | Venue capability tests |
| R24 | Fixed | Offer intent rejects shared stake and same payment key when an address lacks stake. | Settlement/self-offer tests |
| R25 | Fixed | Submitted asks are hidden locally; builders re-read the live datum; signing attempts latch before wallet awaits. | Spent-listing/cart/confirm tests |
| R26 | Fixed; media origin deployment gate | Fresh owner signatures bind content hash/policy/kind. Stream bounds and magic checks precede durable storage; separate HTTPS origin and short cache; no process-wide byte cache. | Upload/body/signature tests |
| R27 | Code/runbook fixed; deployment gate | Published image digest is rendered into release manifests; actual Cloud Build account is resolved; migration Job is awaited before workers. | Release-render guards and runbook review |
| R28 | Fixed | Best bid uses the complete ordered book; recent sales/listings/offers are ordered before SQL limits. | Database regression tests |
| R29 | Fixed | Fresh signed resync messages expire; cursor rewind occurs only when durable enqueue creates a new job. | Resync route and real PostgreSQL idempotency smoke |
| R30 | Fixed | A stale ask fails before wallet signing and its exact current price is shown in the drawer error. Refresh/review is required; prices never silently change after confirmation. | Builder/API changed-price regression |
| N1 | Fixed; release freeze gate | Re-audit closure is recorded here; reproducible blueprint contains only Ask/Bid/Registry. CIP-68 validator is archived outside the compiler tree. | Aiken rebuild/diff and independent script parity |
| N2 | Fixed; release freeze gate | Re-audit closure is recorded here; reproducible blueprint contains only Ask/Bid/Registry. CIP-68 validator is archived outside the compiler tree. | Aiken rebuild/diff and independent script parity |
