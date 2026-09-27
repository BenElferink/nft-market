import { rewriteMediaUrl } from "@aggro/types";
import type { Listing, Offer, Sale } from "@aggro/types";
import {
  applyCachedMetadata,
  bf,
  listingFromUtxo,
  scanHistoricPage,
  scanUtxoPage,
  classifyVanished,
  mapPool,
  type BlockfrostConfig,
} from "./blockfrost.ts";
import { indexerConfig, watchAddresses } from "./config.ts";
import {
  bumpRun,
  countCollectionBids,
  countDocs,
  deleteListings,
  deleteOffers,
  emptyIndexCursor,
  ensureCollections,
  fetchAssetMeta,
  fetchAssetMetas,
  fetchCollection,
  fetchCollections,
  fetchFloorListing,
  fetchHome,
  fetchIndexCursor,
  fetchListingDocs,
  fetchListingsNeedingMeta,
  fetchListingsWithOtherRunId,
  fetchOffersWithOtherRunId,
  fetchRecentListings,
  fetchRecentOffers,
  fetchRecentSales,
  fetchRun,
  finishHistoricAddress,
  finishScanAddress,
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
import { metadataFromAsset, needsAssetMetadata, type BlockfrostAsset } from "./metadata.ts";
import { SHELL_LISTING_CAP, SHELL_SALE_CAP } from "./shell.ts";

export const INDEXER_TOPIC = "indexer";

/** Blockfrost+Queues indexer is off. Do not scan from Vercel. */
export const INDEXER_HALTED = true;

export type IndexerJob =
  | { type: "start" }
  | { type: "scan-address"; runId: string; address: string; page: number }
  | { type: "enrich-meta"; runId: string }
  | { type: "historic-address"; runId: string; address: string }
  | { type: "reconcile"; runId: string }
  | { type: "rollup"; runId: string };

export type Enqueue = (job: IndexerJob, opts?: { idempotencyKey?: string }) => Promise<void>;

export type IndexerJobResult = {
  type: IndexerJob["type"] | "skipped";
  runId?: string;
  scanned?: number;
  listings?: number;
  offers?: number;
  sales?: number;
  metaFetched?: number;
  historicTxs?: number;
  queued?: number;
};

const META_CHUNK = 24;
const META_CONCURRENCY = 8;
const VANISH_CHUNK = 10;
const HISTORIC_TXS = 12;
const STALE_RUN_MS = 45 * 60_000;

export function parseIndexerJob(input: unknown): IndexerJob | null {
  if (!input || typeof input !== "object") return null;
  const row = input as { type?: unknown; runId?: unknown; address?: unknown; page?: unknown };
  if (row.type === "start") return { type: "start" };
  if (typeof row.runId !== "string" || !row.runId) return null;
  if (row.type === "enrich-meta") return { type: "enrich-meta", runId: row.runId };
  if (row.type === "reconcile") return { type: "reconcile", runId: row.runId };
  if (row.type === "rollup") return { type: "rollup", runId: row.runId };
  if (typeof row.address !== "string" || !row.address) return null;
  if (row.type === "scan-address") {
    const page = typeof row.page === "number" && row.page > 0 ? row.page : 1;
    return { type: "scan-address", runId: row.runId, address: row.address, page };
  }
  if (row.type === "historic-address") {
    return { type: "historic-address", runId: row.runId, address: row.address };
  }
  return null;
}

function watchSet(cfg: BlockfrostConfig): Set<string> {
  return new Set(watchAddresses(cfg));
}

export async function processIndexerJob(job: IndexerJob, enqueue: Enqueue): Promise<IndexerJobResult> {
  if (INDEXER_HALTED) return { type: "skipped" };
  if (!firebaseConfigured()) return { type: "skipped" };
  const cfg = indexerConfig();
  if (!cfg) return { type: "skipped" };
  switch (job.type) {
    case "start":
      return startRun(cfg, enqueue);
    case "scan-address":
      return scanAddress(cfg, job, enqueue);
    case "enrich-meta":
      return enrichMeta(cfg, job, enqueue);
    case "historic-address":
      return historicAddress(cfg, job, enqueue);
    case "reconcile":
      return reconcile(cfg, job, enqueue);
    case "rollup":
      return rollup(job);
  }
}

async function startRun(cfg: BlockfrostConfig, enqueue: Enqueue): Promise<IndexerJobResult> {
  const current = await fetchRun();
  if (current && current.phase !== "done" && Date.now() - current.startedAt < STALE_RUN_MS) {
    return { type: "start", runId: current.runId, queued: 0 };
  }
  const runId = `${Date.now()}`;
  const addresses = watchAddresses(cfg);
  const now = Date.now();
  const run: IndexRun = {
    runId,
    phase: "scan",
    scanPending: addresses.length,
    historicPending: 0,
    scanned: 0,
    listings: 0,
    offers: 0,
    sales: 0,
    metaFetched: 0,
    historicTxs: 0,
    startedAt: now,
    updatedAt: now,
  };
  await persistRun(run);
  for (const address of addresses) {
    await enqueue(
      { type: "scan-address", runId, address, page: 1 },
      { idempotencyKey: `scan:${runId}:${address}:1` },
    );
  }
  return { type: "start", runId, queued: addresses.length };
}

async function scanAddress(
  cfg: BlockfrostConfig,
  job: Extract<IndexerJob, { type: "scan-address" }>,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  const run = await fetchRun();
  if (!run || run.runId !== job.runId) return { type: "scan-address", runId: job.runId };
  const batch = await scanUtxoPage(cfg, job.address, job.page);
  const listings: Listing[] = [];
  const offers: Offer[] = [];
  const units: string[] = [];
  for (const utxo of batch) {
    const decoded = listingFromUtxo(utxo, job.address, cfg.extraVenueMap);
    if (decoded.listing) {
      listings.push(decoded.listing);
      units.push(decoded.listing.asset.unit);
    }
    if (decoded.offer?.policyId) offers.push(decoded.offer);
  }
  const metas = await fetchAssetMetas(units);
  const previous = await fetchListingDocs(listings.map((listing) => listing.id));
  const docs = listings.map((listing) => {
    const prev = previous.get(listing.id);
    const cached = metas.get(listing.asset.unit.toLowerCase());
    const merged = applyCachedMetadata(listing, prev, cached);
    const withTime = {
      ...merged,
      listedAt: prev?.listedAt ?? merged.listedAt ?? new Date().toISOString(),
    };
    return listingDocFrom(withTime, job.runId, needsAssetMetadata(withTime) && !cached);
  });
  await persistListings(docs);
  await persistOffers(offers, job.runId);
  await ensureCollections([
    ...listings.map((listing) => ({ policyId: listing.collectionPolicyId, listing })),
    ...offers.map((offer) => ({ policyId: offer.policyId })),
  ]);
  await bumpFloors(listings);
  await bumpRun(job.runId, {
    scanned: batch.length,
    listings: listings.length,
    offers: offers.length,
  });
  if (batch.length === 100) {
    await enqueue(
      { type: "scan-address", runId: job.runId, address: job.address, page: job.page + 1 },
      { idempotencyKey: `scan:${job.runId}:${job.address}:${job.page + 1}` },
    );
    return { type: "scan-address", runId: job.runId, scanned: batch.length, listings: listings.length, offers: offers.length };
  }
  const pending = await finishScanAddress(job.runId);
  if (pending === 0) {
    await enqueue({ type: "enrich-meta", runId: job.runId }, { idempotencyKey: `enrich:${job.runId}` });
  }
  return { type: "scan-address", runId: job.runId, scanned: batch.length, listings: listings.length, offers: offers.length };
}

async function bumpFloors(listings: Listing[]): Promise<void> {
  const seen = new Set<string>();
  for (const listing of listings) {
    if (seen.has(listing.collectionPolicyId)) continue;
    seen.add(listing.collectionPolicyId);
    const floor = await fetchFloorListing(listing.collectionPolicyId);
    if (!floor) continue;
    await persistCollectionDerived(listing.collectionPolicyId, {
      floorLovelace: floor.priceLovelace,
      logo: floor.image || undefined,
    });
  }
}

async function enrichMeta(
  cfg: BlockfrostConfig,
  job: Extract<IndexerJob, { type: "enrich-meta" }>,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  const run = await fetchRun();
  if (!run || run.runId !== job.runId) return { type: "enrich-meta", runId: job.runId };
  await bumpRun(job.runId, {}, "enrich");
  const pending = await fetchListingsNeedingMeta(META_CHUNK);
  if (pending.length === 0) {
    const addresses = watchAddresses(cfg);
    const current = await fetchRun();
    if (current && current.runId === job.runId) {
      await persistRun({ ...current, phase: "historic", historicPending: addresses.length, updatedAt: Date.now() });
    }
    for (const address of addresses) {
      await enqueue(
        { type: "historic-address", runId: job.runId, address },
        { idempotencyKey: `hist:${job.runId}:${address}` },
      );
    }
    return { type: "enrich-meta", runId: job.runId, metaFetched: 0, queued: addresses.length };
  }
  let metaFetched = 0;
  const updated: ListingDoc[] = [];
  await mapPool(pending, META_CONCURRENCY, async (listing) => {
    const existing = await fetchAssetMeta(listing.asset.unit);
    let meta = existing;
    if (!meta) {
      const asset = await bf<BlockfrostAsset | Record<string, never>>(cfg, `/assets/${listing.asset.unit}`, {});
      const parsed = metadataFromAsset(asset);
      if (parsed.image) parsed.image = rewriteMediaUrl(parsed.image);
      await persistAssetMeta(listing.asset.unit, parsed);
      meta = { ...parsed, unit: listing.asset.unit, fetchedAt: Date.now() };
      metaFetched += 1;
    }
    const merged = applyCachedMetadata(listing, listing, meta);
    updated.push(listingDocFrom(merged, job.runId, false));
  });
  await persistListings(updated);
  await bumpRun(job.runId, { metaFetched });
  await enqueue({ type: "enrich-meta", runId: job.runId }, { idempotencyKey: `enrich:${job.runId}:${updated[0]?.id ?? "next"}` });
  return { type: "enrich-meta", runId: job.runId, metaFetched };
}

async function historicAddress(
  cfg: BlockfrostConfig,
  job: Extract<IndexerJob, { type: "historic-address" }>,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  const run = await fetchRun();
  if (!run || run.runId !== job.runId) return { type: "historic-address", runId: job.runId };
  const cursor = (await fetchIndexCursor()) ?? emptyIndexCursor();
  const result = await scanHistoricPage(cfg, job.address, watchSet(cfg), cursor, HISTORIC_TXS);
  await persistIndexCursor(cursor);
  if (result.sales.length) {
    await persistSales(result.sales);
    await addSaleVolume(result.sales);
    await ensureCollections(result.sales.map((sale) => ({ policyId: sale.collectionPolicyId, sale })));
  }
  await bumpRun(job.runId, { historicTxs: result.txs, sales: result.sales.length });
  if (result.more) {
    await enqueue(
      { type: "historic-address", runId: job.runId, address: job.address },
      { idempotencyKey: `hist:${job.runId}:${job.address}:${cursor.addressTx[job.address]?.page ?? 0}:${cursor.addressTx[job.address]?.lastHash ?? ""}` },
    );
    return { type: "historic-address", runId: job.runId, historicTxs: result.txs, sales: result.sales.length };
  }
  const pending = await finishHistoricAddress(job.runId);
  if (pending === 0) {
    await enqueue({ type: "reconcile", runId: job.runId }, { idempotencyKey: `reconcile:${job.runId}` });
  }
  return { type: "historic-address", runId: job.runId, historicTxs: result.txs, sales: result.sales.length };
}

async function addSaleVolume(sales: Sale[]): Promise<void> {
  const byPolicy = new Map<string, bigint>();
  for (const sale of sales) {
    byPolicy.set(sale.collectionPolicyId, (byPolicy.get(sale.collectionPolicyId) ?? 0n) + BigInt(sale.priceLovelace));
  }
  for (const [policyId, add] of byPolicy) {
    const existing = await fetchCollection(policyId);
    const current = BigInt(existing?.volumeLovelace ?? "0");
    await persistCollectionDerived(policyId, { volumeLovelace: (current + add).toString() });
  }
}

async function reconcile(
  cfg: BlockfrostConfig,
  job: Extract<IndexerJob, { type: "reconcile" }>,
  enqueue: Enqueue,
): Promise<IndexerJobResult> {
  const run = await fetchRun();
  if (!run || run.runId !== job.runId) return { type: "reconcile", runId: job.runId };
  await bumpRun(job.runId, {}, "reconcile");
  const staleOffers = await fetchOffersWithOtherRunId(job.runId, 400);
  if (staleOffers.length) await deleteOffers(staleOffers.map((offer) => offer.id));
  const vanished = await fetchListingsWithOtherRunId(job.runId, VANISH_CHUNK);
  if (vanished.length === 0) {
    await enqueue({ type: "rollup", runId: job.runId }, { idempotencyKey: `rollup:${job.runId}` });
    return { type: "reconcile", runId: job.runId, listings: 0 };
  }
  const watch = watchSet(cfg);
  const sales: Sale[] = [];
  const gone: string[] = [];
  const policies = new Set<string>();
  for (const listing of vanished) {
    try {
      const sale = await classifyVanished(cfg, listing, watch);
      if (sale) sales.push(sale);
      gone.push(listing.id);
      policies.add(listing.collectionPolicyId);
    } catch {
      // Leave the listing for a later slice / retry.
    }
  }
  if (gone.length) await deleteListings(gone);
  if (sales.length) {
    await persistSales(sales);
    await addSaleVolume(sales);
  }
  for (const policyId of policies) {
    const floor = await fetchFloorListing(policyId);
    await persistCollectionDerived(policyId, { floorLovelace: floor?.priceLovelace ?? "" });
  }
  await bumpRun(job.runId, { sales: sales.length, historicTxs: gone.length });
  await enqueue(
    { type: "reconcile", runId: job.runId },
    { idempotencyKey: `reconcile:${job.runId}:${gone[0] ?? "next"}` },
  );
  return { type: "reconcile", runId: job.runId, listings: gone.length, sales: sales.length };
}

async function rollup(job: Extract<IndexerJob, { type: "rollup" }>): Promise<IndexerJobResult> {
  const run = await fetchRun();
  if (!run || run.runId !== job.runId) return { type: "rollup", runId: job.runId };
  await bumpRun(job.runId, {}, "rollup");
  const [listingCount, offerCount, collectionBidCount, listings, offers, sales, collections] = await Promise.all([
    countDocs("listings"),
    countDocs("offers"),
    countCollectionBids(),
    fetchRecentListings(SHELL_LISTING_CAP),
    fetchRecentOffers(SHELL_LISTING_CAP),
    fetchRecentSales(SHELL_SALE_CAP),
    fetchCollections(),
  ]);
  const home = buildHomeRollup({
    listings,
    offers,
    sales,
    collections,
    listingCount,
    offerCount,
    collectionBidCount,
  });
  await persistHome(home);
  const current = (await fetchRun()) ?? run;
  await persistRun({ ...current, phase: "done", updatedAt: Date.now() });
  return {
    type: "rollup",
    runId: job.runId,
    listings: listingCount,
    offers: offerCount,
    sales: sales.length,
  };
}

export type IndexOnceResult = {
  scanned: number;
  listings: number;
  offers: number;
  sales: number;
  metaFetched: number;
  historicTxs: number;
  complete: boolean;
};

/** Drain the halted Blockfrost job handlers in-process. Prefer `indexFromKupo`. */
export async function indexOnce(): Promise<IndexOnceResult> {
  const queue: IndexerJob[] = [{ type: "start" }];
  const totals = {
    scanned: 0,
    listings: 0,
    offers: 0,
    sales: 0,
    metaFetched: 0,
    historicTxs: 0,
    complete: false,
  };
  while (queue.length) {
    const job = queue.shift()!;
    const result = await processIndexerJob(job, async (next) => {
      queue.push(next);
    });
    totals.scanned += result.scanned ?? 0;
    totals.listings += result.listings ?? 0;
    totals.offers += result.offers ?? 0;
    totals.sales += result.sales ?? 0;
    totals.metaFetched += result.metaFetched ?? 0;
    totals.historicTxs += result.historicTxs ?? 0;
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
