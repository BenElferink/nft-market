import "server-only";
import { cache } from "react";
import { connection } from "next/server";
import { createAPIClient, type ActivityEvent, type Catalog, type operations } from "@aggro/api";
import type { ChainId, CollectionRecord } from "@aggro/types";
import { collectionNeedsMintImage } from "@aggro/types";

const base = process.env.NEXT_PUBLIC_API_URL ?? "https://api.aggro.pro";
const live = createAPIClient(base, { deadlineMs: 12_000 });
// Coalesce public shell reads for warm SSR instances. Hard expiry propagates
// outages; Next's stale-on-error revalidation would retain an old feed forever.
function feed<T>(load: () => Promise<T>) {
  let pending: Promise<T> | undefined, expires = 0;
  return () => {
    if (!pending || Date.now() >= expires) {
      expires = Infinity;
      const current = load(); pending = current;
      void current.then(() => { if (pending === current) expires = Date.now() + 5000; }, () => { if (pending === current) pending = undefined; });
    }
    return pending;
  };
}
const feedAPI = { home: feed(() => live.home()), activity: feed(() => live.activity()), listings: feed(() => live.listings()), offers: feed(() => live.offers()) };
const collectionAPI = createAPIClient(base, { deadlineMs: 12_000, next: { revalidate: 30 } });
const mintAPI = createAPIClient(base, { deadlineMs: 5000, next: { revalidate: 120 } });
export const EMPTY_CATALOG: Catalog = { listings: [], offers: [], collections: [], sales: [] };

/** `connection` prevents API reads during builds. React cache shares reads with
 * metadata despite fetch deadlines opting out of Next request memoization. */
export const loadShellCatalog = cache(async (): Promise<Catalog> => {
  await connection();
  try { return await feedAPI.home(); }
  catch { return { ...EMPTY_CATALOG, loadError: "Home catalog could not be loaded." }; }
});
export const loadGlobalActivity = cache(async (): Promise<ActivityEvent[]> => {
  await connection(); try { return await feedAPI.activity(); } catch { return []; }
});
export const loadRecentListings = cache(async (limit = 240) => {
  await connection(); return (await feedAPI.listings()).slice(0, limit);
});
export const loadRecentOffers = cache(async (limit = 240) => {
  await connection(); return (await feedAPI.offers()).slice(0, limit);
});
export const loadCollections = cache(async (limit = 100, options: { afterPolicyId?: string; chain?: ChainId; sort?: "volume" | "floor" | "title"; dir?: "asc" | "desc" } = {}) => {
  await connection(); if (options.chain && options.chain !== "cardano") return [];
  return collectionAPI.collections({ query: { limit, after: options.afterPolicyId, sort: options.sort, dir: options.dir } });
});
export const loadCollectionsByPolicyIds = cache(async (ids: readonly string[], chain?: ChainId) => {
  await connection(); if (chain && chain !== "cardano") return [];
  return (await live.collectionBatch({ body: { policyIds: [...new Set(ids)].slice(0, 240) } })).collections;
});
export const loadCollectionByPolicy = cache(async (policy: string, chain: ChainId = "cardano") => {
  await connection(); if (chain !== "cardano") return undefined;
  const row = await collectionAPI.collection({ path: { chain, policy } });
  return row.nftCount || row.title ? row : undefined;
});
export const loadLatestMintImage = cache(async (policy: string, chain: ChainId = "cardano") => {
  await connection(); if (chain !== "cardano") return "";
  return (await mintAPI.mintImage({ path: { chain, policy } })).image;
});
export async function loadLatestMintImages(collections: CollectionRecord[]): Promise<Record<string, string>> {
  const rows = [...new Map(collections.filter(row => !row.latestMintImage && collectionNeedsMintImage(row)).map(row => [row.policyId, row])).values()];
  const images: Record<string, string> = {};
  // Bound provider fanout while retaining every collection in the requested view.
  for (let start = 0; start < rows.length; start += 8) await Promise.all(rows.slice(start, start + 8).map(async row => {
    try { images[row.policyId] = await loadLatestMintImage(row.policyId, row.chain); } catch { images[row.policyId] = ""; }
  }));
  return images;
}
export const loadCollectionDesk = cache(async (policy: string, chain: ChainId = "cardano", page: operations["collectionDesk"]["parameters"]["query"] = {}) => {
  await connection(); if (chain !== "cardano") return { collection: null, listings: [], offers: [], sales: [], latestMintImage: "", hasMore: false };
  return collectionAPI.collectionDesk({ path: { chain, policy }, query: page });
});
export const loadCollectionActivity = cache(async (policy: string, chain: ChainId = "cardano") => {
  await connection(); if (chain !== "cardano") return []; return collectionAPI.activity({ query: { policy } });
});
export const loadAssetPage = cache(async (unit: string, chain: ChainId = "cardano") => {
  await connection();
  if (chain !== "cardano") return { catalog: EMPTY_CATALOG, resolved: null, story: { events: [], headline: "This chain is not available yet." } };
  try { return await live.asset({ path: { chain, unit } }); }
  catch { return { catalog: { ...EMPTY_CATALOG, loadError: "Asset market could not be loaded." }, resolved: null, story: { events: [], headline: "Asset market is temporarily unavailable." } }; }
});
export const loadAssetActivity = cache(async (unit: string, chain: ChainId = "cardano") => {
  await connection(); if (chain !== "cardano") return []; return live.activity({ query: { unit } });
});
export const loadWalletListings = cache(async (address: string, chain: ChainId = "cardano") => {
  await connection(); if (chain !== "cardano") return []; return live.walletListings({ path: { chain }, query: { address } });
});
