import {
  assetPath,
  collectionHasNfts,
  collectionPath,
  isCardanoPolicyId,
  isCatalogNft,
  listingHasAsk,
  type CollectionRecord,
  type Listing,
} from "@aggro/types";
import { DEFAULT_CHAIN } from "@aggro/types";
import { listingStubFromAsset } from "./catalog-sync.ts";
import { catalogAsset } from "./catalog-asset.ts";
import {
  fetchAssetMeta,
  fetchAssetsByUnitPrefix,
  fetchAssetsByName,
  fetchCollection,
  fetchCollectionsByPolicyPrefix,
  fetchCollectionsByTitle,
  fetchListingsByUnit,
} from "./db/index.ts";
import type { Catalog } from "./seed.ts";
import { searchCatalog, type SearchHit } from "./stats.ts";
import { loadCatalog, loadShellCatalog, usesSeedCatalog } from "./store.ts";

const HEX = /^[0-9a-f]+$/;

export function compactHexQuery(query: string): string {
  return query.trim().toLowerCase().replace(/^0x/, "").replace(/\s+/g, "");
}

function collectionHit(collection: CollectionRecord): SearchHit {
  return {
    kind: "collection",
    title: collection.title || collection.policyId.slice(0, 8),
    href: collectionPath(collection.policyId, collection.chain),
    hint: collection.policyId.slice(0, 8),
  };
}

function assetHit(listing: Listing): SearchHit {
  return {
    kind: "asset",
    title: listing.name,
    href: assetPath(listing.asset.unit, listing.chain),
    hint: listing.asset.unit.slice(-8),
  };
}

async function lookupAsset(unit: string, catalog: Catalog): Promise<Listing | null> {
  if (usesSeedCatalog()) {
    const resolved = catalogAsset(catalog, unit) ?? catalogAsset(catalog, unit.toLowerCase());
    if (resolved) return resolved.listing;
    return (
      catalog.listings.find((row) => row.asset.unit.toLowerCase() === unit) ??
      null
    );
  }
  const [listings, stored] = await Promise.all([fetchListingsByUnit(unit, DEFAULT_CHAIN), fetchAssetMeta(unit, DEFAULT_CHAIN)]);
  const live = listings.find((row) => listingHasAsk(row));
  if (live) return live;
  if (listings[0]) return listings[0];
  if (stored) return listingStubFromAsset(stored);
  return null;
}

/** Full-catalog ID lookup. Shell name search is not enough once collections leave the home rollup. */
export async function searchMarket(query: string, limit = 12): Promise<SearchHit[]> {
  const raw = query.trim().slice(0, 200);
  if (!raw) return [];
  const id = compactHexQuery(raw);
  const catalog = usesSeedCatalog() ? await loadCatalog() : await loadShellCatalog();
  const hits: SearchHit[] = [];
  const seen = new Set<string>();
  const add = (hit: SearchHit | null | undefined) => {
    if (!hit || seen.has(hit.href) || hits.length >= limit) return;
    seen.add(hit.href);
    hits.push(hit);
  };

  if (isCardanoPolicyId(id)) {
    const row = usesSeedCatalog()
      ? catalog.collections.find((collection) => collection.policyId.toLowerCase() === id)
      : await fetchCollection(id, DEFAULT_CHAIN);
    if (row && collectionHasNfts(row)) add(collectionHit(row));
  }

  if (HEX.test(id) && id.length >= 56) {
    const listing = await lookupAsset(id, catalog);
    if (listing && isCatalogNft(listing.asset)) add(assetHit(listing));
  }

  if (!usesSeedCatalog()) {
    for (const row of await fetchCollectionsByTitle(raw, limit, DEFAULT_CHAIN)) {
      if (collectionHasNfts(row)) add(collectionHit(row));
    }
    for (const doc of await fetchAssetsByName(raw, Math.min(8, limit), DEFAULT_CHAIN)) {
      if (!isCatalogNft({ quantity: doc.quantity, assetName: doc.assetName ?? "" })) continue;
      add(assetHit(listingStubFromAsset(doc)));
    }
  }

  for (const hit of searchCatalog(catalog, raw, limit)) add(hit);

  if (!usesSeedCatalog() && HEX.test(id) && id.length >= 8 && hits.length < limit) {
    if (id.length < 56) {
      for (const row of await fetchCollectionsByPolicyPrefix(id, limit, DEFAULT_CHAIN)) {
        if (collectionHasNfts(row)) add(collectionHit(row));
      }
    }
    for (const doc of await fetchAssetsByUnitPrefix(id, Math.min(8, limit), DEFAULT_CHAIN)) {
      if (!isCatalogNft({ quantity: doc.quantity, assetName: doc.assetName ?? "" })) continue;
      add(assetHit(listingStubFromAsset(doc)));
    }
  }

  return hits;
}
