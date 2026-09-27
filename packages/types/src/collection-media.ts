import { cip67Label } from "./cip67.ts";
import { rewriteMediaUrl } from "./media-url.ts";

/** Locked Aggro purple placeholder when nothing else applies. */
export const AGGRO_STOCK_SEED = "aggro-chain";

export type StockArtKind = "token" | "banner" | "logo";

export function aggroStockPath(kind: StockArtKind = "token"): string {
  return `/api/art/${AGGRO_STOCK_SEED}?kind=${kind}`;
}

export function collectionStockPath(kind: "logo" | "banner"): string {
  return aggroStockPath(kind);
}

/** Owner CMS uploads live under `/media/`. Anything else is not owner-set. */
export function isCollectionOwnerMedia(ref: string | undefined): boolean {
  return Boolean(ref?.startsWith("/media/"));
}

export function ownerCollectionMedia(ref: string | undefined): string {
  return isCollectionOwnerMedia(ref) ? ref! : "";
}

export type MintImageSource = {
  unit: string;
  image?: string;
  assetName?: string;
  createdAtSlot?: number;
  fetchedAt?: number;
};

/**
 * Thumbnail of the most recently minted asset that has an image.
 * Skips CIP-67 reference NFTs (label 100). Does not pick the first mint.
 */
export function latestMintImageFromAssets(assets: MintImageSource[]): string {
  const ranked = assets
    .map((row) => ({
      ...row,
      assetName: (row.assetName ?? row.unit.slice(56)).toLowerCase(),
      image: row.image?.trim() ?? "",
    }))
    .filter((row) => row.image && cip67Label(row.assetName) !== 100)
    .sort((left, right) => {
      const slot = (right.createdAtSlot ?? 0) - (left.createdAtSlot ?? 0);
      if (slot) return slot;
      const fetched = (right.fetchedAt ?? 0) - (left.fetchedAt ?? 0);
      if (fetched) return fetched;
      return right.assetName.localeCompare(left.assetName);
    });
  const image = ranked[0]?.image ?? "";
  return image ? rewriteMediaUrl(image) : "";
}

/** Owner upload, else latest mint image, else empty (UI uses the locked stock art). */
export function collectionMediaRef(
  ownerRef: string | undefined,
  latestMintImage?: string,
): string {
  if (isCollectionOwnerMedia(ownerRef)) return ownerRef!;
  return latestMintImage?.trim() ? rewriteMediaUrl(latestMintImage) : "";
}

export function resolveCollectionMedia(
  collection: { logo?: string; banner?: string },
  latestMintImage?: string,
): { logo: string; banner: string } {
  const mint = latestMintImage?.trim() ? rewriteMediaUrl(latestMintImage) : "";
  return {
    logo: collectionMediaRef(collection.logo, mint) || collectionStockPath("logo"),
    banner: collectionMediaRef(collection.banner, mint) || collectionStockPath("banner"),
  };
}
