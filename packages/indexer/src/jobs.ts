import { CIP67_LABEL, cip67Label, type Listing, type Offer, type Sale } from "@aggro/types";
import {
  applyCachedMetadata,
  classifySpend,
  listingFromUtxo,
  saleFromListing,
} from "./blockfrost.ts";
import {
  applyAssetCache,
  assetDocComplete,
  collectionStandardFromUnits,
  decodeListingMatch,
  extraPolicyIds,
  identityCount,
  metadataFromKupoDatum,
  policiesFromMatches,
  txUtxosFromMatches,
} from "./catalog-sync.ts";
import { marketWatchAddresses, kupoConfig } from "./config.ts";
import {
  bumpRun,
  countAssetsByPolicy,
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
  persistOffers,
  persistRun,
  persistSales,
  type IndexRun,
  type ListingDoc,
} from "./firebase.ts";
import { buildHomeRollup } from "./home.ts";
import { needsAssetMetadata } from "./metadata.ts";
import {
  fetchMatches,
  fetchSpentMatches,
  kupoPolicyPattern,
  kupoTipSlot,
  matchesToUtxos,
  resolveMatchDatum,
  unitsFromMatches,
  unitFromKupoAssetKey,
  type KupoConfig,
} from "./kupo.ts";
import { SHELL_LISTING_CAP, SHELL_SALE_CAP } from "./shell.ts";

export const INDEXER_TOPIC = "indexer";

/** Vercel cron/queues run the Kupo catalog. False = enabled. */
export const INDEXER_HALTED = false;

export type IndexerJob =
  | { type: "start" }
  | { type: "discover-address"; runId: string; address: string; createdAfter?: number }
  | { type: "refresh-policies"; runId: string; afterPolicyId?: string }
  | { type: "sync-policy"; runId: string; policyId: string; createdAfter?: number }
  | { type: "scan-listings"; runId: string; address: string; createdAfter?: number }
  | { type: "scan-sales"; runId: string; address: string }
  | { type: "rollup"; runId: string };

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

export function parseIndexerJob(input: unknown): IndexerJob | null {
  if (!input || typeof input !== "object") return null;
  const row = input as {
    type?: unknown;
    runId?: unknown;
    address?: unknown;
    policyId?: unknown;
    afterPolicyId?: unknown;
    createdAfter?: unknown;
    page?: unknown;
  };
  if (row.type === "start") return { type: "start" };
  if (typeof row.runId !== "string" || !row.runId) return null;
  if (row.type === "refresh-policies") {
    return {
      type: "refresh-policies",
      runId: row.runId,
      ...(typeof row.afterPolicyId === "string" ? { afterPolicyId: row.afterPolicyId } : {}),
    };
  }
  if (row.type === "rollup") return { type: "rollup", runId: row.runId };
  if (row.type === "sync-policy" && typeof row.policyId === "string" && row.policyId) {
    return {
      type: "sync-policy",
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
      runId: row.runId,
      address: row.address,
      ...(createdAfter != null ? { createdAfter } : {}),
    };
  }
  if (row.type === "scan-listings") {
    return {
      type: "scan-listings",
      runId: row.runId,
      address: row.address,
      ...(createdAfter != null ? { createdAfter } : {}),
    };
  }
  if (row.type === "scan-sales") return { type: "scan-sales", runId: row.runId, address: row.address };
  if (row.type === "scan-address") {
    return {
      type: "scan-listings",
      runId: row.runId,
      address: row.address,
      ...(createdAfter != null ? { createdAfter } : {}),
    };
  }
  return null;
}

export async function processIndexerJob(job: IndexerJob, enqueue: Enqueue): Promise<IndexerJobResult> {
  if (!firebaseConfigured()) return { type: "skipped" };
  const cfg = kupoConfig();
  if (!cfg) return { type: "skipped" };
  switch (job.type) {
    case "start":
      return startRun(cfg, enqueue);
    case "discover-address":
      return discoverAddress(cfg, job, enqueue);
    case "refresh-policies":
      return refreshPolicies(cfg, job, enqueue);
    case "sync-policy":
      return syncPolicy(cfg, job, enqueue);
    case "scan-listings":
      return scanListings(cfg, job, enqueue);
    case "scan-sales":
      return scanSales(cfg, job, enqueue);
    case "rollup":
      return rollup(job);
  }
}

async function startRun(_cfg: KupoConfig, enqueue: Enqueue): Promise<IndexerJobResult> {
  const current = await fetchRun();
  if (current && current.phase !== "done" && Date.now() - current.updatedAt < LIVE_MS) {
    return { type: "start", runId: current.runId, queued: 0 };
  }
  const addresses = marketWatchAddresses();
  const runId = current && current.phase !== "done" ? current.runId : `${Date.now()}`;
  const now = Date.now();
  const run: IndexRun = {
    runId,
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
      { type: "discover-address", runId, address, createdAfter: 1 },
      { idempotencyKey: `disc:${runId}:${address}:1` },
    );
  }
  return { type: "start", runId, queued: addresses.length };
}

async function maybeRefresh(runId: string, enqueue: Enqueue): Promise<void> {
  const pending = await finishCatalogItem(runId);
  if (pending !== 0) return;
  await enqueue({ type: "refresh-policies", runId }, { idempotencyKey: `refresh:${runId}` });
}

async function beginListings(runId: string, enqueue: Enqueue): Promise<void> {
  const addresses = marketWatchAddresses();
  const current = await fetchRun();
  if (current && current.runId === runId) {
    await persistRun({
      ...current,
      phase: "listings",
      listingPending: addresses.length,
      catalogPending: 0,
      updatedAt: Date.now(),
    });
  }
  for (const address of addresses) {
    await enqueue(
      { type: "scan-listings", runId, address, createdAfter: 1 },
      { idempotencyKey: `list:${runId}:${address}:1` },
    );
  }
}

async function maybeListings(runId: string, enqueue: Enqueue): Promise<void> {
  const pending = await finishCatalogItem(runId);
  if (pending !== 0) return;
  await beginListings(runId, enqueue);
}

async function maybeSales(runId: string, enqueue: Enqueue): Promise<void> {
  const pending = await finishScanAddress(runId);
  if (pending !== 0) return;
  const addresses = marketWatchAddresses();
  const current = await fetchRun();
  if (current && current.runId === runId) {
    await persistRun({
      ...current,
      phase: "sales",
      salesPending: addresses.length,
      updatedAt: Date.now(),
    });
  }
  for (const address of addresses) {
    await enqueue(
      { type: "scan-sales", runId, address },
      { idempotencyKey: `sale:${runId}:${address}` },
    );
  }
}

async function maybeRollup(runId: string, enqueue: Enqueue): Promise<void> {
  const pending = await finishSalesAddress(runId);
  if (pending !== 0) return;
  await enqueue({ type: "rollup", runId }, { idempotencyKey: `rollup:${runId}` });
}

async function discoverAddress(
  cfg: KupoConfig,
  job: Extract<IndexerJob, { type: "discover-address" }>,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  const run = await fetchRun();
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
  await ensureCollections(policies.map((policyId) => ({ policyId })));
  await bumpRun(job.runId, { scanned: matches.length });
  const tip = await kupoTipSlot(cfg);
  if (createdBefore < tip) {
    await enqueue(
      { type: "discover-address", runId: job.runId, address: job.address, createdAfter: createdBefore },
      { idempotencyKey: `disc:${job.runId}:${job.address}:${createdBefore}` },
    );
    return { type: "discover-address", runId: job.runId, scanned: matches.length, queued: 1 };
  }
  await maybeRefresh(job.runId, enqueue);
  return { type: "discover-address", runId: job.runId, scanned: matches.length, queued: policies.length };
}

async function refreshPolicies(
  cfg: KupoConfig,
  job: Extract<IndexerJob, { type: "refresh-policies" }>,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  const run = await fetchRun();
  if (!run || run.runId !== job.runId) return { type: "refresh-policies", runId: job.runId };
  const page = await fetchCollectionPage(job.afterPolicyId, POLICY_PAGE);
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
      { type: "sync-policy", runId: job.runId, policyId: collection.policyId },
      { idempotencyKey: `pol:${job.runId}:${collection.policyId}` },
    );
    queued += 1;
  }
  if (queued) {
    const current = await fetchRun();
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
      { type: "refresh-policies", runId: job.runId, afterPolicyId },
      { idempotencyKey: `refresh:${job.runId}:${afterPolicyId}` },
    );
    return { type: "refresh-policies", runId: job.runId, queued };
  }
  const current = await fetchRun();
  if ((current?.catalogPending ?? 0) === 0) await beginListings(job.runId, enqueue);
  return { type: "refresh-policies", runId: job.runId, queued };
}

async function syncPolicy(
  cfg: KupoConfig,
  job: Extract<IndexerJob, { type: "sync-policy" }>,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  const run = await fetchRun();
  if (!run || run.runId !== job.runId) return { type: "sync-policy", runId: job.runId };
  const existing = await fetchCollection(job.policyId);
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
    await persistCollectionDerived(job.policyId, { assetsComplete: true, catalogEtag: page.etag });
    await maybeListings(job.runId, enqueue);
    return { type: "sync-policy", runId: job.runId, assets: 0 };
  }
  const units = unitsFromMatches(page.matches, job.policyId);
  const metas = await fetchAssetMetas(units);
  const pendingUnits = units.filter((unit) => !metas.get(unit)?.complete);
  const cache = new Map<string, string | null>();
  let written = 0;
  for (const unit of pendingUnits.slice(0, ASSET_SLICE)) {
    const match =
      page.matches.find((row) =>
        Object.keys(row.value.assets ?? {}).some(
          (key) => unitFromKupoAssetKey(key).toLowerCase() === unit,
        ),
      ) ?? page.matches[0];
    const datum = match ? await resolveMatchDatum(cfg, match, cache) : null;
    const meta = metadataFromKupoDatum(datum);
    const sibling = await cip68SiblingMeta(unit, page.matches, cache, cfg);
    const merged = { ...meta, ...sibling };
    await persistAssetMeta(unit, {
      ...merged,
      policyId: job.policyId,
      assetName: unit.slice(56),
      complete: assetDocComplete(merged),
      createdAtSlot: match?.created_at?.slot_no,
    });
    written += 1;
  }
  if (pendingUnits.length > ASSET_SLICE) {
    await enqueue(
      { type: "sync-policy", runId: job.runId, policyId: job.policyId, createdAfter },
      { idempotencyKey: `pol:${job.runId}:${job.policyId}:${createdAfter}:${pendingUnits[ASSET_SLICE]}` },
    );
    await bumpRun(job.runId, { assets: written });
    return { type: "sync-policy", runId: job.runId, assets: written, queued: 1 };
  }
  const tip = await kupoTipSlot(cfg);
  if (page.matches.length && createdAfter + SLOT_WINDOW < tip) {
    await persistCollectionDerived(job.policyId, { catalogCursorSlot: createdBefore, catalogEtag: page.etag });
    await enqueue(
      { type: "sync-policy", runId: job.runId, policyId: job.policyId, createdAfter: createdBefore },
      { idempotencyKey: `pol:${job.runId}:${job.policyId}:${createdBefore}` },
    );
    await bumpRun(job.runId, { assets: written });
    return { type: "sync-policy", runId: job.runId, assets: written, queued: 1 };
  }
  const onChain = await countAssetsByPolicy(job.policyId);
  const storedUnits = units.length ? units : [];
  await persistCollectionDerived(job.policyId, {
    assetsComplete: true,
    catalogEtag: page.etag,
    catalogCursorSlot: 0,
    onChainAssetCount: onChain || storedUnits.length,
    assetCount: identityCount(storedUnits.length ? storedUnits : [`${job.policyId}`]),
    metadataStandard: collectionStandardFromUnits(storedUnits),
  });
  await bumpRun(job.runId, { assets: written });
  await maybeListings(job.runId, enqueue);
  return { type: "sync-policy", runId: job.runId, assets: written };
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

async function persistDecoded(runId: string, listings: Listing[], offers: Offer[]): Promise<void> {
  const metas = await fetchAssetMetas(listings.map((listing) => listing.asset.unit));
  const previous = await fetchListingDocs(listings.map((listing) => listing.id));
  const docs: ListingDoc[] = listings.map((listing) => {
    const prev = previous.get(listing.id);
    const cached = metas.get(listing.asset.unit.toLowerCase());
    const merged = applyCachedMetadata(listing, prev, cached);
    const withTime = {
      ...merged,
      listedAt: prev?.listedAt ?? merged.listedAt ?? new Date().toISOString(),
    };
    return listingDocFrom(withTime, runId, needsAssetMetadata(withTime) && !cached);
  });
  await persistListings(docs);
  await persistOffers(offers, runId);
  const stubs = [
    ...listings.map((listing) => ({ policyId: listing.collectionPolicyId, listing })),
    ...offers.map((offer) => ({ policyId: offer.policyId })),
  ];
  for (let i = 0; i < stubs.length; i += 80) {
    await ensureCollections(stubs.slice(i, i + 80));
  }
  const seen = new Set<string>();
  for (const listing of listings) {
    if (seen.has(listing.collectionPolicyId)) continue;
    seen.add(listing.collectionPolicyId);
    const floor = await fetchFloorListing(listing.collectionPolicyId);
    if (floor) {
      await persistCollectionDerived(listing.collectionPolicyId, {
        floorLovelace: floor.priceLovelace,
      });
    }
  }
}

async function writeHome(): Promise<void> {
  const [listingCount, offerCount, collectionBidCount, listings, offers, sales, collections] =
    await Promise.all([
      countDocs("listings"),
      countDocs("offers"),
      countCollectionBids(),
      fetchRecentListings(SHELL_LISTING_CAP),
      fetchRecentOffers(SHELL_LISTING_CAP),
      fetchRecentSales(SHELL_SALE_CAP),
      fetchCollections(),
    ]);
  await persistHome(
    buildHomeRollup({
      listings,
      offers,
      sales,
      collections,
      listingCount,
      offerCount,
      collectionBidCount,
    }),
  );
}

async function scanListings(
  cfg: KupoConfig,
  job: Extract<IndexerJob, { type: "scan-listings" }>,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  const run = await fetchRun();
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
    if (decoded.listing) listings.push(decoded.listing);
    if (decoded.offer?.policyId) offers.push(decoded.offer);
  }
  const metas = await fetchAssetMetas(listings.map((listing) => listing.asset.unit));
  const withMeta = listings.map((listing) =>
    applyAssetCache(listing, metas.get(listing.asset.unit.toLowerCase())),
  );
  await persistDecoded(job.runId, withMeta, offers);
  await bumpRun(job.runId, {
    scanned: matches.length,
    listings: listings.length,
    offers: offers.length,
  });
  if (listings.length || offers.length) await writeHome();
  const tip = await kupoTipSlot(cfg);
  if (createdBefore < tip) {
    await enqueue(
      { type: "scan-listings", runId: job.runId, address: job.address, createdAfter: createdBefore },
      { idempotencyKey: `list:${job.runId}:${job.address}:${createdBefore}` },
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
  await maybeSales(job.runId, enqueue);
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
  const run = await fetchRun();
  if (!run || run.runId !== job.runId) return { type: "scan-sales", runId: job.runId };
  const cursor = (await fetchIndexCursor()) ?? emptyIndexCursor();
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
    sales.push(saleFromListing(decoded.listing, spendTx, soldAt));
  }
  if (sales.length) {
    await persistSales(sales);
    for (const sale of sales) {
      const existing = await fetchCollection(sale.collectionPolicyId);
      const current = BigInt(existing?.volumeLovelace ?? "0");
      await persistCollectionDerived(sale.collectionPolicyId, {
        volumeLovelace: (current + BigInt(sale.priceLovelace)).toString(),
      });
    }
    await ensureCollections(sales.map((sale) => ({ policyId: sale.collectionPolicyId, sale })));
  }
  const staleOffers = await fetchOffersWithOtherRunId(job.runId, 400);
  if (staleOffers.length) await deleteOffers(staleOffers.map((offer) => offer.id));
  const vanished = await fetchListingsWithOtherRunId(job.runId, 400);
  if (vanished.length) await deleteListings(vanished.map((listing) => listing.id));
  if (maxSlot) await persistIndexCursor({ ...cursor, salesSlot: maxSlot });
  await bumpRun(job.runId, { sales: sales.length, scanned: spent.length });
  await maybeRollup(job.runId, enqueue);
  return { type: "scan-sales", runId: job.runId, sales: sales.length, scanned: spent.length };
}

async function rollup(job: Extract<IndexerJob, { type: "rollup" }>): Promise<IndexerJobResult> {
  const run = await fetchRun();
  if (!run || run.runId !== job.runId) return { type: "rollup", runId: job.runId };
  await bumpRun(job.runId, {}, "rollup");
  await writeHome();
  const home = await fetchHome();
  const current = (await fetchRun()) ?? run;
  await persistRun({ ...current, phase: "done", updatedAt: Date.now() });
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
