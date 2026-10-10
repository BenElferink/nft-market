import { databaseConfigured } from "./db/pool.ts";
import { readAppNetwork } from "@aggro/tx";
import type { Catalog } from "./seed.ts";
import { emptyCatalog, seedCatalog, withListingMetadata } from "./seed.ts";
import { attachCollectionStats } from "./stats.ts";
import type { ChainId, CollectionRecord, Listing } from "@aggro/types";
import {
  catalogLocalId,
  collectionHasNfts,
  isCardanoPolicyId,
  isCatalogNft,
  collectionNeedsMintImage,
  latestMintImageFromAssets,
  resolveChain,
} from "@aggro/types";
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
  persistCollection,
  fetchAssetsByPolicy,
  fetchLatestMintImage,
} from "./db/index.ts";
import { mergeDeskListings } from "./catalog-sync.ts";
import { toShellCatalog } from "./shell.ts";
import { sellerStakeOf } from "./stake.ts";

const globalStore = globalThis as typeof globalThis & {
  __aggroCatalog?: Catalog;
  __aggroHydrate?: Promise<void>;
  __aggroShell?: Catalog;
  __aggroShellUpdatedAt?: number;
};

/** Demo listings stay on preview. A configured database, production, and mainnet read Postgres. */
export function usesSeedCatalog(): boolean {
  if (databaseConfigured()) return false;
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
  globalStore.__aggroShellUpdatedAt = undefined;
  return next;
}

function timeoutMs(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

function homeToCatalog(home: NonNullable<Awaited<ReturnType<typeof fetchHome>>>): Catalog {
  const sales = [
    ...home.topSold[1],
    ...home.topSold[7],
    ...home.topSold[30],
    ...home.topSold[90],
  ];
  const collections = [
    ...new Map(
      [
        ...home.topCollections[1],
        ...home.topCollections[7],
        ...home.topCollections[30],
        ...home.topCollections[90],
      ].map((row) => [`${row.collection.policyId}:${resolveChain(row.collection.chain)}`, row.collection]),
    ).values(),
  ];
  return {
    listings: [],
    offers: [],
    collections,
    sales,
    offerCount: home.offerCount,
    collectionBidCount: home.collectionBidCount,
    listingCount: home.listingCount ?? 0,
    collectionCount: home.collectionCount ?? collections.length,
    offerTvlLovelace: home.offerTvlLovelace,
    volume24hLovelace: home.volume24hLovelace,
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
            throw new Error("catalog timeout");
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
        // Seed catalog stays in place when Postgres is unset or unreachable.
      }
    })();
    await globalStore.__aggroHydrate;
    return getCatalog();
  }
  try {
    const home = await Promise.race([
      fetchHome(),
      timeoutMs(12_000).then(() => {
        throw new Error("home timeout");
      }),
    ]);
    if (home) return homeToCatalog(home);
  } catch {
    // Empty production catalog when the rollup is missing.
  }
  return emptyCatalog();
}

/** Capped homepage + chrome. Production reads `home_rollups` only. */
export async function loadShellCatalog(): Promise<Catalog> {
  if (usesSeedCatalog()) {
    return toShellCatalog(await loadCatalog());
  }
  try {
    const home = await Promise.race([
      fetchHome(),
      timeoutMs(12_000).then(() => {
        throw new Error("home timeout");
      }),
    ]);
    if (home) {
      if (
        globalStore.__aggroShell &&
        globalStore.__aggroShellUpdatedAt === home.updatedAt
      ) {
        return globalStore.__aggroShell;
      }
      const shell = homeToCatalog(home);
      globalStore.__aggroShell = shell;
      globalStore.__aggroShellUpdatedAt = home.updatedAt;
      return shell;
    }
  } catch {
    // Fall back to the last shell when Postgres is unreachable.
  }
  return globalStore.__aggroShell ?? emptyCatalog();
}

function uniqueCollectionIds(policyIds: readonly string[], chain?: ChainId): string[] {
  const desk = resolveChain(chain);
  return [
    ...new Set(
      policyIds
        .map((id) => catalogLocalId(id))
        .filter((id) => (desk === "cardano" ? isCardanoPolicyId(id) : Boolean(id))),
    ),
  ];
}

export async function loadCollections(limit = 500): Promise<CollectionRecord[]> {
  const rows = await loadCollectionRows(limit);
  return rows.filter(collectionHasNfts);
}

async function loadCollectionRows(limit = 500): Promise<CollectionRecord[]> {
  if (usesSeedCatalog()) return (await loadCatalog()).collections;
  try {
    return await fetchCollectionCatalog(limit);
  } catch {
    try {
      return await fetchCollections(limit);
    } catch {
      return [];
    }
  }
}

export async function loadCollectionsByPolicyIds(
  policyIds: readonly string[],
  chain?: ChainId,
): Promise<CollectionRecord[]> {
  const ids = uniqueCollectionIds(policyIds, chain);
  if (ids.length === 0) return [];
  if (usesSeedCatalog()) {
    const want = new Set(ids);
    const desk = chain ? resolveChain(chain) : undefined;
    return (await loadCatalog()).collections.filter(
      (row) => want.has(row.policyId.toLowerCase()) && (!desk || resolveChain(row.chain) === desk),
    );
  }
  try {
    return await fetchCollectionsByIds(ids, chain);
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
  const [collection, listings, offers, assets] = await Promise.all([
    fetchCollection(policyId, desk),
    fetchListingsByPolicy(policyId, 1_000, desk),
    fetchOffersByPolicy(policyId, 1_000, desk),
    fetchAssetsByPolicy(policyId, DESK_ASSET_CAP, desk),
  ]);
  if (collection && onDesk(collection) && !collectionHasNfts(collection)) {
    return {
      collection: undefined,
      listings: [],
      offers: [],
      sales: [],
      latestMintImage: "",
    };
  }
  const nftListings = listings.filter(onDesk).filter((item) => isCatalogNft(item.asset));
  const nftAssets = assets.filter((row) =>
    isCatalogNft({ quantity: row.quantity, assetName: row.assetName ?? "" }),
  );
  return {
    collection: collection && onDesk(collection) ? collection : undefined,
    listings: mergeDeskListings(nftListings, nftAssets),
    offers: offers.filter(onDesk),
    sales: [],
    latestMintImage: latestMintImageFromAssets(nftAssets),
  };
}

/** Collection title and art for metadata. Does not load the desk. */
export async function loadCollectionHeadline(
  policyId: string,
  chain?: ChainId,
): Promise<{ collection: CollectionRecord | undefined; latestMintImage: string }> {
  if (usesSeedCatalog()) {
    const desk = await loadCollectionDesk(policyId, chain);
    return { collection: desk.collection, latestMintImage: desk.latestMintImage };
  }
  const resolved = chain ? resolveChain(chain) : undefined;
  const collection = await fetchCollection(policyId, resolved);
  if (!collection || (resolved && resolveChain(collection.chain) !== resolved) || !collectionHasNfts(collection)) {
    return { collection: undefined, latestMintImage: "" };
  }
  const latestMintImage = collectionNeedsMintImage(collection)
    ? await loadLatestMintImage(policyId, resolved)
    : "";
  return { collection, latestMintImage };
}

/** Latest mint thumbnails for collections that still have no stored logo or banner. */
export async function loadLatestMintImages(collections: CollectionRecord[]): Promise<Record<string, string>> {
  const needed = [
    ...new Map(
      collections
        .filter((row) => collectionNeedsMintImage(row))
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
        const image = await fetchLatestMintImage(row.policyId, row.chain);
        if (image) out[row.policyId] = image;
      }),
    );
  }
  return out;
}

export async function loadLatestMintImage(policyId: string, chain?: ChainId): Promise<string> {
  const id = catalogLocalId(policyId);
  if (resolveChain(chain) === "cardano" && !isCardanoPolicyId(id)) return "";
  const images = await loadLatestMintImages([
    {
      policyId: id,
      chain: resolveChain(chain),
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
  const stake = sellerStakeOf(address);
  if (usesSeedCatalog()) {
    const listings = (await loadCatalog()).listings;
    return stake ? listings.filter((listing) => sellerStakeOf(listing.seller) === stake) : listings;
  }
  if (stake) {
    return (await fetchListingsByStake(stake)).filter(
      (listing) => isCatalogNft(listing.asset) && sellerStakeOf(listing.seller) === stake,
    );
  }
  const bySeller = await fetchListingsBySeller(address);
  const map = new Map<string, Listing>();
  for (const listing of bySeller) {
    if (isCatalogNft(listing.asset)) map.set(listing.id, listing);
  }
  return [...map.values()];
}

export async function loadRecentListings(limit: number): Promise<Listing[]> {
  if (usesSeedCatalog()) {
    const catalog = await loadCatalog();
    return catalog.listings.slice(0, limit);
  }
  const rows = await fetchRecentListings(limit);
  return rows.filter((listing) => isCatalogNft(listing.asset));
}

export async function loadRecentOffers(limit: number): Promise<Catalog["offers"]> {
  if (usesSeedCatalog()) {
    return (await loadCatalog()).offers.slice(0, limit);
  }
  return fetchRecentOffers(limit);
}

export function upsertCollection(update: CollectionRecord): CollectionRecord {
  const catalog = getCatalog();
  const desk = resolveChain(update.chain);
  const idx = catalog.collections.findIndex(
    (c) => c.policyId === update.policyId && resolveChain(c.chain) === desk,
  );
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
  const record = await fetchCollection(policyId, desk);
  if (!record) return undefined;
  if (desk && resolveChain(record.chain) !== desk) return undefined;
  return record;
}
