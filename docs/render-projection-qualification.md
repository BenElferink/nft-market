# Render projection qualification contract

This specification turns the [market contract](market-projection-contract.md)
and [Blink/Maestro design](indexer-architecture.md) into experiments consumed by
combined Render acceptance. It specifies evidence, not completed experiments or
permission to run them. Record admission, results, failures and decisions in
GitHub Issues; retain private immutable receipts and hashes. Operational progress logs,
credentials and raw provider failures do not belong in Git.

Blink Adder, gOuroboros and Plutigo implement ingestion and codec boundaries;
Aggro owns decoding, resolution, reduction and atomic publication. Maestro is a
design reference only, with pinned LICENSE/NOTICE provenance in the architecture
document. Dingo stays local/deferred. Bitcoin/Dogecoin remain future interfaces.

## Admission and evidence identity

An experiment is inadmissible until its record binds every applicable dimension
below. Explicit `not-applicable` requires a reason; missing values establish
neither identity, bounds nor successful checks.

| Dimension | Required binding |
| --- | --- |
| Source/runtime | Git revision and modified state; backend and separate Adder module/runtime versions; private Docker Hub immutable image index, platform digest and helper/binary hashes. Read each role's actual deployed digest independently. |
| Target/hardware | Exact Render workspace/environment/service/deployment and PostgreSQL IDs, Ohio/PG18, baseline/schema/grants, CPU/RAM/storage, replicas/pools, private SQL TLS and exact mTLS roles. Local evidence names its host/container limits and disposable DB instead of claiming Render hardware. |
| Dataset/watch | Network magic, genesis/era contract, required history start, authenticated end slot/hash, every profile/alias/script identity, watch fingerprint, registry/composition/release hashes, dataset manifest and independently derived oracle version. External-venue discovery needs no installed Aggro release; synthetic releases are never real release evidence. |
| Provider | Exact authorized endpoint and credential reference in private admission, plan/rights/protocol, original-byte support, independent checkpoint source, physical-session limits and metering units. Public receipts contain safe target references, never credentials/credential-bearing URLs. Ogmios access does not prove UTxO RPC entitlement. |
| Finite limits | UTC deadline, per-phase duration and total wall clock including setup/cleanup; maximum requests/events/bytes, stream openings, physical sessions, retries/deferrals, SQL connections and storage stop threshold. Name the operator responsible for cancellation and reconciliation. No unlimited replay or automatic repeated experiment. |
| Spend | Fresh rate/spend evidence, standing-resource forecast, finite incremental reservation including failures/cleanup, billing-lag allowance, cumulative qualification ledger and exact cleanup ownership. Reservations are planning bounds, not invoices or measured savings. |
| Safety/recovery | `MARKET_IS_LIVE=false` everywhere, archive eviction off, exact admitted identities/operations, protected production resources, exclusive intent journals, terminal/lost-response reconciliation and cleanup/rollback. Never replay an uncertain mutation blindly. |

Use the $150/month target, $250/month ceiling and separate $50 cumulative
qualification allowance. Include approximately $30/month metered reserve in the
forecast. Initial 20 GB and explicit growth up to 100 GB need measured fit and a
forecast inside the ceiling; automatic disk growth stays disabled. Set the
storage stop threshold to leave room for the admitted batch, indexes, WAL and
recovery. Stop before exhaustion without discarding required history. A configured
provider quota is not an invoice hard cap.

Local smoke bounds are executable in
[`loadqualification.HardLimits`](../backend/internal/loadqualification/contract.go);
volume/skew/mixed fixtures have separate bounds. None authorizes the future
traffic profiles declared by `Planned()` or supplies a native replay budget.
Native admission must fill its own finite limits from the dataset and provider
allowance. Unknown metering, historical coverage or physical-session retirement
blocks dependent native experiments, while independent offline cases can continue.
No support outreach is part of qualification.

Each case records `pass`, `fail`, `blocked`, `not-run`, or
`unsupported-by-contract`, and scope `local-fixture` or `native-target`.
Unsupported requires the pinned contract rule; missing samples are gaps, not
unsupported features or passes. Record observation times, admitted identities,
attempted/completed work, exclusions and cleanup. Keep separate flags for SQL
restore, source-object coverage, provider qualification, full-data coverage,
capacity and activation. Activation remains false throughout this plan.

## Complete data and public-query oracle

Instantiate this matrix for **every** profile/action/alias in the
[profile contract](market-projection-contract.md#exact-profile-coverage), plus
release-bound Aggro Ask/Bid/registry roles. Derive the complete set from pinned
[`market-profiles.json`](../backend/registry/market-profiles.json),
[`venues.json`](../backend/registry/venues.json) and
[`market-composition.json`](../backend/registry/market-composition.json).
Include disabled profiles, unsupported forms and dependency-only outputs. No
entry, alias, composition limit or missing-datum case may disappear silently.

Every row binds network/deployment/script/ABI/action, input/output outrefs,
block hash/slot/transaction ordinal, complete Values, exact asset units and
wallet ownership, datum/redeemer identity, provenance, coverage interval and
finality. Test minimum/maximum and rejected over-limit/mixed compositions. Keep
unknown/missing distinct from empty/zero; never round integer economic values.

| Surface | Required oracle | Existing fixture anchors |
| --- | --- | --- |
| Catalogue, collections/detail/desk, assets/batch/detail, search | All observed mint/burn units, including never-listed/burned/sparse assets; exact supply, policy/unit, CIP-25/CIP-68 field versions/reference siblings, filters/sorts and every cursor boundary; preserve owner-authored fields separately. | Indexer `history_metadata*_test.go`, `history_regression_test.go`; loadqualification `TestMixedCatalogValidatorsBindIdentityAmountsAndKnownArrays`, `TestSparseEmptyIsExplicitAndMissingPageRemainsUnknown`. |
| Listings/offers, wallet books, auction/escrow | Every profile/alias/action, exact outref/owner/dependencies/full Value; late creation cannot resurrect spent successors. Wrong wallet/network/deployment and disabled actions remain denied. | Cardano profile/foreign recovery suites; `TestHistoryForeignColdMarketWithoutReleasePersistsConfirmedActivity`, `TestTokenRiotRemainingHistoryNativeAndBoundValueReadModels`. |
| Sales/activity, floor/volume/home | Ordered disposition/raw members, baskets, ADA/native consideration, fee/royalty/refund allocation, transient same-block outputs, failed collateral and unknown redeemers. Count economics once; incidental assets are not sales. | Indexer `history_transaction_value_test.go`, venue settlement suites, store activity/page/volume suites; `TestMixedHistoryFollowsCanonicalReturnedCursorWithoutRounding`. |
| Original evidence/metadata | Exact original component bytes, position/provenance and datum preimages; reject changed bytes/network/era/identity. NULL differs from known empty; re-encoding never proves originality. | `TestNativeMultiEraOriginalProjection`, `TestNativePR51ProjectionParityAndExactDatum`, `TestNativeOriginalRejectsNetworkIdentityEraAndBodyCorruption`; Adder `TestAdderNativeMultiEraByteIdentity`. |
| Wallet/loyalty/private reads | Exact challenge/session, wallet/stake/holder ownership, expiry, quote/credit/fee amounts, once-only use and no-store. Current ownership requires fresh broker evidence. Historical replay cannot restore discarded credits/pending submissions. | Loyalty/transaction suites; `TestCredentialAndWalletReadsRequireNoStore`, `TestMixedFreshnessRejectsUnknownPricesAndKeepsExactWalletIdentity`. |

Freeze an authenticated coverage interval and an independently derived expected
manifest; a second query against the same projection is not an independent
oracle. Walk every required partition and pagination cursor to completion,
comparing ordered identities, exact fields, row/distinct-member counts,
economic totals and dataset digests. Record total/covered/missing partitions;
check duplicate/missing pages, negative selectors and populated results.
Bounded samples can localize failures but cannot prove complete-dataset parity.

An unavailable interval or absent native profile sample stays unknown. HTTP 200,
empty selectors, aggregate counts, an empty-database digest or one venue do not
prove full history. Compare SQL/public APIs at the same committed point with
cold/hot caches separated; cache hits are not SQL executions or fresh readiness.

## Failure, recovery and authority experiments

Inject faults first in disposable PG18/synthetic peers. Native injection requires
its own exact-resource admission, not a local-test pass. These anchors are tests
to inspect/reuse, not claims that every expanded scenario or native variant ran.
Paths below are relative to `backend/internal` unless Adder is named.

| Case | Observable pass condition | Fixture / additional evidence |
| --- | --- | --- |
| Create/consume between polls | Preserve both events, including within one block, with exact order/outrefs/economics. End-of-block holdings alone are insufficient. | Indexer `TestHistoryDecodePreservesCreateThenSpendEvents` and native parity; repeat against a populated authenticated historical interval. |
| Missed/duplicate/out-of-order | Resume the authenticated saved point, recover contiguous gaps, never double-count or advance incomplete coverage; contradictory order fails closed and late creation cannot resurrect spent books. | `TestNativePullStablePrefixDuplicateRollbackAndFailure`, history ingestion/spending-input and queue duplicate-window tests. Record each injected permutation separately. |
| Changed-block re-inclusion | Same transaction in another block/ordinal after uncommitted rollback retains canonical provenance and one set of effects; crossing committed state freezes work. | Indexer `TestNativeReinclusionChangesBlockAndOrdinalWithoutDuplicatingEffects` uses constructed legacy-JPG create/spend bytes, canonical SQL/archive positions and once-only settlement economics. This local case is not native provider proof; that requires observed authenticated history, never an induced mainnet fork. |
| Shallow/deep rollback | Discard only uncommitted suffixes; distinguish removed block, retained ancestor and post-action tip. No automatic durable SQL rewind. Isolated replay proves equivalence before separately authorized transfer. | Provider `TestNativeUndoSeparatesKnownRetainedCursorFromPostActionTip`, `TestNativeDeepUndoCannotHideBehindUnknownRetainedAncestor`; [isolated replay](indexer-recovery.md). |
| Commit/ack crash | Before commit, effects/cursor/completion roll back; after commit but before ack, SQL's exact point resumes without duplicate economics/outbox. Reconcile ambiguous outcomes. | Indexer `TestNativeDiscoveryCommitBeforeAckAndFailureRecovery`; store `TestArchiveOutboxIsAtomicAndImmutable`. Admitted native variant kills/restarts both sides of each boundary. |
| Stale leaders/revision overlap | Old source/worker/repair claims cannot mutate/complete after expiry/replacement; one current source, bounded pools/sessions. | Queue `TestSourceCommitRequiresCurrentWorkerFence`, `TestSourceLeaseExpiryInsideCommitRollsBackEffectsAndCompletion`, `TestReplacementSourceImmediatelyFencesInterruptedJobClaims`. |
| DB outage/blocked SQL | Provider closes before SQL wait; failed writes/checkpoints roll back, jobs remain retryable, restricted connections recover without owner privileges. | `TestNativeProviderClosedWhileSQLFenceWaits`, queue/baseline suites; native outage/overlap proof separate. |
| Provider outage/quota/reconnect | Reprove network/checkpoint, bounded backoff and durable deferral without consuming deterministic failure budget; uncertain physical sessions stay charged; no 429 amplification. Fallback preserves unknown originals. | `TestNativeFailoverResumesExactCheckpointWithoutInventingOriginals`, `TestProviderDeferralPreservesDurableJobAndRetryBudget`, provider automatic/physical recovery suites. Local exit is not native retirement/metering proof. |
| Bad work/process restart | Durable failure/retry/parking, no success for unresolved work, independent jobs continue; original IDs/claims and stored deadlines survive. | Queue `TestFinalFailureIsDurableAndNormalFailureRetries`, `TestFinalAttemptCrashRecoversAfterCooldown`, `TestPoisonRecoveryEventuallyParksWithoutReportingSuccess`; release-rehearsal claim/deadline tests. |
| Memory/visitor independence | Slow consumer/cancel honor byte/event/time/process bounds; persisted jobs/cursors progress during a recorded interval without API requests/manual kicks. | Adder `TestAdderPipelineStartupSlowConsumerAndCancelAreBounded`, history budget/capacity/stream-lifetime suites. Native RSS/CPU/throughput/backlog/session observations required. |
| Immutable objects/retention | SQL position/outbox and VersionId/SHA/range match; retries/pin races cannot overwrite or evict versions reachable from SQL, PITR or seven retained backups. | Store `TestArchiveSQLCrashRecoveryAndNoObjectIOInTransaction`, `TestArchivePinRaceAndDependencyClosure`, `TestArchiveInferredLiveRootsProtectNativeComponentsAndChildren`, `TestArchiveOldRecoveryManifestRemainsReadable`; native populated exact-version reads required. |
| Private identity/activation off | Missing/wrong/expired mTLS and wrong OIDC subject/audience/role denied. Valid release/key/registry still cannot enable signing/submission/registry operations while inactive; passive validation/authentication remain separate. | Private broker/certificate suites; `TestInactiveServiceCannotRetryDurableAuthorization`, `TestInactiveProviderDeniesEverySubmissionBoundaryBeforeIO`, API/authorizer activation tests. Denial probes never require wallet/on-chain signatures. |

Freeze before/after manifests per fault: cursor/watch/source identity; original
queued/completed/failed/parked jobs and fences; catalogue/book members,
consumption tombstones, activity/sales/economic totals, evidence outbox/object
versions, application-state invariants and expected recovery transitions.
Counts cannot hide replaced records. Record elapsed recovery and attempts,
not only final success. Later passes never overwrite prior failed/canceled runs.

## Recovery, capacity and reversible adoption

Native PITR requires a full seven-day recoverable window, RPO at most 15 minutes
and RTO at most four hours. Record the selected recoverable point and actual lost
committed work; excluded recent points must fit inside measured RPO. Start RTO
at the recovery decision and include provision, SQL restore, job recovery, tail
catch-up and authenticated readiness. Initial full historical replay is separate;
do not subtract catch-up required by the outage to improve the result.

Seven actual daily S3 captures cover whole-DB deletion. Verify distinct dates,
terminal status and immutable manifests; seven manual jobs in a day are not seven
daily points. Restore an admitted archive into a fresh isolated DB, verify exact
SQL identity/restricted roles, then read every referenced media/evidence VersionId
and checksum. Empty source-object sets can qualify SQL restoration but not
populated object retention. Daily dumps do not prove 15-minute RPO; same-region
restores do not prove regional disaster recovery. See [backup operations](render-backups.md).

Per actual dataset scale record catalogue/profile/history coverage, table/index/
WAL storage, growth, replay duration, CPU/RSS, pool waits, provider use, queue lag
and query latency/throughput/error distributions. Separate idle, replay, recovery
and representative browsing: popular-key skew, cold/hot caches, deep/sparse
pagination and concurrent workers. `loadqualification.Planned()` SLOs are targets,
not results or authority for future traffic sizes. Local synthetic fixtures and
initial 20 GB do not establish full-data capacity. Forecast recurring/metered
cost from observed work with uncertainty; retain a separate qualification ledger.
Stop at admitted duration/quota/storage/connection/cost bounds; incomplete stays incomplete.

Decisions are separate: retain disarmed state, continue bounded qualification,
or propose a reviewed source/projection switch. Before switching, preserve exact
old/new image/config/DB/checkpoint manifests, writer termination/fences, restore
proof and a tested rollback procedure. Image rollback cannot reverse SQL writes.
Deep repair uses isolated replay/explicit transfer, never quiet cursor rewind or
old-schema import. Broker standby stops future work after drain, not remote
stream retirement or already committed effects.

Do not recreate discarded credits, auth sessions or pending submissions. New
KMS/release identities do not control or migrate surviving legacy positions.
Design review, deployment, DNS/TLS, synthetic KMS, restore or full data parity
never enables mainnet trading. Wallet signatures, registry initialization,
on-chain transactions and activation stay outside these experiments. Unresolved
native/provider/full-data/cost gates remain explicit in combined acceptance.
