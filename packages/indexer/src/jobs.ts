import { readAppNetwork } from "@aggro/tx";
import { CIP67_LABEL, cip67Label, type ChainId, type Listing, type MarketEvent, type Offer, type Sale } from "@aggro/types";
import { DEFAULT_CHAIN, parseChainParam, resolveChain, splitCardanoUnit } from "@aggro/types";
import { chainIndexerReady, readyIndexerChains } from "./chain-index.ts";
import {
  applyCachedMetadata,
  classifySpend,
  listingFromUtxo,
  saleFromListing,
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
import { marketWatchAddresses, kupoConfig } from "./config.ts";
import { derivedCollectionTitle, namesForCollectionTitle } from "./collections.ts";
import {
  bumpRun,
  countCollectionBids,
  countDocs,
  deleteListings,
  deleteOffers,
  emptyIndexCursor,
  ensureCollections,
  finishScanAddress,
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
  fetchRun,
  finishCatalogItem,
  finishSalesAddress,
  firebaseConfigured,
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
  type IndexRun,
  type ListingDoc,
} from "./firebase.ts";
import { buildHomeRollup } from "./home.ts";
import { fetchKoiosMetadata, fetchPolicyLocks } from "./koios.ts";
import { needsAssetMetadata } from "./metadata.ts";
import { preferMetadata } from "./tx-metadata.ts";
import {
  fetchMatches,
  fetchSpentMatches,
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

export const INDEXER_TOPIC = "indexer";

/** Vercel cron/queues run the Kupo catalog. False = enabled. */
export const INDEXER_HALTED = false;

export type IndexerJob =
  | { type: "start"; chain?: ChainId }
  | { type: "discover-address"; chain: ChainId; runId: string; address: string; createdAfter?: number }
  | { type: "refresh-policies"; chain: ChainId; runId: string; afterPolicyId?: string }
  | { type: "sync-policy"; chain: ChainId; runId: string; policyId: string; createdAfter?: number }
  | { type: "scan-listings"; chain: ChainId; runId: string; address: string; createdAfter?: number }
  | { type: "scan-sales"; chain: ChainId; runId: string; address: string }
  | { type: "scan-activity"; chain: ChainId; runId: string; address: string; spentAfter?: number }
  | { type: "rollup"; chain: ChainId; runId: string };

export type Enqueue = (job: IndexerJob, opts?: { idempotencyKey?: string }) => Promise<void>;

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

const LIVE_MS = 15 * 60_000;
const POLICY_PAGE = 12;
const ASSET_SLICE = 40;
const SLOT_WINDOW = 30_000_000;
const MARKET_SLOT_WINDOW = 5_000_000;

function optionalSlot(value: unknown): number | undefined {
  return typeof value === "number" && Number.isFinite(value) && value > 0 ? value : undefined;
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
  };
  if (row.type === "start") {
    const chain = parseChainParam(typeof row.chain === "string" ? row.chain : undefined);
    return chain ? { type: "start", chain } : { type: "start" };
  }
  if (typeof row.runId !== "string" || !row.runId) return null;
  const chain = parseJobChain(row);
  if (row.type === "refresh-policies") {
    return {
      type: "refresh-policies",
      chain,
      runId: row.runId,
      ...(typeof row.afterPolicyId === "string" ? { afterPolicyId: row.afterPolicyId } : {}),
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
  if (row.type === "scan-sales") return { type: "scan-sales", chain, runId: row.runId, address: row.address };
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
  if (chain === "cardano" && !cfg) return { type: "skipped" };
  switch (job.type) {
    case "discover-address":
      return discoverAddress(cfg!, job, enqueue);
    case "refresh-policies":
      return refreshPolicies(cfg!, job, enqueue);
    case "sync-policy":
      return syncPolicy(cfg!, job, enqueue);
    case "scan-listings":
      return scanListings(cfg!, job, enqueue);
    case "scan-sales":
      return scanSales(cfg!, job, enqueue);
    case "scan-activity":
      return scanActivity(cfg!, job, enqueue);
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
  const current = await fetchRun(chain);
  if (current && current.phase !== "done" && Date.now() - current.updatedAt < LIVE_MS) {
    return { type: "start", runId: current.runId, queued: 0 };
  }
  const addresses = chain === "cardano" ? marketWatchAddresses() : [];
  if (!addresses.length) return { type: "start", queued: 0 };
  const runId = current && current.phase !== "done" ? current.runId : `${chain}-${Date.now()}`;
  const now = Date.now();
  const run: IndexRun = {
    runId,
    chain,
    phase: "catalog",
    catalogPending: addresses.length,
    listingPending: 0,
    salesPending: 0,
    scanned: current?.scanned ?? 0,
    listings: current?.listings ?? 0,
    offers: current?.offers ?? 0,
    sales: current?.sales ?? 0,
    assets: current?.assets ?? 0,
    startedAt: current?.startedAt ?? now,
    updatedAt: now,
  };
  await persistRun(run);
  for (const address of addresses) {
    await enqueue(
      { type: "discover-address", chain, runId, address, createdAfter: 1 },
      { idempotencyKey: `disc:${chain}:${runId}:${address}:1` },
    );
  }
  return { type: "start", runId, queued: addresses.length };
}

async function maybeRefresh(runId: string, chain: ChainId, enqueue: Enqueue): Promise<void> {
  const pending = await finishCatalogItem(runId, chain);
  if (pending !== 0) return;
  await enqueue({ type: "refresh-policies", chain, runId }, { idempotencyKey: `refresh:${chain}:${runId}` });
}

async function beginListings(runId: string, chain: ChainId, enqueue: Enqueue): Promise<void> {
  const addresses = chain === "cardano" ? marketWatchAddresses() : [];
  const current = await fetchRun(chain);
  if (current && current.runId === runId) {
    await persistRun({
      ...current,
      chain,
      phase: "listings",
      listingPending: addresses.length,
      catalogPending: 0,
      updatedAt: Date.now(),
    });
  }
  for (const address of addresses) {
    await enqueue(
      { type: "scan-listings", chain, runId, address, createdAfter: 1 },
      { idempotencyKey: `list:${chain}:${runId}:${address}:1` },
    );
  }
}

async function maybeListings(runId: string, chain: ChainId, enqueue: Enqueue): Promise<void> {
  const pending = await finishCatalogItem(runId, chain);
  if (pending !== 0) return;
  await beginListings(runId, chain, enqueue);
}

async function maybeSales(runId: string, chain: ChainId, enqueue: Enqueue): Promise<void> {
  const pending = await finishScanAddress(runId, chain);
  if (pending !== 0) return;
  const addresses = chain === "cardano" ? marketWatchAddresses() : [];
  const current = await fetchRun(chain);
  if (current && current.runId === runId) {
    await persistRun({
      ...current,
      chain,
      phase: "sales",
      salesPending: addresses.length,
      updatedAt: Date.now(),
    });
  }
  for (const address of addresses) {
    await enqueue(
      { type: "scan-sales", chain, runId, address },
      { idempotencyKey: `sale:${chain}:${runId}:${address}` },
    );
    await enqueue(
      { type: "scan-activity", chain, runId, address },
      { idempotencyKey: `act:${chain}:${runId}:${address}` },
    );
  }
}

async function maybeRollup(runId: string, chain: ChainId, enqueue: Enqueue): Promise<void> {
  const pending = await finishSalesAddress(runId, chain);
  if (pending !== 0) return;
  await enqueue({ type: "rollup", chain, runId }, { idempotencyKey: `rollup:${chain}:${runId}` });
}

async function discoverAddress(
  cfg: KupoConfig,
  job: Extract<IndexerJob, { type: "discover-address" }>,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  const chain = job.chain;
  const run = await fetchRun(chain);
  if (!run || run.runId !== job.runId) return { type: "discover-address", runId: job.runId };
  const createdAfter = job.createdAfter ?? 1;
  const createdBefore = createdAfter + MARKET_SLOT_WINDOW;
  const page = await fetchMatches(cfg, job.address, {
    unspent: true,
    createdAfter,
    createdBefore,
  });
  const matches = page.matches;
  const policies = [...new Set([...policiesFromMatches(matches), ...extraPolicyIds()])];
  await ensureCollections(policies.map((policyId) => ({ policyId, chain })));
  await bumpRun(job.runId, { scanned: matches.length }, undefined, chain);
  const tip = await kupoTipSlot(cfg);
  if (createdBefore < tip) {
    await enqueue(
      { type: "discover-address", chain, runId: job.runId, address: job.address, createdAfter: createdBefore },
      { idempotencyKey: `disc:${chain}:${job.runId}:${job.address}:${createdBefore}` },
    );
    return { type: "discover-address", runId: job.runId, scanned: matches.length, queued: 1 };
  }
  await maybeRefresh(job.runId, chain, enqueue);
  return { type: "discover-address", runId: job.runId, scanned: matches.length, queued: policies.length };
}

async function refreshPolicies(
  cfg: KupoConfig,
  job: Extract<IndexerJob, { type: "refresh-policies" }>,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  const chain = job.chain;
  const run = await fetchRun(chain);
  if (!run || run.runId !== job.runId) return { type: "refresh-policies", runId: job.runId };
  const page = await fetchCollectionPage(job.afterPolicyId, POLICY_PAGE, chain);
  let queued = 0;
  for (const collection of page) {
    if (collection.assetsComplete && collection.policyLocked) continue;
    if (collection.assetsComplete && collection.catalogEtag) {
      const probe = await fetchMatches(
        cfg,
        kupoPolicyPattern(collection.policyId),
        { unspent: true },
        collection.catalogEtag,
      );
      if (probe.notModified) continue;
    }
    await enqueue(
      { type: "sync-policy", chain, runId: job.runId, policyId: collection.policyId },
      { idempotencyKey: `pol:${chain}:${job.runId}:${collection.policyId}` },
    );
    queued += 1;
  }
  if (queued) {
    const current = await fetchRun(chain);
    if (current && current.runId === job.runId) {
      await persistRun({
        ...current,
        catalogPending: (current.catalogPending ?? 0) + queued,
        updatedAt: Date.now(),
      });
    }
  }
  if (page.length === POLICY_PAGE) {
    const afterPolicyId = page.at(-1)?.policyId;
    await enqueue(
      { type: "refresh-policies", chain, runId: job.runId, afterPolicyId },
      { idempotencyKey: `refresh:${chain}:${job.runId}:${afterPolicyId}` },
    );
    return { type: "refresh-policies", runId: job.runId, queued };
  }
  const current = await fetchRun(chain);
  if ((current?.catalogPending ?? 0) === 0) await beginListings(job.runId, chain, enqueue);
  return { type: "refresh-policies", runId: job.runId, queued };
}

async function syncPolicy(
  cfg: KupoConfig,
  job: Extract<IndexerJob, { type: "sync-policy" }>,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  const chain = job.chain;
  const run = await fetchRun(chain);
  if (!run || run.runId !== job.runId) return { type: "sync-policy", runId: job.runId };
  const existing = await fetchCollection(job.policyId, chain);
  const createdAfter = job.createdAfter ?? existing?.catalogCursorSlot ?? 0;
  const createdBefore = createdAfter + SLOT_WINDOW;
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
    await persistCollectionDerived(job.policyId, { assetsComplete: true, catalogEtag: page.etag }, chain);
    await maybeListings(job.runId, chain, enqueue);
    return { type: "sync-policy", runId: job.runId, assets: 0 };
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
    const datum = match ? await resolveMatchDatum(cfg, match, cache) : null;
    const meta = metadataFromKupoDatum(datum);
    const sibling = await cip68SiblingMeta(unit, page.matches, cache, cfg);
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
      { type: "sync-policy", chain, runId: job.runId, policyId: job.policyId, createdAfter },
      { idempotencyKey: `pol:${chain}:${job.runId}:${job.policyId}:${createdAfter}:${pendingUnits[ASSET_SLICE]}` },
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
      { type: "sync-policy", chain, runId: job.runId, policyId: job.policyId, createdAfter: createdBefore },
      { idempotencyKey: `pol:${chain}:${job.runId}:${job.policyId}:${createdBefore}` },
    );
    await bumpRun(job.runId, { assets: written }, undefined, chain);
    return { type: "sync-policy", runId: job.runId, assets: written, queued: 1 };
  }
  await refreshStoredCollection(cfg, job.policyId, chain, {
    assetsComplete: true,
    catalogEtag: page.etag,
    catalogCursorSlot: 0,
  }, true);
  await bumpRun(job.runId, { assets: written }, undefined, chain);
  await maybeListings(job.runId, chain, enqueue);
  return { type: "sync-policy", runId: job.runId, assets: written };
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
  await persistCollectionDerived(
    policyId,
    {
      ...extra,
      assetCount: identityCount(units),
      onChainAssetCount: rows.length,
      metadataStandard: collectionStandardFromUnits(units),
      ...(policyLocked != null ? { policyLocked } : {}),
      ...(title ? { title } : {}),
    },
    chain,
  );
}

async function cip68SiblingMeta(
  unit: string,
  matches: KupoMatchLike[],
  cache: Map<string, string | null>,
  cfg: KupoConfig,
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
  const datum = await resolveMatchDatum(cfg, match, cache);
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
      listedAt: prev?.listedAt ?? merged.listedAt ?? new Date().toISOString(),
    };
    return listingDocFrom(withTime, runId, needsAssetMetadata(withTime) && !cached);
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
  const [listingCount, offerCount, collectionBidCount, listings, offers, sales, collections] =
    await Promise.all([
      countDocs("listings", chain),
      countDocs("offers", chain),
      countCollectionBids(chain),
      fetchRecentListings(SHELL_LISTING_CAP, chain),
      fetchRecentOffers(SHELL_LISTING_CAP, chain),
      fetchRecentSales(SHELL_SALE_CAP, chain),
      fetchCollections(),
    ]);
  await persistHome(
    buildHomeRollup({
      listings,
      offers,
      sales,
      collections: collections.filter((row) => resolveChain(row.chain) === chain),
      listingCount,
      offerCount,
      collectionBidCount,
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
    const datum = await resolveMatchDatum(cfg, match, cache);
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
    const datum = await resolveMatchDatum(cfg, match, cache);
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
    const observation = await spendObservation(cfg, txHash, inputs, cache, network);
    if (!observation) continue;
    events.push(...eventsFromSpend(observation));
  }
  const decorated = await decorateEvents(events, chain);
  if (decorated.length) await persistMarketEvents(decorated);
}

async function scanListings(
  cfg: KupoConfig,
  job: Extract<IndexerJob, { type: "scan-listings" }>,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  const chain = job.chain;
  const run = await fetchRun(chain);
  if (!run || run.runId !== job.runId) return { type: "scan-listings", runId: job.runId };
  const createdAfter = job.createdAfter ?? 1;
  const createdBefore = createdAfter + MARKET_SLOT_WINDOW;
  const page = await fetchMatches(cfg, job.address, {
    unspent: true,
    createdAfter,
    createdBefore,
  });
  const matches = page.matches;
  const utxos = await matchesToUtxos(cfg, matches);
  const listings: Listing[] = [];
  const offers: Offer[] = [];
  for (const utxo of utxos) {
    const decoded = listingFromUtxo(utxo, job.address);
    if (decoded.listing) listings.push({ ...decoded.listing, chain });
    if (decoded.offer?.policyId) offers.push({ ...decoded.offer, chain });
  }
  const metas = await fetchAssetMetas(listings.map((listing) => listing.asset.unit), chain);
  const withMeta = listings.map((listing) =>
    applyAssetCache(listing, metas.get(listing.asset.unit.toLowerCase())),
  );
  await persistDecoded(job.runId, chain, withMeta, offers);
  const network = readAppNetwork(process.env.NEXT_PUBLIC_NETWORK);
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
  if (createdBefore < tip) {
    await enqueue(
      { type: "scan-listings", chain, runId: job.runId, address: job.address, createdAfter: createdBefore },
      { idempotencyKey: `list:${chain}:${job.runId}:${job.address}:${createdBefore}` },
    );
    return {
      type: "scan-listings",
      runId: job.runId,
      scanned: matches.length,
      listings: listings.length,
      offers: offers.length,
      queued: 1,
    };
  }
  await maybeSales(job.runId, chain, enqueue);
  return {
    type: "scan-listings",
    runId: job.runId,
    scanned: matches.length,
    listings: listings.length,
    offers: offers.length,
  };
}

async function scanSales(
  cfg: KupoConfig,
  job: Extract<IndexerJob, { type: "scan-sales" }>,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  const chain = job.chain;
  const run = await fetchRun(chain);
  if (!run || run.runId !== job.runId) return { type: "scan-sales", runId: job.runId };
  const cursor = (await fetchIndexCursor(chain)) ?? emptyIndexCursor();
  const spentAfter = cursor.salesSlot;
  const spent = await fetchSpentMatches(cfg, job.address, spentAfter);
  const watch = new Set(marketWatchAddresses());
  const sales: Sale[] = [];
  let maxSlot = spentAfter ?? 0;
  const cache = new Map<string, string | null>();
  for (const match of spent) {
    const slot = match.spent_at?.slot_no ?? 0;
    if (slot > maxSlot) maxSlot = slot;
    const spendTx = match.spent_at?.transaction_id;
    const datum = await resolveMatchDatum(cfg, match, cache);
    const decoded = decodeListingMatch(match, job.address, datum);
    if (!decoded.listing) continue;
    if (!spendTx) continue;
    const outputs = await fetchMatches(cfg, spendTx, {});
    const classified = classifySpend(txUtxosFromMatches(outputs.matches, match), watch, decoded.listing);
    if (classified !== "sale") continue;
    const soldAt = new Date().toISOString();
    sales.push({ ...saleFromListing(decoded.listing, spendTx, soldAt), chain });
  }
  if (sales.length) {
    await persistSales(sales);
    for (const sale of sales) {
      const existing = await fetchCollection(sale.collectionPolicyId, chain);
      const current = BigInt(existing?.volumeLovelace ?? "0");
      await persistCollectionDerived(sale.collectionPolicyId, {
        volumeLovelace: (current + BigInt(sale.priceLovelace)).toString(),
      }, chain);
    }
    await ensureCollections(sales.map((sale) => ({ policyId: sale.collectionPolicyId, chain, sale })));
  }
  await recordSpendActivity(cfg, spent, chain);
  const staleOffers = await fetchOffersWithOtherRunId(job.runId, 400, chain);
  if (staleOffers.length) await deleteOffers(staleOffers.map((offer) => offer.id), chain);
  const vanished = await fetchListingsWithOtherRunId(job.runId, 400, chain);
  if (vanished.length) await deleteListings(vanished.map((listing) => listing.id), chain);
  if (maxSlot) await persistIndexCursor({ ...cursor, salesSlot: maxSlot }, chain);
  await bumpRun(job.runId, { sales: sales.length, scanned: spent.length }, undefined, chain);
  await maybeRollup(job.runId, chain, enqueue);
  return { type: "scan-sales", runId: job.runId, sales: sales.length, scanned: spent.length };
}

async function scanActivity(
  cfg: KupoConfig,
  job: Extract<IndexerJob, { type: "scan-activity" }>,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  const chain = job.chain;
  const run = await fetchRun(chain);
  if (!run || run.runId !== job.runId) return { type: "scan-activity", runId: job.runId };
  const cursor = (await fetchIndexCursor(chain)) ?? emptyIndexCursor();
  const from = job.spentAfter ?? cursor.activityByAddress?.[job.address] ?? 1;
  const to = from + MARKET_SLOT_WINDOW;
  const matches = await fetchSpentWindow(cfg, job.address, from, to);
  await recordSpendActivity(cfg, matches, chain);
  const latest = (await fetchIndexCursor(chain)) ?? cursor;
  await persistIndexCursor(
    {
      ...latest,
      activityByAddress: { ...latest.activityByAddress, [job.address]: to },
    },
    chain,
  );
  const tip = await kupoTipSlot(cfg);
  if (to < tip) {
    await enqueue(
      { type: "scan-activity", chain, runId: job.runId, address: job.address, spentAfter: to },
      { idempotencyKey: `act:${chain}:${job.runId}:${job.address}:${to}` },
    );
    return { type: "scan-activity", runId: job.runId, scanned: matches.length, queued: 1 };
  }
  return { type: "scan-activity", runId: job.runId, scanned: matches.length };
}

async function rollup(job: Extract<IndexerJob, { type: "rollup" }>): Promise<IndexerJobResult> {
  const chain = job.chain;
  const run = await fetchRun(chain);
  if (!run || run.runId !== job.runId) return { type: "rollup", runId: job.runId };
  await bumpRun(job.runId, {}, "rollup", chain);
  await writeHome(chain);
  const home = await fetchHome();
  const current = (await fetchRun(chain)) ?? run;
  await persistRun({ ...current, chain, phase: "done", updatedAt: Date.now() });
  return {
    type: "rollup",
    runId: job.runId,
    listings: home?.listingCount ?? 0,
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
    listings: home?.listingCount ?? totals.listings,
    offers: home?.offerCount ?? totals.offers,
  };
}
