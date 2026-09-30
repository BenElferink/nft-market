import type { CollectionRecord, Listing, Offer, Sale } from "@aggro/types";
import {
  assetPath,
  collectionHasNfts,
  collectionPath,
  isCatalogNft,
  isCip68AssetName,
  nftIdentityKey,
} from "@aggro/types";
import type { Catalog } from "./seed.ts";

const DAY_MS = 24 * 60 * 60 * 1000;

export function sumOfferTvlLovelace(offers: readonly Offer[]): string {
  let total = 0n;
  for (const offer of offers) {
    try {
      total += BigInt(offer.amountLovelace);
    } catch {
      // Skip malformed rows.
    }
  }
  return total.toString();
}

export function saleVolumeLovelace(sales: readonly Pick<Sale, "priceLovelace">[]): string {
  let total = 0n;
  for (const sale of sales) {
    try {
      total += BigInt(sale.priceLovelace);
    } catch {
      // skip malformed rows
    }
  }
  return total.toString();
}

export function sumSaleVolumeLovelace(
  sales: readonly Sale[],
  windowDays: number,
  now = Date.now(),
): string {
  const cutoff = now - windowDays * DAY_MS;
  let total = 0n;
  for (const sale of sales) {
    const at = Date.parse(sale.soldAt);
    if (!Number.isFinite(at) || at < cutoff || at > now) continue;
    try {
      total += BigInt(sale.priceLovelace);
    } catch {
      // Skip malformed rows.
    }
  }
  return total.toString();
}

export type CollectionMarketStats = {
  assetCount: number;
  onChainAssetCount: number;
  metadataStandard: "cip-25" | "cip-68";
  volumeLovelace: string;
};

export function collectionMarketStats(
  policyId: string,
  listings: readonly Listing[],
  sales: readonly Sale[],
  knownStandard?: CollectionRecord["metadataStandard"],
): CollectionMarketStats {
  const names: string[] = [];
  for (const listing of listings) {
    if (listing.collectionPolicyId === policyId) names.push(listing.asset.assetName);
  }
  for (const sale of sales) {
    if (sale.collectionPolicyId === policyId) names.push(sale.asset.assetName);
  }
  const nftKeys = new Set(names.map((name) => nftIdentityKey(policyId, name)));
  const detectedCip68 = names.some(isCip68AssetName) || knownStandard === "cip-68";
  const assetCount = nftKeys.size;
  let volume = 0n;
  for (const sale of sales) {
    if (sale.collectionPolicyId !== policyId) continue;
    volume += BigInt(sale.priceLovelace);
  }
  return {
    assetCount,
    onChainAssetCount: detectedCip68 ? assetCount * 2 : assetCount,
    metadataStandard: detectedCip68 ? "cip-68" : "cip-25",
    volumeLovelace: volume.toString(),
  };
}

export function attachCollectionStats(catalog: Catalog): Catalog {
  catalog.collections = catalog.collections.map((collection) => {
    const stats = collectionMarketStats(
      collection.policyId,
      catalog.listings,
      catalog.sales ?? [],
      collection.metadataStandard,
    );
    return {
      ...collection,
      ...stats,
      nftCount: collection.nftCount ?? stats.assetCount,
      firstMintAt: collection.firstMintAt,
      lastMintAt: collection.lastMintAt,
      policyLocked: collection.policyLocked,
    };
  });
  return catalog;
}

export type SearchHit = {
  kind: "collection" | "asset";
  title: string;
  href: string;
  hint: string;
};

function haystack(...parts: Array<string | undefined>): string {
  return parts.filter(Boolean).join(" ").toLowerCase();
}

function compactHexQuery(query: string): string {
  return query.trim().toLowerCase().replace(/^0x/, "").replace(/\s+/g, "");
}

function matchesSearch(query: string, ...parts: Array<string | undefined>): boolean {
  const needle = query.trim().toLowerCase();
  if (!needle) return false;
  if (haystack(...parts).includes(needle)) return true;
  const hex = compactHexQuery(query);
  if (hex.length < 8 || !/^[0-9a-f]+$/.test(hex)) return false;
  return parts.some((part) => part?.toLowerCase().includes(hex));
}

export function searchCatalog(
  catalog: Pick<Catalog, "listings" | "collections">,
  query: string,
  limit = 12,
): SearchHit[] {
  const needle = query.trim().toLowerCase();
  if (!needle) return [];
  const hits: SearchHit[] = [];
  for (const collection of catalog.collections) {
    if (!collectionHasNfts(collection)) continue;
    if (matchesSearch(query, collection.title, collection.policyId)) {
      hits.push({
        kind: "collection",
        title: collection.title,
        href: collectionPath(collection.policyId, collection.chain),
        hint: collection.policyId.slice(0, 8),
      });
    }
    if (hits.length >= limit) return hits;
  }
  for (const listing of catalog.listings) {
    if (!isCatalogNft(listing.asset)) continue;
    if (
      matchesSearch(
        query,
        listing.name,
        listing.asset.unit,
        listing.asset.assetName,
        listing.asset.policyId,
      )
    ) {
      hits.push({
        kind: "asset",
        title: listing.name,
        href: assetPath(listing.asset.unit, listing.chain),
        hint: listing.asset.unit.slice(-8),
      });
    }
    if (hits.length >= limit) return hits;
  }
  return hits;
}

export function statsForCollection(collection: CollectionRecord): CollectionMarketStats {
  const cip68 = collection.metadataStandard === "cip-68";
  const assetCount = collection.assetCount ?? 0;
  return {
    assetCount,
    onChainAssetCount: collection.onChainAssetCount ?? (cip68 ? assetCount * 2 : assetCount),
    metadataStandard: cip68 ? "cip-68" : "cip-25",
    volumeLovelace: collection.volumeLovelace ?? "0",
  };
}
