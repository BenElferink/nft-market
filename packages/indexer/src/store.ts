import { readAppNetwork } from "@aggro/tx";
import type { Catalog } from "./seed.ts";
import { emptyCatalog, seedCatalog, withListingMetadata } from "./seed.ts";
import { attachCollectionStats } from "./stats.ts";
import type { ChainId, CollectionRecord, Listing } from "@aggro/types";
import { isCollectionOwnerMedia, latestMintImageFromAssets, resolveChain } from "@aggro/types";
import {
  fetchCollection,
  fetchCollectionCatalog,
  fetchCollections,
  fetchCollectionsByIds,
  fetchHome,
  fetchListingsByPolicy,
  fetchListingsBySeller,
  fetchListingsByStake,
  fetchOffersByPolicy,
  fetchRecentListings,
  fetchRecentOffers,
  fetchSalesByPolicy,
  persistCollection,
  fetchAssetsByPolicy,
  fetchLatestMintImage,
} from "./firebase.ts";
import { mergeDeskListings } from "./catalog-sync.ts";
import { toShellCatalog } from "./shell.ts";
import { sellerStakeOf } from "./stake.ts";

const globalStore = globalThis as typeof globalThis & {
  __aggroCatalog?: Catalog;
  __aggroHydrate?: Promise<void>;
  __aggroShell?: Catalog;
  __aggroShellHydrate?: Promise<void>;
};

/** Demo listings stay on preview. Production / mainnet start empty and overlay chain. */
export function usesSeedCatalog(): boolean {
  if (process.env.VERCEL_ENV === "production") return false;
  return readAppNetwork(process.env.NEXT_PUBLIC_NETWORK) !== "mainnet";
}

function initialCatalog(): Catalog {
  return usesSeedCatalog() ? seedCatalog() : emptyCatalog();
}

export function getCatalog(): Catalog {
  if (!globalStore.__aggroCatalog) {
    globalStore.__aggroCatalog = initialCatalog();
  }
  const catalog = globalStore.__aggroCatalog;
  catalog.sales ??= [];
  if (usesSeedCatalog() && catalog.listings.some((listing) => !listing.traits?.length)) {
    catalog.listings = catalog.listings.map(withListingMetadata);
  }
  attachCollectionStats(catalog);
  return catalog;
}

export function resetCatalog(next: Catalog = initialCatalog()): Catalog {
  globalStore.__aggroCatalog = next;
  globalStore.__aggroHydrate = undefined;
  globalStore.__aggroShell = undefined;
  globalStore.__aggroShellHydrate = undefined;
  return next;
}

function timeoutMs(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

function homeToCatalog(home: NonNullable<Awaited<ReturnType<typeof fetchHome>>>): Catalog {
  return {
    listings: home.listings,
    offers: home.offers,
    collections: home.collections,
    sales: home.sales,
    listingCount: home.listingCount,
    offerCount: home.offerCount,
    collectionBidCount: home.collectionBidCount,
    topSold: home.topSold,
    topCollections: home.topCollections,
  };
}

/** Seed catalog, or the home rollup (never a full 50k listing hydrate). */
export async function loadCatalog(): Promise<Catalog> {
  if (usesSeedCatalog()) {
    const catalog = getCatalog();
    globalStore.__aggroHydrate ??= (async () => {
      try {
        const cms = await Promise.race([
          fetchCollections(),
          timeoutMs(12_000).then(() => {
            throw new Error("firebase cms timeout");
          }),
        ]);
        if (cms.length) {
          for (const record of cms) {
            const idx = catalog.collections.findIndex((c) => c.policyId === record.policyId);
            if (idx >= 0) catalog.collections[idx] = { ...catalog.collections[idx], ...record };
            else catalog.collections.push(record);
          }
        }
      } catch {
        // Seed remains the source of truth when Firebase is down.
      }
    })();
    await globalStore.__aggroHydrate;
    return getCatalog();
  }
  try {
    const home = await Promise.race([
      fetchHome(),
      timeoutMs(12_000).then(() => {
        throw new Error("firebase home timeout");
      }),
    ]);
    if (home) return homeToCatalog(home);
  } catch {
    // Empty production catalog when the rollup is missing.
  }
  return emptyCatalog();
}

/** Capped homepage + chrome. Production reads `index/home` only. */
export async function loadShellCatalog(): Promise<Catalog> {
  if (usesSeedCatalog()) {
    return toShellCatalog(await loadCatalog());
  }
  globalStore.__aggroShellHydrate ??= (async () => {
    try {
      const home = await Promise.race([
        fetchHome(),
        timeoutMs(12_000).then(() => {
          throw new Error("firebase home timeout");
        }),
      ]);
      if (home) {
        globalStore.__aggroShell = homeToCatalog(home);
        return;
      }
    } catch {
      // Empty shell when Firebase is down.
    }
    globalStore.__aggroShell = emptyCatalog();
  })();
  await globalStore.__aggroShellHydrate;
  return globalStore.__aggroShell ?? emptyCatalog();
}

const POLICY_ID = /^[0-9a-f]{56}$/;

function uniquePolicyIds(policyIds: readonly string[]): string[] {
  return [
    ...new Set(policyIds.map((id) => id.trim().toLowerCase()).filter((id) => POLICY_ID.test(id))),
  ];
}

export async function loadCollections(): Promise<CollectionRecord[]> {
  if (usesSeedCatalog()) return (await loadCatalog()).collections;
  try {
    return await fetchCollectionCatalog();
  } catch {
    try {
      return await fetchCollections();
    } catch {
      return [];
    }
  }
}

export async function loadCollectionsByPolicyIds(
  policyIds: readonly string[],
): Promise<CollectionRecord[]> {
  const ids = uniquePolicyIds(policyIds);
  if (ids.length === 0) return [];
  if (usesSeedCatalog()) {
    const want = new Set(ids);
    return (await loadCatalog()).collections.filter((row) => want.has(row.policyId.toLowerCase()));
  }
  try {
    return await fetchCollectionsByIds(ids);
  } catch {
    return [];
  }
}

/** Latest indexed assets shown on a collection desk. Full catalogs stay on `/collections`. */
export const DESK_ASSET_CAP = 400;

export async function loadCollectionDesk(policyId: string, chain?: ChainId): Promise<{
  collection: CollectionRecord | undefined;
  listings: Listing[];
  offers: Catalog["offers"];
  sales: Catalog["sales"];
  latestMintImage: string;
}> {
  const desk = chain ? resolveChain(chain) : undefined;
  const onDesk = (item: { chain?: ChainId }) => !desk || resolveChain(item.chain) === desk;
  if (usesSeedCatalog()) {
    const catalog = await loadCatalog();
    const listings = catalog.listings.filter((item) => item.collectionPolicyId === policyId && onDesk(item));
    const sales = (catalog.sales ?? []).filter((item) => item.collectionPolicyId === policyId && onDesk(item));
    return {
      collection: catalog.collections.find((item) => item.policyId === policyId && onDesk(item)),
      listings,
      offers: catalog.offers.filter((item) => item.policyId === policyId && onDesk(item)),
      sales,
      latestMintImage: latestMintImageFromAssets([
        ...listings.map((item) => ({
          unit: item.asset.unit,
          image: item.image,
          assetName: item.asset.assetName,
        })),
        ...sales.map((item) => ({
          unit: item.asset.unit,
          image: item.image,
          assetName: item.asset.assetName,
        })),
      ]),
    };
  }
  const [collection, listings, offers, sales, assets] = await Promise.all([
    fetchCollection(policyId),
    fetchListingsByPolicy(policyId),
    fetchOffersByPolicy(policyId),
    fetchSalesByPolicy(policyId),
    fetchAssetsByPolicy(policyId, DESK_ASSET_CAP),
  ]);
  return {
    collection: collection && onDesk(collection) ? collection : undefined,
    listings: mergeDeskListings(listings.filter(onDesk), assets),
    offers: offers.filter(onDesk),
    sales: sales.filter(onDesk),
    latestMintImage: latestMintImageFromAssets(assets),
  };
}

/** Latest mint thumbnails for collections that have no owner-set logo or banner. Not persisted. */
export async function loadLatestMintImages(collections: CollectionRecord[]): Promise<Record<string, string>> {
  const needed = [
    ...new Map(
      collections
        .filter((row) => !isCollectionOwnerMedia(row.logo) || !isCollectionOwnerMedia(row.banner))
        .map((row) => [row.policyId, row] as const),
    ).values(),
  ];
  const out: Record<string, string> = {};
  if (needed.length === 0) return out;
  if (usesSeedCatalog()) {
    const catalog = await loadCatalog();
    for (const row of needed) {
      const image = latestMintImageFromAssets([
        ...catalog.listings
          .filter((item) => item.collectionPolicyId === row.policyId)
          .map((item) => ({
            unit: item.asset.unit,
            image: item.image,
            assetName: item.asset.assetName,
          })),
        ...(catalog.sales ?? [])
          .filter((item) => item.collectionPolicyId === row.policyId)
          .map((item) => ({
            unit: item.asset.unit,
            image: item.image,
            assetName: item.asset.assetName,
          })),
      ]);
      if (image) out[row.policyId] = image;
    }
    return out;
  }
  const concurrency = 8;
  for (let i = 0; i < needed.length; i += concurrency) {
    await Promise.all(
      needed.slice(i, i + concurrency).map(async (row) => {
        const image = await fetchLatestMintImage(row.policyId);
        if (image) out[row.policyId] = image;
      }),
    );
  }
  return out;
}

export async function loadLatestMintImage(policyId: string): Promise<string> {
  const id = policyId.trim().toLowerCase();
  if (!POLICY_ID.test(id)) return "";
  const images = await loadLatestMintImages([
    {
      policyId: id,
      title: "",
      description: "",
      logo: "",
      banner: "",
      socials: {},
      ownerAddress: "",
    },
  ]);
  return images[id] ?? "";
}

export async function loadWalletListings(address: string): Promise<Listing[]> {
  if (usesSeedCatalog()) {
    return (await loadCatalog()).listings;
  }
  const [bySeller, byStake] = await Promise.all([
    fetchListingsBySeller(address),
    fetchListingsByStake(sellerStakeOf(address) ?? address),
  ]);
  const map = new Map<string, Listing>();
  for (const listing of [...bySeller, ...byStake]) map.set(listing.id, listing);
  return [...map.values()];
}

export async function loadRecentListings(limit: number): Promise<Listing[]> {
  if (usesSeedCatalog()) {
    const catalog = await loadCatalog();
    return catalog.listings.slice(0, limit);
  }
  return fetchRecentListings(limit);
}

export async function loadRecentOffers(limit: number): Promise<Catalog["offers"]> {
  if (usesSeedCatalog()) {
    return (await loadCatalog()).offers.slice(0, limit);
  }
  return fetchRecentOffers(limit);
}

export function upsertCollection(update: CollectionRecord): CollectionRecord {
  const catalog = getCatalog();
  const idx = catalog.collections.findIndex((c) => c.policyId === update.policyId);
  if (idx >= 0) catalog.collections[idx] = update;
  else catalog.collections.push(update);
  return update;
}

export async function saveCollection(update: CollectionRecord): Promise<CollectionRecord> {
  const saved = await persistCollection(update);
  upsertCollection(saved);
  return saved;
}

export function listingsForPolicy(policyId: string, chain?: ChainId): Listing[] {
  const desk = chain ? resolveChain(chain) : undefined;
  return getCatalog().listings.filter(
    (listing) => listing.collectionPolicyId === policyId && (!desk || resolveChain(listing.chain) === desk),
  );
}

export function collectionByPolicy(policyId: string, chain?: ChainId): CollectionRecord | undefined {
  const desk = chain ? resolveChain(chain) : undefined;
  return getCatalog().collections.find(
    (collection) => collection.policyId === policyId && (!desk || resolveChain(collection.chain) === desk),
  );
}

export async function loadCollectionByPolicy(
  policyId: string,
  chain?: ChainId,
): Promise<CollectionRecord | undefined> {
  const desk = chain ? resolveChain(chain) : undefined;
  if (usesSeedCatalog()) return collectionByPolicy(policyId, chain);
  const record = await fetchCollection(policyId);
  if (!record) return undefined;
  if (desk && resolveChain(record.chain) !== desk) return undefined;
  return record;
}
