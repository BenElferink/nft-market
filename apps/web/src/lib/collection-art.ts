import { collectionMediaLocked, collectionMediaRef, type CollectionRecord } from "@aggro/types";

/** Resolve owner artwork or the latest known mint image consistently across collection views. */
export function collectionArt(collection: CollectionRecord, latestMintImage?: string) {
  const mint = latestMintImage?.trim() || collection.latestMintImage?.trim() || "";
  const options = { mediaOwnerSet: collectionMediaLocked(collection) };
  return {
    banner: collectionMediaRef(collection.banner, mint, options),
    logo: collectionMediaRef(collection.logo, mint, options),
  };
}
