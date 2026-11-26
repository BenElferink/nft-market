import { collectionMediaLocked, collectionMediaRef, collectionStockPath, isStockCollectionArt, resolveCollectionMedia, storedCollectionMedia, type CollectionRecord } from "@aggro/types";
import { apiMediaUrl, isAssetUnit } from "@/lib/api-media";
import { isIpfsMedia } from "@/lib/art";
import { classifyMedia } from "@/lib/media-kind";

const inPolicy = (collection: CollectionRecord, unit: string | undefined): unit is string =>
  isAssetUnit(unit) && unit.toLowerCase().startsWith(collection.policyId.toLowerCase());

/**
 * Latest-mint unit that collection art derived from the latest mint may load
 * through the API asset route. `latestMintUnit` is the unit returned by the
 * mint-image lookup and takes precedence over the record's. Undefined for
 * owner-locked art, a missing or invalid unit, a unit outside the collection's
 * policy, and a latest mint whose image the token rules keep off the route
 * (`data:` or relative URLs, non-image media). Those keep their stored or inline image.
 */
export function collectionMintUnit(collection: CollectionRecord, latestMintImage?: string, latestMintUnit?: string): string | undefined {
  if (collectionMediaLocked(collection)) return undefined;
  const unit = latestMintUnit?.trim() || collection.latestMintUnit?.trim();
  if (!inPolicy(collection, unit)) return undefined;
  const image = latestMintImage?.trim() || collection.latestMintImage?.trim() || "";
  if (!image || classifyMedia(image) !== "image" || /^data:/i.test(image) || image.startsWith("/")) return undefined;
  return unit;
}

/** Unit of a stored IPFS logo or banner that may load through the asset route. */
function storedArtUnit(collection: CollectionRecord, which: "logo" | "banner"): string | undefined {
  const unit = (which === "logo" ? collection.logoUnit : collection.bannerUnit)?.trim();
  return isIpfsMedia(storedCollectionMedia(collection[which])) && inPolicy(collection, unit) ? unit : undefined;
}

/**
 * Resolve owner artwork or the latest known mint image consistently across
 * collection views. IPFS media loads by catalogue unit only: derived art by the
 * latest mint unit, a stored IPFS logo or banner by its own unit, and any other
 * IPFS value is stock art. https and /media/ references pass through.
 */
export function collectionArt(collection: CollectionRecord, latestMintImage?: string, latestMintUnit?: string) {
  const unit = collectionMintUnit(collection, latestMintImage, latestMintUnit);
  if (unit) return { banner: apiMediaUrl(unit, "large"), logo: apiMediaUrl(unit, "thumb512") };
  const mint = latestMintImage?.trim() || collection.latestMintImage?.trim() || "";
  const options = { mediaOwnerSet: collectionMediaLocked(collection) };
  const resolve = (which: "logo" | "banner", variant: "thumb512" | "large") => {
    const value = collectionMediaRef(collection[which], mint, options);
    if (!isIpfsMedia(value)) return value;
    const stored = storedArtUnit(collection, which);
    return stored ? apiMediaUrl(stored, variant) : collectionStockPath(which);
  };
  return { banner: resolve("banner", "large"), logo: resolve("logo", "thumb512") };
}

/** Crawler image for a collection page: an absolute API thumbnail by unit, a non-IPFS URL, else stock art. */
export function collectionOgImage(collection: CollectionRecord, latestMintImage?: string, latestMintUnit?: string): string {
  const mintUnit = collectionMintUnit(collection, latestMintImage, latestMintUnit);
  if (mintUnit) return apiMediaUrl(mintUnit, "thumb512");
  const media = resolveCollectionMedia(collection, latestMintImage);
  for (const which of ["banner", "logo"] as const) {
    const stored = storedArtUnit(collection, which);
    if (stored) return apiMediaUrl(stored, "thumb512");
    const image = media[which];
    // A crawler cannot fetch an ipfs:// content reference.
    if (image && !isIpfsMedia(image) && !isStockCollectionArt(image)) return image;
  }
  return collectionStockPath("banner");
}
