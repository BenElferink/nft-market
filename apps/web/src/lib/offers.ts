import type { Offer } from "@aggro/types";

export function assetOfferMatches(
  offer: Offer,
  asset: { policyId: string; assetName: string },
): boolean {
  return (
    offer.kind === "asset" &&
    offer.policyId === asset.policyId &&
    offer.assetName === asset.assetName
  );
}

export function assetUnit(policyId: string, assetName: string): string {
  return `${policyId}${assetName}`;
}

function sortOffersHighFirst(left: Offer, right: Offer): number {
  const a = BigInt(left.amountLovelace);
  const b = BigInt(right.amountLovelace);
  if (a === b) return left.id.localeCompare(right.id);
  return a > b ? -1 : 1;
}

export function offersForAsset(
  offers: readonly Offer[],
  asset: { policyId: string; assetName: string },
): Offer[] {
  return [...offers].filter((offer) => assetOfferMatches(offer, asset)).sort(sortOffersHighFirst);
}

export function offersForCollection(offers: readonly Offer[], policyId: string): Offer[] {
  return [...offers]
    .filter((offer) => offer.kind === "collection" && offer.policyId === policyId)
    .sort(sortOffersHighFirst);
}
