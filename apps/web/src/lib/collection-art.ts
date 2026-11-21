import { collectionMediaLocked, collectionMediaRef, resolveCollectionMedia, type CollectionRecord } from "@aggro/types";
import { apiMediaUrl, isAssetUnit } from "@/lib/api-media";

/**
 * Latest-mint unit that collection art derived from the latest mint may load
 * through the API asset route. Undefined for owner-locked art, a missing unit
 * or an invalid one, which keep the stored or latest-mint image URL.
 */
export function collectionMintUnit(collection: CollectionRecord): string | undefined {
  if (collectionMediaLocked(collection)) return undefined;
  const unit = collection.latestMintUnit?.trim();
  return isAssetUnit(unit) ? unit : undefined;
}

/** Resolve owner artwork or the latest known mint image consistently across collection views. */
export function collectionArt(collection: CollectionRecord, latestMintImage?: string) {
  const unit = collectionMintUnit(collection);
  // Derived art is served as nftcdn thumbnails; the stored image URL is a slow gateway fallback.
  if (unit) return { banner: apiMediaUrl(unit, "large"), logo: apiMediaUrl(unit, "thumb512") };
  const mint = latestMintImage?.trim() || collection.latestMintImage?.trim() || "";
  const options = { mediaOwnerSet: collectionMediaLocked(collection) };
  return {
    banner: collectionMediaRef(collection.banner, mint, options),
    logo: collectionMediaRef(collection.logo, mint, options),
  };
}

/** Crawler image for a collection page: the absolute API thumbnail when derived from the latest mint. */
export function collectionOgImage(collection: CollectionRecord, latestMintImage?: string): string {
  const unit = collectionMintUnit(collection);
  if (unit) return apiMediaUrl(unit, "thumb512");
  const media = resolveCollectionMedia(collection, latestMintImage);
  return media.banner || media.logo;
}
