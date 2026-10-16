import { collectionMediaLocked, collectionMediaRef, rewriteMediaUrl, type CollectionRecord, type MediaDelivery } from "@aggro/types";

/** Keep the delivery descriptor attached to the exact source selected for display. */
export function collectionArt(collection: CollectionRecord, latestMintImage?: string) {
  const mint = latestMintImage?.trim() || collection.latestMintImage?.trim() || "";
  const options = { mediaOwnerSet: collectionMediaLocked(collection) };
  const banner = collectionMediaRef(collection.banner, mint, options);
  const logo = collectionMediaRef(collection.logo, mint, options);
  function delivery(source: string, stored: string, own?: MediaDelivery) {
    if (!source) return undefined;
    if (stored && source === rewriteMediaUrl(stored)) return own;
    return source === rewriteMediaUrl(collection.latestMintImage ?? "") ? collection.latestMintImageDelivery : undefined;
  }
  return { banner, logo,
    bannerDelivery: delivery(banner, collection.banner, collection.bannerDelivery),
    logoDelivery: delivery(logo, collection.logo, collection.logoDelivery),
  };
}
