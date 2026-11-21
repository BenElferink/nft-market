import { cip67Label } from "./cip67.ts";
import { rewriteMediaUrl } from "./media-url.ts";

/** Locked neutral, transparent stock placeholder when nothing else applies. */
export const AGGRO_STOCK_SEED = "aggro-chain";

export type StockArtKind = "token" | "banner" | "logo";

export function aggroStockPath(kind: StockArtKind = "token"): string {
  return `/art/${kind}.svg`;
}

export function collectionStockPath(kind: "logo" | "banner"): string {
  return aggroStockPath(kind);
}

/** Approved owner upload URLs point to the API media route; the API verifies policy ownership. */
export function isCollectionOwnerMedia(ref: string | undefined): boolean {
  if (!ref) return false;
  if (ref.startsWith("/media/")) return true;
  try { const url = new URL(ref); const origin = new URL(process.env.NEXT_PUBLIC_API_URL ?? "https://api.aggro.pro").origin; return url.origin === origin && /^\/media\/[a-f0-9]{32}$/.test(url.pathname) && !url.search && !url.hash && !url.username && !url.password; } catch { return false; }
}

export function ownerCollectionMedia(ref: string | undefined): string {
  return isCollectionOwnerMedia(ref) ? ref! : "";
}

/** Neutral placeholder art. Display-only. Never written on a collection row. */
export function isStockCollectionArt(ref: string | undefined): boolean {
  if (!ref) return false;
  return ref.includes("/api/art/") || /^\/art\/(?:token|logo|banner)\.svg$/.test(ref) || ref.includes(AGGRO_STOCK_SEED);
}

/**
 * Media that may live on the collection row: an owner upload, or a stored
 * last-mint URL. Stock art and empty refs become `""`.
 */
export function storedCollectionMedia(ref: string | undefined): string {
  const raw = ref?.trim() ?? "";
  if (!raw || isStockCollectionArt(raw)) return "";
  if (raw.startsWith("/media/")) return raw;
  const next = rewriteMediaUrl(raw);
  if (!next || isStockCollectionArt(next)) return "";
  if (
    /^https?:\/\//i.test(next) ||
    next.startsWith("ipfs://") ||
    next.startsWith("/media/") ||
    next.startsWith("data:")
  )
    return next;
  return "";
}

/** Owner changed a logo or banner, including a `/media/` upload saved before the flag existed. */
export function collectionMediaLocked(collection: {
  logo?: string;
  banner?: string;
  mediaOwnerSet?: boolean;
}): boolean {
  return Boolean(
    collection.mediaOwnerSet ||
    isCollectionOwnerMedia(collection.logo) ||
    isCollectionOwnerMedia(collection.banner),
  );
}

/** True when a list view still needs an asset lookup to paint logo or banner. */
export function collectionNeedsMintImage(collection: {
  logo?: string;
  banner?: string;
  mediaOwnerSet?: boolean;
}): boolean {
  if (collectionMediaLocked(collection)) return false;
  return (
    !storedCollectionMedia(collection.logo) ||
    !storedCollectionMedia(collection.banner)
  );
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

/**
 * Stored logo/banner (owner upload or last-mint URL), else the latest-mint
 * argument, else empty. The UI uses locked stock art only for that empty case.
 * Once the owner has set either file, the empty one stays empty instead of
 * borrowing an asset image.
 */
export function collectionMediaRef(
  stored: string | undefined,
  latestMintImage?: string,
  options?: { mediaOwnerSet?: boolean },
): string {
  const kept = storedCollectionMedia(stored);
  if (kept) return kept;
  if (options?.mediaOwnerSet) return "";
  return latestMintImage?.trim() ? rewriteMediaUrl(latestMintImage) : "";
}

export function resolveCollectionMedia(
  collection: { logo?: string; banner?: string; mediaOwnerSet?: boolean },
  latestMintImage?: string,
): { logo: string; banner: string } {
  const options = { mediaOwnerSet: collectionMediaLocked(collection) };
  return {
    logo:
      collectionMediaRef(collection.logo, latestMintImage, options) ||
      collectionStockPath("logo"),
    banner:
      collectionMediaRef(collection.banner, latestMintImage, options) ||
      collectionStockPath("banner"),
  };
}
