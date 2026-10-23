import type { components } from "@aggro/api/schema";

// Wire models have one source of truth: backend/openapi.json.
export type UtxoRef = components["schemas"]["UtxoRef"];
export type AssetRef = components["schemas"]["AssetRef"];
export type AssetTrait = components["schemas"]["AssetTrait"];
export type AssetMedia = components["schemas"]["AssetMedia"];
export type Listing = components["schemas"]["Listing"];
export type Offer = components["schemas"]["Offer"];
export type CollectionRecord = components["schemas"]["CollectionRecord"];
export type Sale = components["schemas"]["Sale"];
export type Socials = components["schemas"]["Socials"];
export type CNFTExchangeCounter = components["schemas"]["CNFTExchangeCounter"];
export type MarketOrderPayment = components["schemas"]["MarketOrderPayment"];
export type MarketOrderSource = components["schemas"]["MarketOrderSource"];
export type MarketOrderValue = components["schemas"]["MarketOrderValue"];
export type MarketOrderManifest = components["schemas"]["MarketOrderManifest"];
export type MarketPaymentSelection = components["schemas"]["MarketPaymentSelection"];
export type MarketOrderObligation = components["schemas"]["MarketOrderObligation"];
export type MarketSourceAllocation = components["schemas"]["MarketSourceAllocation"];
/** Live contract ask. Stub desk rows use an empty seller and `priceLovelace` `"0"`. */
export function listingHasAsk(listing: { seller?: string; priceLovelace?: string; recoveryOnly?: boolean; nativePrice?: Listing["nativePrice"]; priceAssets?: Listing["priceAssets"]; marketOrder?: Listing["marketOrder"] }): boolean {
  if (!listing.seller) return false;
  if (listing.recoveryOnly) return true;
  if (listing.marketOrder?.obligations.some(p => p.wildcards?.some(w => /^[a-f0-9]{56}$/.test(w.policyId) && /^[1-9][0-9]*$/.test(w.quantity)))) return true;
  if (listing.nativePrice) return /^[a-f0-9]{56}$/.test(listing.nativePrice.policyId) && /^(?:[a-f0-9]{2}){0,32}$/.test(listing.nativePrice.assetName) && /^[1-9][0-9]*$/.test(listing.nativePrice.quantity) && typeof listing.nativePrice.anyToken === "boolean";
  if (listing.priceAssets?.length) {
    const units = new Set<string>();
    return listing.priceAssets.length <= 256 && listing.priceAssets.every(asset => {
      if (!/^[a-f0-9]{56}(?:[a-f0-9]{2}){0,32}$/.test(asset.unit) || !/^[1-9][0-9]*$/.test(asset.quantity) || units.has(asset.unit)) return false;
      units.add(asset.unit);
      return true;
    });
  }
  if (listing.priceLovelace == null) return true;
  try {
    return BigInt(listing.priceLovelace) > 0n;
  } catch {
    return false;
  }
}
