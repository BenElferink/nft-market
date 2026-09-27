import type { Listing, Offer } from "@aggro/types";
import { applyCachedMetadata, listingFromUtxo } from "./blockfrost.ts";
import { marketWatchAddresses, kupoConfig } from "./config.ts";
import {
  bumpRun,
  countCollectionBids,
  countDocs,
  deleteListings,
  deleteOffers,
  ensureCollections,
  fetchAssetMetas,
  fetchCollections,
  fetchFloorListing,
  fetchHome,
  fetchListingDocs,
  fetchListingsWithOtherRunId,
  fetchOffersWithOtherRunId,
  fetchRecentListings,
  fetchRecentOffers,
  fetchRecentSales,
  listingDocFrom,
  persistCollectionDerived,
  persistHome,
  persistListings,
  persistOffers,
  persistRun,
  type IndexRun,
} from "./firebase.ts";
import { buildHomeRollup } from "./home.ts";
import { needsAssetMetadata } from "./metadata.ts";
import { SHELL_LISTING_CAP, SHELL_SALE_CAP } from "./shell.ts";
import { fetchUnspentMatches, matchesToUtxos, kupoHealth, type KupoConfig } from "./kupo.ts";

export type KupoIndexResult = {
  scanned: number;
  listings: number;
  offers: number;
  complete: boolean;
};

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

async function persistDecoded(
  runId: string,
  listings: Listing[],
  offers: Offer[],
): Promise<void> {
  const metas = await fetchAssetMetas(listings.map((listing) => listing.asset.unit));
  const previous = await fetchListingDocs(listings.map((listing) => listing.id));
  const docs = listings.map((listing) => {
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
  await bumpFloors(listings);
}

async function deleteStale(runId: string): Promise<void> {
  for (;;) {
    const stale = await fetchListingsWithOtherRunId(runId, 400);
    if (!stale.length) break;
    await deleteListings(stale.map((listing) => listing.id));
  }
  for (;;) {
    const stale = await fetchOffersWithOtherRunId(runId, 400);
    if (!stale.length) break;
    await deleteOffers(stale.map((offer) => offer.id));
  }
}

async function scanAddress(
  cfg: KupoConfig,
  runId: string,
  address: string,
): Promise<{ scanned: number; listings: number; offers: number }> {
  const matches = await fetchUnspentMatches(cfg, address);
  const utxos = await matchesToUtxos(cfg, matches);
  const listings: Listing[] = [];
  const offers: Offer[] = [];
  for (const utxo of utxos) {
    const decoded = listingFromUtxo(utxo, address);
    if (decoded.listing) listings.push(decoded.listing);
    if (decoded.offer?.policyId) offers.push(decoded.offer);
  }
  await persistDecoded(runId, listings, offers);
  await bumpRun(runId, {
    scanned: matches.length,
    listings: listings.length,
    offers: offers.length,
  });
  return { scanned: matches.length, listings: listings.length, offers: offers.length };
}

export async function indexFromKupo(): Promise<KupoIndexResult> {
  const cfg = kupoConfig();
  if (!cfg) {
    return { scanned: 0, listings: 0, offers: 0, complete: false };
  }
  const healthy = await kupoHealth(cfg);
  if (!healthy) {
    console.warn("[kupo] /health was not 2xx; scanning anyway");
  }
  const addresses = marketWatchAddresses();
  const runId = `${Date.now()}`;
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
  let scanned = 0;
  let listings = 0;
  let offers = 0;
  for (const [i, address] of addresses.entries()) {
    const result = await scanAddress(cfg, runId, address);
    scanned += result.scanned;
    listings += result.listings;
    offers += result.offers;
    console.info(
      `[kupo] ${i + 1}/${addresses.length} ${address.slice(0, 20)}… matches=${result.scanned} listings=${result.listings} offers=${result.offers}`,
    );
    if (result.listings || result.offers) {
      await writeHome();
    }
  }
  await deleteStale(runId);
  await writeHome();
  const current = (await fetchHome()) ?? null;
  await persistRun({
    ...run,
    phase: "done",
    scanned,
    listings: current?.listingCount ?? listings,
    offers: current?.offerCount ?? offers,
    updatedAt: Date.now(),
  });
  return {
    scanned,
    listings: current?.listingCount ?? listings,
    offers: current?.offerCount ?? offers,
    complete: true,
  };
}
