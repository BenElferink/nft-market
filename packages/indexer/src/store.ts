import { blockfrostBaseUrl, blockfrostProjectId, readAppNetwork } from "@aggro/tx";
import type { Catalog } from "./seed.ts";
import { emptyCatalog, seedCatalog, withListingMetadata } from "./seed.ts";
import { attachCollectionStats } from "./stats.ts";
import type { ChainId, CollectionRecord, Listing } from "@aggro/types";
import { resolveChain } from "@aggro/types";
import {
  fetchChainSnapshot,
  fetchCollections,
  persistChainSnapshot,
  persistCollection,
} from "./firebase.ts";

const globalStore = globalThis as typeof globalThis & {
  __aggroCatalog?: Catalog;
  __aggroHydrate?: Promise<void>;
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
  if (catalog.listings.some((listing) => !listing.traits?.length)) {
    catalog.listings = catalog.listings.map(withListingMetadata);
  }
  attachCollectionStats(catalog);
  return catalog;
}

export function resetCatalog(next: Catalog = initialCatalog()): Catalog {
  globalStore.__aggroCatalog = next;
  globalStore.__aggroHydrate = undefined;
  return next;
}

function mergeCollections(catalog: Catalog, incoming: CollectionRecord[]): void {
  for (const record of incoming) {
    const idx = catalog.collections.findIndex((c) => c.policyId === record.policyId);
    if (idx >= 0) catalog.collections[idx] = { ...catalog.collections[idx], ...record };
    else catalog.collections.push(record);
  }
}

function mergeById<T extends { id: string }>(current: T[], incoming: T[] | undefined): T[] {
  if (!incoming?.length) return current;
  const map = new Map(current.map((item) => [item.id, item]));
  for (const item of incoming) map.set(item.id, item);
  return [...map.values()];
}

function mergeListings(current: Listing[], incoming: Listing[] | undefined): Listing[] {
  if (!incoming?.length) return current;
  const map = new Map(current.map((item) => [item.id, item]));
  for (const item of incoming) {
    const prev = map.get(item.id);
    map.set(item.id, {
      ...(prev ?? item),
      ...item,
      image: item.image || prev?.image || "",
      files: item.files?.length ? item.files : prev?.files,
      listedAt: item.listedAt ?? prev?.listedAt,
    });
  }
  return [...map.values()];
}

async function hydrateFromFirebase(catalog: Catalog): Promise<void> {
  try {
    const [cms, chain] = await Promise.all([fetchCollections(), fetchChainSnapshot()]);
    if (cms.length) mergeCollections(catalog, cms);
    if (!chain) return;
    if (usesSeedCatalog()) {
      catalog.listings = mergeListings(catalog.listings, chain.listings).map(withListingMetadata);
      catalog.offers = mergeById(catalog.offers, chain.offers);
      catalog.sales = mergeById(catalog.sales ?? [], chain.sales);
      return;
    }
    catalog.listings = (chain.listings ?? []).map(withListingMetadata);
    catalog.offers = chain.offers ?? [];
    catalog.sales = chain.sales ?? [];
  } catch {
    // Chain + in-memory seed remain the source of truth when Firebase is down.
  }
}

/** Seed, then overlay Firebase CMS and the last chain snapshot if configured. */
export async function loadCatalog(): Promise<Catalog> {
  const catalog = getCatalog();
  globalStore.__aggroHydrate ??= (async () => {
    await hydrateFromFirebase(catalog);
    if (usesSeedCatalog() || catalog.listings.length) return;
    const network = readAppNetwork(process.env.NEXT_PUBLIC_NETWORK);
    const projectId = blockfrostProjectId(network);
    if (!projectId) return;
    const { aggroWatchAddresses } = await import("@aggro/tx/scripts");
    const { indexOnce } = await import("./blockfrost.ts");
    await indexOnce({
      projectId,
      baseUrl: blockfrostBaseUrl(network),
      extraAddresses: [
        ...aggroWatchAddresses(network),
        ...(process.env.MARKET_ADDRESSES ?? "")
          .split(",")
          .map((s) => s.trim())
          .filter(Boolean),
      ],
    });
  })();
  await globalStore.__aggroHydrate;
  return getCatalog();
}

export function upsertCollection(update: CollectionRecord): CollectionRecord {
  const catalog = getCatalog();
  const idx = catalog.collections.findIndex((c) => c.policyId === update.policyId);
  if (idx >= 0) catalog.collections[idx] = update;
  else catalog.collections.push(update);
  return update;
}

export async function saveCollection(update: CollectionRecord): Promise<CollectionRecord> {
  const saved = upsertCollection(update);
  try {
    await persistCollection(saved);
  } catch {
    // In-memory write still succeeded.
  }
  return saved;
}

export async function saveChainSnapshot(catalog: Catalog = getCatalog()): Promise<void> {
  try {
    await persistChainSnapshot(catalog);
  } catch {
    // Indexer can still serve this process from memory.
  }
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
