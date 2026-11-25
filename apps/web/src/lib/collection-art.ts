import { collectionMediaLocked, collectionMediaRef, collectionStockPath, resolveCollectionMedia, storedCollectionMedia, type CollectionRecord } from "@aggro/types";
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
const inPolicy = (collection: CollectionRecord, unit: string | undefined): unit is string =>
  isAssetUnit(unit) && unit.toLowerCase().startsWith(collection.policyId.toLowerCase());

export function collectionMintUnit(collection: CollectionRecord, latestMintImage?: string): string | undefined {
  if (collectionMediaLocked(collection)) return undefined;
  const unit = collection.latestMintUnit?.trim();
  if (!inPolicy(collection, unit)) return undefined;
  const image = latestMintImage?.trim() || collection.latestMintImage?.trim() || "";
  if (!image || classifyMedia(image) !== "image" || /^data:/i.test(image) || image.startsWith("/")) return undefined;
  return unit;
}

/**
 * Unit of a stored IPFS logo or banner: the newest NFT in the policy whose image
 * is that art, resolved by the API. Undefined for non-IPFS art and a missing,
 * invalid or out-of-policy unit.
 */
function storedArtUnit(collection: CollectionRecord, which: "logo" | "banner"): string | undefined {
  const unit = (which === "logo" ? collection.logoUnit : collection.bannerUnit)?.trim();
  return storedCollectionMedia(collection[which]).startsWith("ipfs://") && inPolicy(collection, unit) ? unit : undefined;
}

/**
 * Resolve owner artwork or the latest known mint image consistently across
 * collection views. Art with a catalogue unit loads as nftcdn thumbnails; a raw
 * CID through the gateway can be an unresized original or hang until the
 * upstream timeout, so it is only the fallback for art without a unit.
 */
export function collectionArt(collection: CollectionRecord, latestMintImage?: string) {
  const unit = collectionMintUnit(collection, latestMintImage);
  if (unit) return { banner: apiMediaUrl(unit, "large"), logo: apiMediaUrl(unit, "thumb512") };
  const mint = latestMintImage?.trim() || collection.latestMintImage?.trim() || "";
  const options = { mediaOwnerSet: collectionMediaLocked(collection) };
  const resolve = (which: "logo" | "banner", variant: "thumb512" | "large") => {
    const value = collectionMediaRef(collection[which], mint, options);
    const stored = value.startsWith("ipfs://") ? storedArtUnit(collection, which) : undefined;
    return stored ? apiMediaUrl(stored, variant) : value;
  };
  return { banner: resolve("banner", "large"), logo: resolve("logo", "thumb512") };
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
