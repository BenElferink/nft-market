import { readAppNetwork } from "@aggro/tx";
import { CIP67_LABEL, cip67Label, type ChainId, type Listing, type MarketEvent, type Offer, type Sale } from "@aggro/types";
import { DEFAULT_CHAIN, parseChainParam, resolveChain, splitCardanoUnit } from "@aggro/types";
import { chainIndexerReady, readyIndexerChains } from "./chain-index.ts";
import {
  applyCachedMetadata,
  classifySpend,
  listingFromUtxo,
  saleFromListing,
  type BlockfrostConfig,
} from "./blockfrost.ts";
import {
  applyAssetCache,
  assetDocComplete,
  catalogCaughtUp,
  collectionStandardFromUnits,
  decodeListingMatch,
  extraPolicyIds,
  identityCount,
  metadataFromKupoDatum,
  policiesFromMatches,
  txUtxosFromMatches,
} from "./catalog-sync.ts";
import { marketWatchAddresses, indexerConfig, kupoConfig } from "./config.ts";
import { derivedCollectionMedia, derivedCollectionTitle, namesForCollectionTitle } from "./collections.ts";
import {
  advanceDiscoverCursor,
  advanceMarketCursor,
  beginDiscoverCursor,
  beginMarketCursor,
  bumpRun,
  claimDiscoverWork,
  claimMarketWork,
  claimPolicySync,
  countCollectionBids,
  countDocs,
  deleteListings,
  deleteOffers,
  emptyIndexCursor,
  ensureCollections,
  fetchAssetMetas,
  fetchCollection,
  fetchCollectionPage,
  fetchCollections,
  fetchFloorListing,
  fetchHome,
  fetchIndexCursor,
  fetchListingDocs,
  fetchListingsWithOtherRunId,
  fetchOffersWithOtherRunId,
  fetchPolicyAssetRows,
  fetchRecentListings,
  fetchRecentOffers,
  fetchRecentSales,
  fetchSalesSince,
  fetchRun,
  sumOfferLovelace,
  finishPolicyShard,
  firebaseConfigured,
  idlePolicyShard,
  listingDocFrom,
  persistAssetMeta,
  persistCollectionDerived,
  persistHome,
  persistIndexCursor,
  persistListings,
  persistMarketEvents,
  persistOffers,
  persistRun,
  persistSales,
  policyShardsReady,
  readPolicyShard,
  salesNotStored,
  touchPolicyLease,
  wakePolicyShard,
  type IndexRun,
  type ListingDoc,
} from "./firebase.ts";
import { buildHomeRollup } from "./home.ts";
import { sumSaleVolumeLovelace } from "./stats.ts";
import { fetchKoiosMetadata, fetchPolicyLocks } from "./koios.ts";
import { needsAssetMetadata } from "./metadata.ts";
import { preferMetadata } from "./tx-metadata.ts";
import {
  fetchMatches,
  fetchSpentWindow,
  kupoPolicyPattern,
  kupoTipSlot,
  matchesToUtxos,
  resolveMatchDatum,
  unitsFromMatches,
  unitFromKupoAssetKey,
  type KupoConfig,
  type KupoMatch,
} from "./kupo.ts";
import {
  eventsFromOpen,
  eventsFromSpend,
  slotToIso,
  type SpendObservation,
  type TxOutput,
} from "./market-activity.ts";
import { SHELL_LISTING_CAP, SHELL_SALE_CAP } from "./shell.ts";
import {
  DISCOVER_PARALLEL,
  DISCOVER_SLOT_WINDOW,
  FILL_DELAY_SECONDS,
  MARKET_SLOT_WINDOW,
  POLICY_SEEK_PAGE,
  POLICY_SLOT_WINDOW,
  QUEUE_GENERATION,
  pickPolicy,
  policyShard,
  shardScanStart,
  type MarketKind,
  type PolicyShard,
} from "./schedule.ts";

export const INDEXER_TOPIC = "indexer";

/** Vercel cron/queues run the Kupo catalog. False = enabled. */
export const INDEXER_HALTED = false;

export type IndexerJob =
  | { type: "start"; chain?: ChainId }
  | { type: "discover-address"; chain: ChainId; runId: string; address: string; createdAfter?: number }
  | { type: "refresh-policies"; chain: ChainId; runId: string; afterPolicyId?: string; shard?: PolicyShard }
  | { type: "sync-policy"; chain: ChainId; runId: string; policyId: string; createdAfter?: number; shard?: PolicyShard }
  | { type: "scan-listings"; chain: ChainId; runId: string; address: string; createdAfter?: number }
  | { type: "scan-sales"; chain: ChainId; runId: string; address: string; createdAfter?: number }
  | { type: "scan-activity"; chain: ChainId; runId: string; address: string; spentAfter?: number }
  | { type: "rollup"; chain: ChainId; runId: string };

export type Enqueue = (
  job: IndexerJob,
  opts?: { idempotencyKey?: string; delaySeconds?: number },
) => Promise<void>;

export type IndexerJobResult = {
  type: IndexerJob["type"] | "skipped";
  runId?: string;
  scanned?: number;
  listings?: number;
  offers?: number;
  sales?: number;
  assets?: number;
  queued?: number;
};

const ASSET_SLICE = 40;

function optionalSlot(value: unknown): number | undefined {
  return typeof value === "number" && Number.isFinite(value) && value > 0 ? value : undefined;
}

function parseShard(value: unknown): PolicyShard | undefined {
  return value === 0 || value === 1 || value === 2 ? value : undefined;
}

function generationRunId(run: IndexRun | null): string | undefined {
  const value = run?.queueGeneration;
  const prefix = `${QUEUE_GENERATION}:`;
  if (!value?.startsWith(prefix)) return undefined;
  const runId = value.slice(prefix.length);
  return runId || undefined;
}

function sameRun(run: IndexRun | null, runId: string): run is IndexRun {
  return generationRunId(run) === runId;
}

function jobChain(job: IndexerJob): ChainId {
  if ("chain" in job && job.chain) return resolveChain(job.chain);
  return DEFAULT_CHAIN;
}

function parseJobChain(row: { chain?: unknown }): ChainId {
  return parseChainParam(typeof row.chain === "string" ? row.chain : undefined) ?? DEFAULT_CHAIN;
}

export function parseIndexerJob(input: unknown): IndexerJob | null {
  if (!input || typeof input !== "object") return null;
  const row = input as {
    type?: unknown;
    chain?: unknown;
    runId?: unknown;
    address?: unknown;
    policyId?: unknown;
    afterPolicyId?: unknown;
    createdAfter?: unknown;
    spentAfter?: unknown;
    page?: unknown;
    shard?: unknown;
  };
  if (row.type === "start") {
    const chain = parseChainParam(typeof row.chain === "string" ? row.chain : undefined);
    return chain ? { type: "start", chain } : { type: "start" };
  }
  if (typeof row.runId !== "string" || !row.runId) return null;
  const chain = parseJobChain(row);
  if (row.type === "refresh-policies") {
    const shard = parseShard(row.shard);
    return {
      type: "refresh-policies",
      chain,
      runId: row.runId,
      ...(typeof row.afterPolicyId === "string" ? { afterPolicyId: row.afterPolicyId } : {}),
      ...(shard != null ? { shard } : {}),
    };
  }
  if (row.type === "rollup") return { type: "rollup", chain, runId: row.runId };
  if (row.type === "sync-policy" && typeof row.policyId === "string" && row.policyId) {
    return {
      type: "sync-policy",
      chain,
      runId: row.runId,
      policyId: row.policyId.toLowerCase(),
      ...(optionalSlot(row.createdAfter) != null ? { createdAfter: optionalSlot(row.createdAfter) } : {}),
      ...(parseShard(row.shard) != null ? { shard: parseShard(row.shard) } : {}),
    };
  }
  if (typeof row.address !== "string" || !row.address) return null;
  const createdAfter = optionalSlot(row.createdAfter);
  if (row.type === "discover-address") {
    return {
      type: "discover-address",
      chain,
      runId: row.runId,
      address: row.address,
      ...(createdAfter != null ? { createdAfter } : {}),
    };
  }
  if (row.type === "scan-listings") {
    return {
      type: "scan-listings",
      chain,
      runId: row.runId,
      address: row.address,
      ...(createdAfter != null ? { createdAfter } : {}),
    };
  }
  if (row.type === "scan-sales") {
    return {
      type: "scan-sales",
      chain,
      runId: row.runId,
      address: row.address,
      ...(createdAfter != null ? { createdAfter } : {}),
    };
  }
  if (row.type === "scan-activity") {
    const spentAfter = optionalSlot(row.spentAfter);
    return {
      type: "scan-activity",
      chain,
      runId: row.runId,
      address: row.address,
      ...(spentAfter != null ? { spentAfter } : {}),
    };
  }
  if (row.type === "scan-address") {
    return {
      type: "scan-listings",
      chain,
      runId: row.runId,
      address: row.address,
      ...(createdAfter != null ? { createdAfter } : {}),
    };
  }
  return null;
}

export async function processIndexerJob(job: IndexerJob, enqueue: Enqueue): Promise<IndexerJobResult> {
  if (!firebaseConfigured()) return { type: "skipped" };
  if (job.type === "start") {
    return startRun(enqueue, job.chain);
  }
  const chain = jobChain(job);
  if (!chainIndexerReady(chain)) return { type: "skipped" };
  const cfg = kupoConfig();
  const bfCfg = indexerConfig();
  if (chain === "cardano" && !cfg) return { type: "skipped" };
  switch (job.type) {
    case "discover-address":
      return discoverAddress(cfg!, job, enqueue);
    case "refresh-policies":
      return refreshPolicies(cfg!, job, enqueue);
    case "sync-policy":
      return syncPolicy(cfg!, bfCfg, job, enqueue);
    case "scan-listings":
      return scanListings(cfg!, bfCfg, job, enqueue);
    case "scan-sales":
      return scanSales(cfg!, bfCfg, job, enqueue);
    case "scan-activity":
      return scanActivity(cfg!, bfCfg, job, enqueue);
    case "rollup":
      return rollup(job);
  }
}

async function startRun(enqueue: Enqueue, chain?: ChainId): Promise<IndexerJobResult> {
  const desks = chain ? [resolveChain(chain)] : readyIndexerChains();
  let queued = 0;
  let runId: string | undefined;
  for (const desk of desks) {
    const result = await startChainRun(desk, enqueue);
    queued += result.queued ?? 0;
    runId = result.runId ?? runId;
  }
  return { type: "start", runId, queued };
}

async function startChainRun(chain: ChainId, enqueue: Enqueue): Promise<IndexerJobResult> {
  if (!chainIndexerReady(chain)) return { type: "start", queued: 0 };
  const addresses = chain === "cardano" ? marketWatchAddresses() : [];
  if (!addresses.length) return { type: "start", queued: 0 };
  const current = await fetchRun(chain);
  const now = Date.now();
  const bound = generationRunId(current);
  const runId = bound ?? `${chain}-${Date.now()}`;
  if (!bound) {
    await persistRun({
      runId,
      chain,
      phase: "catalog",
      catalogPending: 0,
      listingPending: 0,
      salesPending: 0,
      scanned: 0,
      listings: current?.listings ?? 0,
      offers: current?.offers ?? 0,
      sales: current?.sales ?? 0,
      assets: current?.assets ?? 0,
      startedAt: now,
      updatedAt: now,
      queueGeneration: `${QUEUE_GENERATION}:${runId}`,
    });
    await ensureCollections(extraPolicyIds().map((policyId) => ({ policyId, chain })));
  } else {
    await bumpRun(runId, {}, undefined, chain);
  }
  let queued = 0;
  const claimed = await claimDiscoverWork(chain, addresses, DISCOVER_PARALLEL, now);
  for (const row of claimed) {
    await enqueueDiscover(chain, runId, row.address, row.cursor, enqueue);
    queued += 1;
  }
  const bucket = Math.floor(now / (FILL_DELAY_SECONDS * 1000));
  for (const shard of await policyShardsReady(chain, now)) {
    await enqueuePolicySeek(chain, runId, shard, enqueue, `b${bucket}`);
    queued += 1;
  }
  const market = await claimMarketWork(chain, now);
  if (market) {
    await enqueueMarket(chain, runId, market, enqueue);
    queued += 1;
  }
  await enqueue(
    { type: "start", chain },
    { idempotencyKey: `start:${chain}:${bucket + 1}`, delaySeconds: FILL_DELAY_SECONDS },
  );
  await enqueue(
    { type: "rollup", chain, runId },
    { idempotencyKey: `rollup:${chain}:${Math.floor(now / 3_600_000)}` },
  );
  return { type: "start", runId, queued: queued + 2 };
}

async function enqueueDiscover(
  chain: ChainId,
  runId: string,
  address: string,
  cursor: number,
  enqueue: Enqueue,
): Promise<void> {
  await enqueue(
    { type: "discover-address", chain, runId, address, createdAfter: cursor },
    { idempotencyKey: `disc:${chain}:${address}:${cursor}` },
  );
}

async function enqueuePolicySeek(
  chain: ChainId,
  runId: string,
  shard: PolicyShard,
  enqueue: Enqueue,
  key: string,
  afterPolicyId?: string,
): Promise<void> {
  await enqueue(
    {
      type: "refresh-policies",
      chain,
      runId,
      shard,
      ...(afterPolicyId ? { afterPolicyId } : {}),
    },
    { idempotencyKey: `seek:${chain}:${shard}:${key}` },
  );
}

async function enqueueMarket(
  chain: ChainId,
  runId: string,
  step: { address: string; kind: MarketKind; cursor: number },
  enqueue: Enqueue,
): Promise<void> {
  if (step.kind === "listings") {
    await enqueue(
      { type: "scan-listings", chain, runId, address: step.address, createdAfter: step.cursor },
      { idempotencyKey: `list:${chain}:${step.address}:${step.cursor}` },
    );
    return;
  }
  if (step.kind === "sales") {
    await enqueue(
      { type: "scan-sales", chain, runId, address: step.address, createdAfter: step.cursor },
      { idempotencyKey: `sale:${chain}:${step.address}:${step.cursor}` },
    );
    return;
  }
  await enqueue(
    { type: "scan-activity", chain, runId, address: step.address, spentAfter: step.cursor },
    { idempotencyKey: `act:${chain}:${step.address}:${step.cursor}` },
  );
}

async function handoffPolicy(
  chain: ChainId,
  runId: string,
  policyId: string,
  enqueue: Enqueue,
): Promise<void> {
  const shard = policyShard(policyId);
  await finishPolicyShard(chain, shard, policyId);
  await enqueuePolicySeek(chain, runId, shard, enqueue, policyId, policyId);
}

async function discoverAddress(
  cfg: KupoConfig,
  job: Extract<IndexerJob, { type: "discover-address" }>,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  const chain = job.chain;
  const run = await fetchRun(chain);
  if (!sameRun(run, job.runId)) return { type: "discover-address", runId: job.runId };
  const createdAfter = job.createdAfter ?? 1;
  const claim = await beginDiscoverCursor(chain, job.address, createdAfter);
  if (claim.status === "heal") {
    await enqueueDiscover(chain, job.runId, job.address, claim.cursor, enqueue);
    return { type: "discover-address", runId: job.runId, queued: 1 };
  }
  if (claim.status === "wait") throw new Error(`discover cursor for ${job.address} is not at ${createdAfter} yet`);
  if (claim.status !== "owned") return { type: "discover-address", runId: job.runId };
  const createdBefore = createdAfter + DISCOVER_SLOT_WINDOW;
  const page = await fetchMatches(cfg, job.address, {
    unspent: true,
    createdAfter,
    createdBefore,
  });
  const matches = page.matches;
  const policies = policiesFromMatches(matches);
  if (policies.length) await ensureCollections(policies.map((policyId) => ({ policyId, chain })));
  await bumpRun(job.runId, { scanned: matches.length }, undefined, chain);
  const tip = await kupoTipSlot(cfg);
  const caughtUp = catalogCaughtUp(createdBefore, tip);
  if (!caughtUp) await enqueueDiscover(chain, job.runId, job.address, createdBefore, enqueue);
  const advanced = await advanceDiscoverCursor(
    chain,
    marketWatchAddresses(),
    job.address,
    createdBefore,
    caughtUp,
  );
  let queued = caughtUp ? 0 : 1;
  if (advanced.nextDiscover && advanced.nextDiscover.address !== job.address) {
    await enqueueDiscover(chain, job.runId, advanced.nextDiscover.address, advanced.nextDiscover.cursor, enqueue);
    queued += 1;
  }
  if (advanced.nextMarket) {
    await enqueueMarket(chain, job.runId, advanced.nextMarket, enqueue);
    queued += 1;
  }
  const first = policies[0];
  if (first) {
    const shard = await wakePolicyShard(chain, first);
    if (shard != null) {
      await enqueuePolicySeek(chain, job.runId, shard, enqueue, `wake:${Math.floor(Date.now() / 3_600_000)}`);
      queued += 1;
    }
  }
  return { type: "discover-address", runId: job.runId, scanned: matches.length, queued };
}

async function refreshPolicies(
  cfg: KupoConfig,
  job: Extract<IndexerJob, { type: "refresh-policies" }>,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  const chain = job.chain;
  const run = await fetchRun(chain);
  if (!sameRun(run, job.runId)) return { type: "refresh-policies", runId: job.runId };
  const shard = job.shard ?? 0;
  const now = Date.now();
  const state = await readPolicyShard(chain, shard);
  if (state.currentPolicy && state.leaseUntil > now) {
    const held = await fetchCollection(state.currentPolicy, chain);
    const heldCursor = held?.catalogCursorSlot;
    const heldAfter = heldCursor && heldCursor > 0 ? heldCursor : undefined;
    await enqueue(
      {
        type: "sync-policy",
        chain,
        runId: job.runId,
        policyId: state.currentPolicy,
        shard,
        ...(heldAfter ? { createdAfter: heldAfter } : {}),
      },
      { idempotencyKey: `pol:${chain}:${state.currentPolicy}:${heldAfter ?? 0}` },
    );
    return { type: "refresh-policies", runId: job.runId, queued: 1 };
  }
  if (state.idleUntil > now) return { type: "refresh-policies", runId: job.runId, queued: 0 };
  const tip = await kupoTipSlot(cfg);
  let after = job.afterPolicyId ?? state.after ?? shardScanStart(shard);
  for (let pageNo = 0; pageNo < 8; pageNo += 1) {
    const page = await fetchCollectionPage(after, POLICY_SEEK_PAGE, chain);
    const pick = pickPolicy(shard, page, POLICY_SEEK_PAGE, tip);
    if ("policyId" in pick) {
      const row = page.find((collection) => collection.policyId === pick.policyId);
      const cursor = row?.catalogCursorSlot;
      const createdAfter = cursor && cursor > 0 ? cursor : undefined;
      const claimed = await claimPolicySync(chain, shard, pick.policyId, now);
      if (!claimed) return { type: "refresh-policies", runId: job.runId, queued: 0 };
      await enqueue(
        {
          type: "sync-policy",
          chain,
          runId: job.runId,
          policyId: pick.policyId,
          shard,
          ...(createdAfter ? { createdAfter } : {}),
        },
        { idempotencyKey: `pol:${chain}:${pick.policyId}:${createdAfter ?? 0}` },
      );
      return { type: "refresh-policies", runId: job.runId, queued: 1 };
    }
    if ("seekAfter" in pick) {
      after = pick.seekAfter;
      continue;
    }
    await idlePolicyShard(chain, shard, now);
    return { type: "refresh-policies", runId: job.runId, queued: 0 };
  }
  await enqueuePolicySeek(chain, job.runId, shard, enqueue, after ?? "page", after);
  return { type: "refresh-policies", runId: job.runId, queued: 1 };
}

async function syncPolicy(
  cfg: KupoConfig,
  bfCfg: BlockfrostConfig | null,
  job: Extract<IndexerJob, { type: "sync-policy" }>,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  const chain = job.chain;
  const run = await fetchRun(chain);
  if (!sameRun(run, job.runId)) return { type: "sync-policy", runId: job.runId };
  const shard = job.shard ?? policyShard(job.policyId);
  await touchPolicyLease(chain, shard, job.policyId);
  const existing = await fetchCollection(job.policyId, chain);
  const createdAfter = job.createdAfter ?? existing?.catalogCursorSlot ?? 0;
  const createdBefore = createdAfter + POLICY_SLOT_WINDOW;
  const page = await fetchMatches(
    cfg,
    kupoPolicyPattern(job.policyId),
    {
      unspent: true,
      createdAfter: createdAfter || undefined,
      createdBefore,
    },
    createdAfter === 0 ? existing?.catalogEtag : undefined,
  );
  if (page.notModified) {
    const tip = await kupoTipSlot(cfg);
    await refreshStoredCollection(
      cfg,
      job.policyId,
      chain,
      { assetsComplete: true, catalogEtag: page.etag, catalogCursorSlot: tip },
      true,
    );
    await handoffPolicy(chain, job.runId, job.policyId, enqueue);
    return { type: "sync-policy", runId: job.runId, assets: 0, queued: 1 };
  }
  const units = unitsFromMatches(page.matches, job.policyId);
  const metas = await fetchAssetMetas(units, chain);
  const pendingUnits = units.filter((unit) => !metas.get(unit)?.complete);
  const cache = new Map<string, string | null>();
  const slice = pendingUnits.slice(0, ASSET_SLICE);
  const drafts: Array<{ unit: string; meta: ReturnType<typeof metadataFromKupoDatum>; slot?: number }> = [];
  for (const unit of slice) {
    const match =
      page.matches.find((row) =>
        Object.keys(row.value.assets ?? {}).some(
          (key) => unitFromKupoAssetKey(key).toLowerCase() === unit,
        ),
      ) ?? page.matches[0];
    const datum = match ? await resolveMatchDatum(cfg, match, cache, bfCfg) : null;
    const meta = metadataFromKupoDatum(datum);
    const sibling = await cip68SiblingMeta(unit, page.matches, cache, cfg, bfCfg);
    drafts.push({
      unit,
      meta: preferMetadata(meta, sibling),
      slot: match?.created_at?.slot_no,
    });
  }
  const missing = drafts.filter((row) => needsAssetMetadata(row.meta)).map((row) => row.unit);
  const koios = missing.length ? await fetchKoiosMetadata(missing) : new Map();
  let written = 0;
  for (const draft of drafts) {
    const lookedUp = koios.get(draft.unit.toLowerCase());
    const merged = lookedUp ? preferMetadata(draft.meta, lookedUp.meta) : draft.meta;
    const parts = splitCardanoUnit(draft.unit);
    await persistAssetMeta(draft.unit, {
      ...merged,
      chain,
      policyId: job.policyId,
      assetName: parts.assetName,
      complete: assetDocComplete(merged) || Boolean(lookedUp),
      createdAtSlot: draft.slot,
    });
    written += 1;
  }
  if (pendingUnits.length > ASSET_SLICE) {
    await refreshStoredCollection(cfg, job.policyId, chain);
    await enqueue(
      { type: "sync-policy", chain, runId: job.runId, policyId: job.policyId, shard, createdAfter },
      { idempotencyKey: `pol:${chain}:${job.policyId}:${createdAfter}:${pendingUnits[ASSET_SLICE]}` },
    );
    await bumpRun(job.runId, { assets: written }, undefined, chain);
    return { type: "sync-policy", runId: job.runId, assets: written, queued: 1 };
  }
  const tip = await kupoTipSlot(cfg);
  if (!catalogCaughtUp(createdBefore, tip)) {
    await refreshStoredCollection(cfg, job.policyId, chain, {
      catalogCursorSlot: createdBefore,
      catalogEtag: page.etag,
    });
    await enqueue(
      { type: "sync-policy", chain, runId: job.runId, policyId: job.policyId, shard, createdAfter: createdBefore },
      { idempotencyKey: `pol:${chain}:${job.policyId}:${createdBefore}` },
    );
    await bumpRun(job.runId, { assets: written }, undefined, chain);
    return { type: "sync-policy", runId: job.runId, assets: written, queued: 1 };
  }
  await refreshStoredCollection(cfg, job.policyId, chain, {
    assetsComplete: true,
    catalogEtag: page.etag,
    catalogCursorSlot: createdBefore,
  }, true);
  await bumpRun(job.runId, { assets: written }, undefined, chain);
  await handoffPolicy(chain, job.runId, job.policyId, enqueue);
  return { type: "sync-policy", runId: job.runId, assets: written, queued: 1 };
}

async function refreshStoredCollection(
  cfg: KupoConfig,
  policyId: string,
  chain: ChainId,
  extra: { assetsComplete?: boolean; catalogEtag?: string; catalogCursorSlot?: number } = {},
  lookupLock = false,
): Promise<void> {
  const existing = await fetchCollection(policyId, chain);
  const rows = await fetchPolicyAssetRows(policyId, chain);
  if (!existing || rows.length === 0) {
    await persistCollectionDerived(
      policyId,
      {
        ...extra,
        ...(rows.length === 0 && extra.assetsComplete ? { assetCount: 0, onChainAssetCount: 0 } : {}),
      },
      chain,
    );
    return;
  }
  const units = rows.map((row) => `${policyId}${row.assetName}`);
  let policyLocked = existing.policyLocked;
  if (lookupLock && policyLocked !== true) {
    const tip = await kupoTipSlot(cfg);
    const locked = (await fetchPolicyLocks([policyId], tip)).get(policyId.toLowerCase());
    if (locked != null) policyLocked = locked;
  }
  const title = derivedCollectionTitle(existing, namesForCollectionTitle(rows));
  const media = derivedCollectionMedia(
    existing,
    rows.map((row) => ({
      unit: row.unit || `${policyId}${row.assetName}`,
      image: row.image,
      assetName: row.assetName,
      createdAtSlot: row.createdAtSlot,
      fetchedAt: row.fetchedAt,
    })),
  );
  await persistCollectionDerived(
    policyId,
    {
      ...extra,
      assetCount: identityCount(units),
      onChainAssetCount: rows.length,
      metadataStandard: collectionStandardFromUnits(units),
      ...(policyLocked != null ? { policyLocked } : {}),
      ...(title && title !== existing.title ? { title } : {}),
      ...(media ?? {}),
    },
    chain,
  );
}

async function cip68SiblingMeta(
  unit: string,
  matches: KupoMatchLike[],
  cache: Map<string, string | null>,
  cfg: KupoConfig,
  bfCfg: BlockfrostConfig | null,
): Promise<ReturnType<typeof metadataFromKupoDatum>> {
  const name = unit.slice(56);
  if (cip67Label(name) !== 222) return {};
  const refName = `${CIP67_LABEL.referenceNft}${name.slice(8)}`;
  const match = matches.find((row) =>
    Object.keys(row.value.assets ?? {}).some((key) =>
      unitFromKupoAssetKey(key).toLowerCase().endsWith(refName),
    ),
  );
  if (!match) return {};
  const datum = await resolveMatchDatum(cfg, match, cache, bfCfg);
  return metadataFromKupoDatum(datum);
}

type KupoMatchLike = Parameters<typeof resolveMatchDatum>[1];

async function persistDecoded(runId: string, chain: ChainId, listings: Listing[], offers: Offer[]): Promise<void> {
  const metas = await fetchAssetMetas(listings.map((listing) => listing.asset.unit), chain);
  const previous = await fetchListingDocs(listings.map((listing) => listing.id), chain);
  const docs: ListingDoc[] = listings.map((listing) => {
    const prev = previous.get(listing.id);
    const cached = metas.get(listing.asset.unit.toLowerCase());
    const merged = applyCachedMetadata({ ...listing, chain }, prev, cached);
    const withTime = {
      ...merged,
      chain,
      listedAt: prev?.listedAt ?? merged.listedAt,
    };
    const doc = listingDocFrom(withTime, runId, needsAssetMetadata(withTime) && !cached);
    if (!doc.listedAt && prev?.listedAtMs) return { ...doc, listedAtMs: prev.listedAtMs };
    return doc;
  });
  await persistListings(docs);
  await persistOffers(offers.map((offer) => ({ ...offer, chain })), runId);
  const stubs = [
    ...listings.map((listing) => ({ policyId: listing.collectionPolicyId, chain, listing })),
    ...offers.map((offer) => ({ policyId: offer.policyId, chain })),
  ];
  for (let i = 0; i < stubs.length; i += 80) {
    await ensureCollections(stubs.slice(i, i + 80));
  }
  const seen = new Set<string>();
  for (const listing of listings) {
    if (seen.has(listing.collectionPolicyId)) continue;
    seen.add(listing.collectionPolicyId);
    const floor = await fetchFloorListing(listing.collectionPolicyId, chain);
    if (floor) {
      await persistCollectionDerived(listing.collectionPolicyId, {
        floorLovelace: floor.priceLovelace,
      }, chain);
    }
  }
}

async function writeHome(chain: ChainId): Promise<void> {
  const since24h = Date.now() - 24 * 60 * 60 * 1000;
  const [
    offerCount,
    collectionBidCount,
    listings,
    offers,
    sales,
    collections,
    offerTvlLovelace,
    sales24h,
  ] = await Promise.all([
    countDocs("offers", chain),
    countCollectionBids(chain),
    fetchRecentListings(SHELL_LISTING_CAP, chain),
    fetchRecentOffers(SHELL_LISTING_CAP, chain),
    fetchRecentSales(SHELL_SALE_CAP, chain),
    fetchCollections(),
    sumOfferLovelace(chain),
    fetchSalesSince(since24h, 10_000, chain),
  ]);
  await persistHome(
    buildHomeRollup({
      listings,
      offers,
      sales,
      collections: collections.filter((row) => resolveChain(row.chain) === chain),
      offerCount,
      collectionBidCount,
      offerTvlLovelace,
      volume24hLovelace: sumSaleVolumeLovelace(sales24h, 1),
    }),
    chain,
  );
}

function txOutput(match: KupoMatch): TxOutput {
  let lovelace = 0n;
  try {
    lovelace = BigInt(String(match.value.coins ?? 0));
  } catch {
    lovelace = 0n;
  }
  return {
    address: match.address,
    lovelace,
    units: Object.keys(match.value.assets ?? {}).map((key) => unitFromKupoAssetKey(key)),
  };
}

async function decorateEvents(events: MarketEvent[], chain: ChainId): Promise<MarketEvent[]> {
  const units = [...new Set(events.flatMap((event) => (event.unit ? [event.unit] : [])))];
  const metas = await fetchAssetMetas(units, chain);
  return events.map((event) => {
    if (!event.unit) return { ...event, chain };
    const meta = metas.get(event.unit.toLowerCase());
    const name =
      meta?.name && (!event.name || event.name === event.unit.slice(-12)) ? meta.name : event.name;
    const image = event.image || meta?.image || undefined;
    return { ...event, chain, ...(name ? { name } : {}), ...(image ? { image } : {}) };
  });
}

async function spendObservation(
  cfg: KupoConfig,
  bfCfg: BlockfrostConfig | null,
  txHash: string,
  inputs: KupoMatch[],
  cache: Map<string, string | null>,
  network: ReturnType<typeof readAppNetwork>,
): Promise<SpendObservation | null> {
  const spentAt = slotToIso(inputs[0]?.spent_at?.slot_no, network);
  if (!spentAt) return null;
  const page = await fetchMatches(cfg, txHash, {});
  const spentListings: SpendObservation["spentListings"] = [];
  const spentOffers: SpendObservation["spentOffers"] = [];
  for (const match of inputs) {
    const datum = await resolveMatchDatum(cfg, match, cache, bfCfg);
    const decoded = decodeListingMatch(match, match.address, datum);
    const postedAt = slotToIso(match.created_at?.slot_no, network);
    if (decoded.listing) spentListings.push({ ...decoded.listing, postedAt });
    if (decoded.offer?.policyId) spentOffers.push({ ...decoded.offer, postedAt });
  }
  const createdListings: Listing[] = [];
  const createdOffers: Offer[] = [];
  const outputs: TxOutput[] = [];
  for (const match of page.matches) {
    outputs.push(txOutput(match));
    const datum = await resolveMatchDatum(cfg, match, cache, bfCfg);
    const decoded = decodeListingMatch(match, match.address, datum);
    if (decoded.listing) createdListings.push(decoded.listing);
    if (decoded.offer?.policyId) createdOffers.push(decoded.offer);
  }
  return {
    txHash,
    spentAt,
    watch: new Set(marketWatchAddresses()),
    spentListings,
    spentOffers,
    createdListings,
    createdOffers,
    outputs,
  };
}

async function recordSpendActivity(
  cfg: KupoConfig,
  bfCfg: BlockfrostConfig | null,
  matches: KupoMatch[],
  chain: ChainId,
): Promise<void> {
  const network = readAppNetwork(process.env.NEXT_PUBLIC_NETWORK);
  const groups = new Map<string, KupoMatch[]>();
  for (const match of matches) {
    const txHash = match.spent_at?.transaction_id;
    if (!txHash) continue;
    const rows = groups.get(txHash) ?? [];
    rows.push(match);
    groups.set(txHash, rows);
  }
  const cache = new Map<string, string | null>();
  const events: MarketEvent[] = [];
  for (const [txHash, inputs] of groups) {
    const observation = await spendObservation(cfg, bfCfg, txHash, inputs, cache, network);
    if (!observation) continue;
    events.push(...eventsFromSpend(observation));
  }
  const decorated = await decorateEvents(events, chain);
  if (decorated.length) await persistMarketEvents(decorated);
}

async function scanListings(
  cfg: KupoConfig,
  bfCfg: BlockfrostConfig | null,
  job: Extract<IndexerJob, { type: "scan-listings" }>,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  const chain = job.chain;
  const run = await fetchRun(chain);
  if (!sameRun(run, job.runId)) return { type: "scan-listings", runId: job.runId };
  const createdAfter = job.createdAfter ?? 1;
  const claim = await beginMarketCursor(chain, job.address, "listings", createdAfter);
  if (claim.status === "heal") {
    await enqueueMarket(chain, job.runId, { address: job.address, kind: claim.kind, cursor: claim.cursor }, enqueue);
    return { type: "scan-listings", runId: job.runId, queued: 1 };
  }
  if (claim.status === "wait") throw new Error(`listings cursor for ${job.address} is not at ${createdAfter} yet`);
  if (claim.status !== "owned") return { type: "scan-listings", runId: job.runId };
  const createdBefore = createdAfter + MARKET_SLOT_WINDOW;
  const page = await fetchMatches(cfg, job.address, {
    unspent: true,
    createdAfter,
    createdBefore,
  });
  const matches = page.matches;
  const utxos = await matchesToUtxos(cfg, matches, bfCfg);
  const network = readAppNetwork(process.env.NEXT_PUBLIC_NETWORK);
  const listings: Listing[] = [];
  const offers: Offer[] = [];
  for (let i = 0; i < utxos.length; i += 1) {
    const utxo = utxos[i]!;
    const match = matches[i];
    const decoded = listingFromUtxo(utxo, job.address);
    const listedAt = slotToIso(match?.created_at?.slot_no, network);
    if (decoded.listing) {
      listings.push({
        ...decoded.listing,
        chain,
        ...(listedAt ? { listedAt } : {}),
      });
    }
    if (decoded.offer?.policyId) offers.push({ ...decoded.offer, chain });
  }
  const metas = await fetchAssetMetas(listings.map((listing) => listing.asset.unit), chain);
  const withMeta = listings.map((listing) =>
    applyAssetCache(listing, metas.get(listing.asset.unit.toLowerCase())),
  );
  await persistDecoded(job.runId, chain, withMeta, offers);
  const opened = eventsFromOpen({
    listings: withMeta,
    offers,
    postedAt: (utxo) => {
      const match = matches.find(
        (row) => row.transaction_id === utxo.txHash && row.output_index === utxo.index,
      );
      return slotToIso(match?.created_at?.slot_no, network);
    },
  });
  const openedEvents = await decorateEvents(opened, chain);
  if (openedEvents.length) await persistMarketEvents(openedEvents);
  await bumpRun(job.runId, {
    scanned: matches.length,
    listings: listings.length,
    offers: offers.length,
  }, undefined, chain);
  if (listings.length || offers.length) await writeHome(chain);
  const tip = await kupoTipSlot(cfg);
  const caughtUp = catalogCaughtUp(createdBefore, tip);
  if (!caughtUp) {
    await enqueueMarket(chain, job.runId, { address: job.address, kind: "listings", cursor: createdBefore }, enqueue);
  }
  const next = await advanceMarketCursor(chain, job.address, "listings", caughtUp ? 1 : createdBefore, caughtUp);
  if (next && (caughtUp || next.address !== job.address)) await enqueueMarket(chain, job.runId, next, enqueue);
  return {
    type: "scan-listings",
    runId: job.runId,
    scanned: matches.length,
    listings: listings.length,
    offers: offers.length,
    queued: next ? 1 : 0,
  };
}

async function scanSales(
  cfg: KupoConfig,
  bfCfg: BlockfrostConfig | null,
  job: Extract<IndexerJob, { type: "scan-sales" }>,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  const chain = job.chain;
  const run = await fetchRun(chain);
  if (!sameRun(run, job.runId)) return { type: "scan-sales", runId: job.runId };
  const createdAfter = job.createdAfter ?? 1;
  const claim = await beginMarketCursor(chain, job.address, "sales", createdAfter);
  if (claim.status === "heal") {
    await enqueueMarket(chain, job.runId, { address: job.address, kind: claim.kind, cursor: claim.cursor }, enqueue);
    return { type: "scan-sales", runId: job.runId, queued: 1 };
  }
  if (claim.status === "wait") throw new Error(`sales cursor for ${job.address} is not at ${createdAfter} yet`);
  if (claim.status !== "owned") return { type: "scan-sales", runId: job.runId };
  const cursor = (await fetchIndexCursor(chain)) ?? emptyIndexCursor();
  const from = createdAfter > 1 ? createdAfter : Math.max(1, cursor.salesSlot ?? 1);
  const to = from + MARKET_SLOT_WINDOW;
  const spent = await fetchSpentWindow(cfg, job.address, from, to);
  const watch = new Set(marketWatchAddresses());
  const sales: Sale[] = [];
  let maxSlot = cursor.salesSlot ?? 0;
  const cache = new Map<string, string | null>();
  for (const match of spent) {
    const slot = match.spent_at?.slot_no ?? 0;
    if (slot > maxSlot) maxSlot = slot;
    const spendTx = match.spent_at?.transaction_id;
    const datum = await resolveMatchDatum(cfg, match, cache, bfCfg);
    const decoded = decodeListingMatch(match, job.address, datum);
    if (!decoded.listing) continue;
    if (!spendTx) continue;
    const outputs = await fetchMatches(cfg, spendTx, {});
    const classified = classifySpend(txUtxosFromMatches(outputs.matches, match), watch, decoded.listing);
    if (classified !== "sale") continue;
    const soldAt = new Date().toISOString();
    sales.push({ ...saleFromListing(decoded.listing, spendTx, soldAt), chain });
  }
  const fresh = await salesNotStored(sales);
  if (fresh.length) {
    await persistSales(fresh);
    for (const sale of fresh) {
      const existing = await fetchCollection(sale.collectionPolicyId, chain);
      const current = BigInt(existing?.volumeLovelace ?? "0");
      await persistCollectionDerived(sale.collectionPolicyId, {
        volumeLovelace: (current + BigInt(sale.priceLovelace)).toString(),
      }, chain);
    }
    await ensureCollections(fresh.map((sale) => ({ policyId: sale.collectionPolicyId, chain, sale })));
  }
  await recordSpendActivity(cfg, bfCfg, spent, chain);
  const tip = await kupoTipSlot(cfg);
  const caughtUp = catalogCaughtUp(to, tip);
  if (caughtUp) {
    const staleOffers = await fetchOffersWithOtherRunId(job.runId, 400, chain);
    if (staleOffers.length) await deleteOffers(staleOffers.map((offer) => offer.id), chain);
    const vanished = await fetchListingsWithOtherRunId(job.runId, 400, chain);
    if (vanished.length) await deleteListings(vanished.map((listing) => listing.id), chain);
  }
  if (maxSlot) await persistIndexCursor({ ...cursor, salesSlot: Math.max(maxSlot, to) }, chain);
  await bumpRun(job.runId, { sales: fresh.length, scanned: spent.length }, undefined, chain);
  if (!caughtUp) {
    await enqueueMarket(chain, job.runId, { address: job.address, kind: "sales", cursor: to }, enqueue);
  }
  const next = await advanceMarketCursor(chain, job.address, "sales", caughtUp ? 1 : to, caughtUp);
  if (next && (caughtUp || next.address !== job.address)) await enqueueMarket(chain, job.runId, next, enqueue);
  return { type: "scan-sales", runId: job.runId, sales: fresh.length, scanned: spent.length, queued: next ? 1 : 0 };
}

async function scanActivity(
  cfg: KupoConfig,
  bfCfg: BlockfrostConfig | null,
  job: Extract<IndexerJob, { type: "scan-activity" }>,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  const chain = job.chain;
  const run = await fetchRun(chain);
  if (!sameRun(run, job.runId)) return { type: "scan-activity", runId: job.runId };
  const spentAfter = job.spentAfter ?? 1;
  const claim = await beginMarketCursor(chain, job.address, "activity", spentAfter);
  if (claim.status === "heal") {
    await enqueueMarket(chain, job.runId, { address: job.address, kind: claim.kind, cursor: claim.cursor }, enqueue);
    return { type: "scan-activity", runId: job.runId, queued: 1 };
  }
  if (claim.status === "wait") throw new Error(`activity cursor for ${job.address} is not at ${spentAfter} yet`);
  if (claim.status !== "owned") return { type: "scan-activity", runId: job.runId };
  const cursor = (await fetchIndexCursor(chain)) ?? emptyIndexCursor();
  const from = spentAfter > 1 ? spentAfter : Math.max(1, cursor.activityByAddress?.[job.address] ?? 1);
  const to = from + MARKET_SLOT_WINDOW;
  const matches = await fetchSpentWindow(cfg, job.address, from, to);
  await recordSpendActivity(cfg, bfCfg, matches, chain);
  const latest = (await fetchIndexCursor(chain)) ?? cursor;
  await persistIndexCursor(
    {
      ...latest,
      activityByAddress: { ...latest.activityByAddress, [job.address]: to },
    },
    chain,
  );
  const tip = await kupoTipSlot(cfg);
  const caughtUp = catalogCaughtUp(to, tip);
  if (!caughtUp) {
    await enqueueMarket(chain, job.runId, { address: job.address, kind: "activity", cursor: to }, enqueue);
  }
  const next = await advanceMarketCursor(chain, job.address, "activity", caughtUp ? 1 : to, caughtUp);
  if (next && (caughtUp || next.address !== job.address)) await enqueueMarket(chain, job.runId, next, enqueue);
  return { type: "scan-activity", runId: job.runId, scanned: matches.length, queued: next ? 1 : 0 };
}

async function rollup(job: Extract<IndexerJob, { type: "rollup" }>): Promise<IndexerJobResult> {
  const chain = job.chain;
  const run = await fetchRun(chain);
  if (!sameRun(run, job.runId)) return { type: "rollup", runId: job.runId };
  await bumpRun(job.runId, {}, undefined, chain);
  await writeHome(chain);
  const [home, listings] = await Promise.all([
    fetchHome(),
    countDocs("listings", chain),
  ]);
  return {
    type: "rollup",
    runId: job.runId,
    listings,
    offers: home?.offerCount ?? 0,
    sales: home?.sales.length ?? 0,
  };
}

export type IndexOnceResult = {
  scanned: number;
  listings: number;
  offers: number;
  sales: number;
  assets: number;
  complete: boolean;
};

export async function indexOnce(): Promise<IndexOnceResult> {
  const queue: IndexerJob[] = [{ type: "start" }];
  const totals = { scanned: 0, listings: 0, offers: 0, sales: 0, assets: 0, complete: false };
  const seen = new Set<string>();
  while (queue.length) {
    const job = queue.shift()!;
    const key = JSON.stringify(job);
    if (seen.has(key)) continue;
    seen.add(key);
    const result = await processIndexerJob(job, async (next) => {
      queue.push(next);
    });
    totals.scanned += result.scanned ?? 0;
    totals.listings += result.listings ?? 0;
    totals.offers += result.offers ?? 0;
    totals.sales += result.sales ?? 0;
    totals.assets += result.assets ?? 0;
    if (result.type === "rollup") totals.complete = true;
    if (result.type === "skipped") break;
  }
  const home = await fetchHome();
  return {
    ...totals,
    offers: home?.offerCount ?? totals.offers,
  };
}
