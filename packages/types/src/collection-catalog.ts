import { assetKindFromQuantity } from "./asset-kind.ts";
import { cip67Label } from "./cip67.ts";
import type { AssetRef, CollectionRecord } from "./models.ts";

/** Fallback label when a collection has no owner-set or derived title. */
export function defaultCollectionTitle(policyId: string): string {
  return `Policy ${policyId.slice(0, 8)}`;
}

/** A collection is listed once it has indexed NFTs. An unfinished catalog still counts. */
export function collectionHasAssets(collection: Pick<CollectionRecord, "assetCount">): boolean {
  return (collection.assetCount ?? 0) > 0;
}

/** A policy has indexed asset rows (excludes empty collection stubs). */
export function collectionHasIndexedAssets(
  collection: Pick<CollectionRecord, "assetCount" | "onChainAssetCount">,
): boolean {
  return (collection.onChainAssetCount ?? collection.assetCount ?? 0) > 0;
}

/** Catalog-visible NFT (quantity 1, not a CIP-68 reference row). */
export function isCatalogNft(asset: Pick<AssetRef, "quantity" | "assetName">): boolean {
  return assetKindFromQuantity(asset.quantity) === "nft" && ![100, 333, 444].includes(cip67Label(asset.assetName) ?? -1);
}

/** A collection appears in the public catalog once it has indexed catalog NFTs. */
export function collectionHasNfts(collection: Pick<CollectionRecord, "nftCount">): boolean {
  return (collection.nftCount ?? 0) > 0;
}

/** NFT count shown in catalog UI (excludes fungible tokens and CIP-68 reference rows). */
export function catalogNftCount(collection: Pick<CollectionRecord, "nftCount">): number {
  return collection.nftCount ?? 0;
}

export function countCatalogNfts(
  rows: readonly Pick<AssetRef, "quantity" | "assetName">[],
): number {
  return rows.filter(isCatalogNft).length;
}
