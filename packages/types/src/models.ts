import type { components } from "@aggro/api/schema";

// Wire models have one source of truth: backend/openapi.json.
export type UtxoRef = components["schemas"]["UtxoRef"];
export type AssetRef = components["schemas"]["AssetRef"];
export type AssetTrait = components["schemas"]["AssetTrait"];
export type AssetMedia = components["schemas"]["AssetMedia"];
export type MediaDelivery = components["schemas"]["MediaDelivery"];
export type Listing = components["schemas"]["Listing"];
export type Offer = components["schemas"]["Offer"];
export type CollectionRecord = components["schemas"]["CollectionRecord"];
export type Sale = components["schemas"]["Sale"];
export type Socials = components["schemas"]["Socials"];
/** Live contract ask. Stub desk rows use an empty seller and `priceLovelace` `"0"`. */
export function listingHasAsk(listing: { seller?: string; priceLovelace?: string }): boolean {
  if (!listing.seller) return false;
  if (listing.priceLovelace == null) return true;
  try {
    return BigInt(listing.priceLovelace) > 0n;
  } catch {
    return false;
  }
}
