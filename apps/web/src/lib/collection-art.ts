import { collectionMediaLocked, collectionMediaRef, collectionStockPath, resolveCollectionMedia, type CollectionRecord } from "@aggro/types";
import { apiMediaUrl, isAssetUnit } from "@/lib/api-media";
import { browserGatewayUrl } from "@/lib/ipfs-gateway";
import { classifyMedia } from "@/lib/media-kind";

/**
 * Latest-mint unit that collection art derived from the latest mint may load
 * through the API asset route. Undefined for owner-locked art, a missing or
 * invalid unit, a unit outside the collection's policy, and a latest mint whose
 * image the token rules keep off the route (`data:` or relative URLs, non-image
 * media). Those keep their stored or inline image.
 */
export function collectionMintUnit(collection: CollectionRecord, latestMintImage?: string): string | undefined {
  if (collectionMediaLocked(collection)) return undefined;
  const unit = collection.latestMintUnit?.trim();
  if (!isAssetUnit(unit) || !unit.toLowerCase().startsWith(collection.policyId.toLowerCase())) return undefined;
  const image = latestMintImage?.trim() || collection.latestMintImage?.trim() || "";
  if (!image || classifyMedia(image) !== "image" || /^data:/i.test(image) || image.startsWith("/")) return undefined;
  return unit;
}

/** Resolve owner artwork or the latest known mint image consistently across collection views. */
export function collectionArt(collection: CollectionRecord, latestMintImage?: string) {
  const unit = collectionMintUnit(collection, latestMintImage);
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
  const unit = collectionMintUnit(collection, latestMintImage);
  if (unit) return apiMediaUrl(unit, "thumb512");
  const media = resolveCollectionMedia(collection, latestMintImage);
  const image = media.banner || media.logo;
  // A crawler cannot fetch an ipfs:// content reference; give it the API URL.
  return image.startsWith("ipfs://") ? browserGatewayUrl(image) || collectionStockPath("banner") : image;
}
