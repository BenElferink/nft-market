import { readAppNetwork } from "@aggro/tx";
import type { Catalog } from "./seed.ts";
import { emptyCatalog, seedCatalog, withListingMetadata } from "./seed.ts";
import { attachCollectionStats } from "./stats.ts";
import type { ChainId, CollectionRecord, Listing } from "@aggro/types";
import { resolveChain } from "@aggro/types";
import {
  fetchChainShell,
  fetchChainSnapshot,
  fetchCollections,
  persistChainSnapshot,
  persistCollection,
} from "./firebase.ts";
import { toShellCatalog } from "./shell.ts";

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

function applyChainSnapshot(catalog: Catalog, chain: Partial<Catalog>): void {
  if (usesSeedCatalog()) {
    catalog.listings = mergeListings(catalog.listings, chain.listings).map(withListingMetadata);
    catalog.offers = mergeById(catalog.offers, chain.offers);
    catalog.sales = mergeById(catalog.sales ?? [], chain.sales);
    if (chain.collections?.length) mergeCollections(catalog, chain.collections);
    return;
  }
  catalog.listings = chain.listings ?? [];
  catalog.offers = chain.offers ?? [];
  catalog.sales = chain.sales ?? [];
  if (chain.collections?.length) {
    catalog.collections = [];
    mergeCollections(catalog, chain.collections);
  }
  catalog.listingCount = chain.listingCount ?? catalog.listings.length;
  catalog.offerCount = chain.offerCount ?? catalog.offers.length;
}

async function hydrateFromFirebase(catalog: Catalog): Promise<void> {
  try {
    const [cms, chain] = await Promise.race([
      Promise.all([fetchCollections(), fetchChainSnapshot()]),
      timeoutMs(20_000).then(() => {
        throw new Error("firebase hydrate timeout");
      }),
    ]);
    if (chain) applyChainSnapshot(catalog, chain);
    if (cms.length) mergeCollections(catalog, cms);
  } catch {
    // Chain + in-memory seed remain the source of truth when Firebase is down.
  }
}

function timeoutMs(ms: number): Promise<void> {
  return new Promise((resolve) => setTimeout(resolve, ms));
}

/** Overlay Firebase CMS + last chain snapshot. Chain scans stay on cron (`runIndexer`). */
export async function loadCatalog(): Promise<Catalog> {
  const catalog = getCatalog();
  globalStore.__aggroHydrate ??= hydrateFromFirebase(catalog);
  await globalStore.__aggroHydrate;
  return getCatalog();
}

/** Capped snapshot for the chrome (header, activity drawer, homepage). Avoids 50k-ask JSON. */
export async function loadShellCatalog(): Promise<Catalog> {
  globalStore.__aggroShellHydrate ??= (async () => {
    try {
      const shell = await Promise.race([
        fetchChainShell(),
        timeoutMs(12_000).then(() => {
          throw new Error("firebase shell timeout");
        }),
      ]);
      if (shell && (shell.listings?.length || shell.listingCount || shell.collections?.length || shell.sales?.length)) {
        globalStore.__aggroShell = {
          listings: shell.listings ?? [],
          offers: shell.offers ?? [],
          collections: shell.collections ?? [],
          sales: shell.sales ?? [],
          listingCount: shell.listingCount,
          offerCount: shell.offerCount,
        };
        return;
      }
    } catch {
      // Fall through to the full snapshot, then cap it.
    }
    const full = await loadCatalog();
    globalStore.__aggroShell = toShellCatalog(full);
  })();
  await globalStore.__aggroShellHydrate;
  const shell = globalStore.__aggroShell ?? toShellCatalog(getCatalog());
  attachCollectionStats(shell);
  return shell;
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
  } catch (error) {
    console.error("[indexer] persistChainSnapshot failed", error);
    throw error;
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
